<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from "vue";

import type { Preferences, SessionInfo } from "../api/types";
import { useWorkspaceStore } from "../stores/workspace";
import { TAB_GROUP_COLORS } from "../utils/tabGroupLayout";
import ConnectLogPane from "./ConnectLogPane.vue";
import TerminalPane from "./TerminalPane.vue";
import Icon from "./ui/Icon.vue";
import Modal from "./ui/Modal.vue";
import { isConnecting, isFailed } from "../runtime/connectLog";

const props = defineProps<{
  sessions: SessionInfo[];
  activeId: string;
  preferences: Preferences | null;
}>();

const emit = defineEmits<{
  activate: [id: string];
  close: [id: string];
  closeMany: [ids: string[]];
  create: [];
  retry: [hostId: string];
}>();

const ws = useWorkspaceStore();
const panes = ref<Record<string, InstanceType<typeof TerminalPane>>>({});

const activeSession = computed(
  () => props.sessions.find((s) => s.id === props.activeId) ?? null,
);

function setPane(id: string, el: unknown) {
  if (el) panes.value[id] = el as InstanceType<typeof TerminalPane>;
}

/** 向当前活动终端写入命令（收藏面板/历史面板调用）。 */
function sendCommand(command: string, execute: boolean) {
  const pane = panes.value[props.activeId];
  pane?.sendCommand(command, execute);
}

/** 面板切换回终端时重新适配尺寸（display:none 期间无法测量容器）。 */
function fitActive() {
  panes.value[props.activeId]?.fit();
}

/**
 * 让所有已挂载的终端重新适配尺寸。
 * 侧边栏调宽/折叠后，隐藏标签页的容器尺寸也变了；只 fit 当前活动页的话，
 * 切回去时那一页仍停留在旧列数上。
 */
function fitAll() {
  for (const pane of Object.values(panes.value)) pane?.fit();
}

defineExpose({ sendCommand, fitActive, fitAll });

// ---------- 标签分组 ----------
function groupOf(sessionId: string): string {
  return ws.sessionGroup[sessionId] ?? "";
}

function sessionsInGroup(groupId: string): SessionInfo[] {
  return props.sessions.filter((s) => groupOf(s.id) === groupId);
}

/**
 * 只有已移入标签的分组才显示在标签栏。
 * 空分组定义仍保留（含持久化），可通过标签右键“移动到分组”再次移入后显示。
 */
const visibleGroups = computed(() =>
  ws.tabGroups.filter((g) => sessionsInGroup(g.id).length > 0),
);

function ungroupedSessions(): SessionInfo[] {
  return props.sessions.filter((s) => !groupOf(s.id));
}

function isHidden(groupId: string): boolean {
  return ws.hiddenGroups.includes(groupId);
}

function moveTabTo(sessionId: string, groupId: string) {
  ws.moveSessionToGroup(sessionId, groupId);
  menu.value = null;
}

// ---------- 右键菜单 ----------
type MenuKind = "tab" | "group";
interface MenuState {
  kind: MenuKind;
  id: string;
  x: number;
  y: number;
}
const menu = ref<MenuState | null>(null);

function openMenu(event: MouseEvent, kind: MenuKind, id: string) {
  event.preventDefault();
  event.stopPropagation();
  menu.value = { kind, id, x: event.clientX, y: event.clientY };
}

function closeMenu() {
  menu.value = null;
}

const menuStyle = computed(() => {
  if (!menu.value) return {};
  return {
    left: `${Math.min(menu.value.x, window.innerWidth - 208)}px`,
    top: `${Math.min(menu.value.y, window.innerHeight - 300)}px`,
  };
});

function closeTab(id: string) {
  emit("close", id);
  menu.value = null;
}

function closeGroup(groupId: string) {
  const ids = sessionsInGroup(groupId).map((s) => s.id);
  if (ids.length > 0) emit("closeMany", ids);
  menu.value = null;
}

function deleteGroup(groupId: string) {
  ws.deleteTabGroup(groupId);
  menu.value = null;
}

function toggleHiddenFromMenu(groupId: string) {
  ws.toggleGroupHidden(groupId);
  menu.value = null;
}

// ---------- 分组编辑对话框 ----------
const groupDialogOpen = ref(false);
const groupDialogMode = ref<"create" | "rename">("create");
const groupDialogId = ref("");
const groupName = ref("");
const groupColor = ref<string>(TAB_GROUP_COLORS[0]);
let pendingMoveSessionId = "";

function openCreateGroup(sessionId = "") {
  groupDialogMode.value = "create";
  groupDialogId.value = "";
  groupName.value = "";
  groupColor.value = TAB_GROUP_COLORS[ws.tabGroups.length % TAB_GROUP_COLORS.length];
  pendingMoveSessionId = sessionId;
  groupDialogOpen.value = true;
  menu.value = null;
}

function openRenameGroup(groupId: string) {
  const group = ws.tabGroups.find((g) => g.id === groupId);
  if (!group) return;
  groupDialogMode.value = "rename";
  groupDialogId.value = groupId;
  groupName.value = group.name;
  groupColor.value = group.color;
  pendingMoveSessionId = "";
  groupDialogOpen.value = true;
  menu.value = null;
}

function submitGroupDialog() {
  if (groupDialogMode.value === "create") {
    const group = ws.createTabGroup(groupName.value, groupColor.value);
    if (!group) return;
    if (pendingMoveSessionId) {
      ws.moveSessionToGroup(pendingMoveSessionId, group.id);
      pendingMoveSessionId = "";
    }
  } else {
    if (!ws.renameTabGroup(groupDialogId.value, groupName.value, groupColor.value)) return;
  }
  groupDialogOpen.value = false;
}

// ---------- 拖拽 ----------
const draggingId = ref("");
/** group:<id> | ungrouped | tab:<id>:before|after */
const dropTarget = ref("");
let hoverTimer = 0;

function clearHoverTimer() {
  if (hoverTimer) {
    window.clearTimeout(hoverTimer);
    hoverTimer = 0;
  }
}

function resetDrag() {
  draggingId.value = "";
  dropTarget.value = "";
  clearHoverTimer();
}

function onTabDragStart(event: DragEvent, id: string) {
  draggingId.value = id;
  if (event.dataTransfer) {
    event.dataTransfer.setData("text/plain", id);
    event.dataTransfer.effectAllowed = "move";
  }
}

function onGroupDragEnter(event: DragEvent, groupId: string) {
  if (!draggingId.value) return;
  event.preventDefault();
  clearHoverTimer();
  // 悬停收起态分组一会儿自动展开，便于看到放进去的标签。
  if (isHidden(groupId)) {
    hoverTimer = window.setTimeout(() => {
      ws.toggleGroupHidden(groupId);
      hoverTimer = 0;
    }, 500);
  }
}

function onGroupDragOver(event: DragEvent, groupId: string) {
  if (!draggingId.value) return;
  event.preventDefault();
  event.stopPropagation();
  if (event.dataTransfer) event.dataTransfer.dropEffect = "move";
  dropTarget.value = `group:${groupId}`;
}

function onGroupDrop(event: DragEvent, groupId: string) {
  event.preventDefault();
  event.stopPropagation();
  const id = draggingId.value || event.dataTransfer?.getData("text/plain") || "";
  if (id) ws.moveSessionToGroup(id, groupId);
  resetDrag();
}

function onUngroupedDragOver(event: DragEvent) {
  if (!draggingId.value) return;
  event.preventDefault();
  event.stopPropagation();
  dropTarget.value = "ungrouped";
}

function onUngroupedDrop(event: DragEvent) {
  event.preventDefault();
  event.stopPropagation();
  const id = draggingId.value || event.dataTransfer?.getData("text/plain") || "";
  if (id) ws.moveSessionToGroup(id, "");
  resetDrag();
}

function onTabDragOver(event: DragEvent, targetId: string) {
  if (!draggingId.value || draggingId.value === targetId) return;
  event.preventDefault();
  event.stopPropagation();
  clearHoverTimer();
  const rect = (event.currentTarget as HTMLElement).getBoundingClientRect();
  const before = event.clientX < rect.left + rect.width / 2;
  dropTarget.value = `tab:${targetId}:${before ? "before" : "after"}`;
}

function onTabDrop(event: DragEvent, targetId: string) {
  event.preventDefault();
  event.stopPropagation();
  clearHoverTimer();
  const id = draggingId.value || event.dataTransfer?.getData("text/plain") || "";
  const target = dropTarget.value;
  resetDrag();
  if (!id || id === targetId) return;

  const groupId = groupOf(targetId);
  const before = target.endsWith(":before");
  let beforeId = before ? targetId : "";
  if (!before) {
    const list = sessionsInGroup(groupId);
    const idx = list.findIndex((s) => s.id === targetId);
    beforeId = list[idx + 1]?.id ?? "";
  }
  ws.moveSessionToGroup(id, groupId, beforeId);
}

function tabClasses(session: SessionInfo): Record<string, boolean> {
  return {
    "tab--active": session.id === props.activeId,
    "tab--dragging": draggingId.value === session.id,
    "tab--before": dropTarget.value === `tab:${session.id}:before`,
    "tab--after": dropTarget.value === `tab:${session.id}:after`,
  };
}

onMounted(() => {
  // 点击/右键任何其它区域都关闭右键菜单；菜单内部已 stopPropagation。
  window.addEventListener("click", closeMenu);
  window.addEventListener("contextmenu", closeMenu);
});

onBeforeUnmount(() => {
  clearHoverTimer();
  window.removeEventListener("click", closeMenu);
  window.removeEventListener("contextmenu", closeMenu);
});
</script>

<template>
  <section class="term-area">
    <div class="tabbar" @click="closeMenu">
      <div
        class="tabbar__tabs"
        :class="{ 'tabbar__tabs--drop': dropTarget === 'ungrouped' }"
        @dragover="onUngroupedDragOver"
        @drop="onUngroupedDrop"
      >
        <template v-for="group in visibleGroups" :key="group.id">
          <div
            class="tgroup"
            :class="{
              'tgroup--drop': dropTarget === 'group:' + group.id,
              'tgroup--hidden': isHidden(group.id),
            }"
          >
            <div
              class="tgroup__head"
              :title="isHidden(group.id) ? `展开分组「${group.name}」` : `收起分组「${group.name}」`"
              @click="ws.toggleGroupHidden(group.id)"
              @contextmenu="openMenu($event, 'group', group.id)"
              @dragenter="onGroupDragEnter($event, group.id)"
              @dragover="onGroupDragOver($event, group.id)"
              @dragleave="clearHoverTimer"
              @drop="onGroupDrop($event, group.id)"
            >
              <Icon :name="isHidden(group.id) ? 'chevron-right' : 'chevron-down'" :size="12" />
              <span class="tgroup__dot" :style="{ background: group.color }" />
              <span class="tgroup__name truncate">{{ group.name }}</span>
              <span class="tgroup__count">{{ sessionsInGroup(group.id).length }}</span>
              <button
                class="tgroup__more"
                title="分组菜单"
                @click.stop="openMenu($event, 'group', group.id)"
              >
                ⋯
              </button>
            </div>
            <template v-if="!isHidden(group.id)">
              <button
                v-for="session in sessionsInGroup(group.id)"
                :key="session.id"
                class="tab"
                :class="tabClasses(session)"
                draggable="true"
                :title="`${session.username}@${session.address}`"
                @click="emit('activate', session.id)"
                @mousedown.middle.prevent="emit('close', session.id)"
                @contextmenu="openMenu($event, 'tab', session.id)"
                @dragstart="onTabDragStart($event, session.id)"
                @dragend="resetDrag"
                @dragover="onTabDragOver($event, session.id)"
                @drop="onTabDrop($event, session.id)"
              >
                <span
                  class="tab__dot"
                  :class="{
                    'tab__dot--live': session.status === 'active',
                    'tab__dot--dead': session.status === 'closed' || session.status === 'error',
                    'tab__dot--connecting': session.status === 'connecting',
                  }"
                />
                <span class="tab__title truncate">{{ session.title }}</span>
                <span class="tab__close" @click.stop="emit('close', session.id)">
                  <Icon name="x" :size="12" :stroke="2.2" />
                </span>
              </button>
            </template>
          </div>
        </template>

        <button
          v-for="session in ungroupedSessions()"
          :key="session.id"
          class="tab"
          :class="tabClasses(session)"
          draggable="true"
          :title="`${session.username}@${session.address}`"
          @click="emit('activate', session.id)"
          @mousedown.middle.prevent="emit('close', session.id)"
          @contextmenu="openMenu($event, 'tab', session.id)"
          @dragstart="onTabDragStart($event, session.id)"
          @dragend="resetDrag"
          @dragover="onTabDragOver($event, session.id)"
          @drop="onTabDrop($event, session.id)"
        >
          <span
            class="tab__dot"
            :class="{
              'tab__dot--live': session.status === 'active',
              'tab__dot--dead': session.status === 'closed' || session.status === 'error',
              'tab__dot--connecting': session.status === 'connecting',
            }"
          />
          <span class="tab__title truncate">{{ session.title }}</span>
          <span class="tab__close" @click.stop="emit('close', session.id)">
            <Icon name="x" :size="12" :stroke="2.2" />
          </span>
        </button>

        <button class="tab tab--add" title="新建连接" @click="emit('create')">
          <Icon name="plus" :size="14" />
        </button>
      </div>

      <div v-if="activeSession" class="tabbar__meta">
        <span class="mono truncate">{{ activeSession.username }}@{{ activeSession.address }}</span>
        <span v-if="activeSession.transferring" class="chip chip--accent">
          <Icon name="upload" :size="11" />
          传输中
        </span>
      </div>

      <div v-if="menu" class="ctxmenu" :style="menuStyle" @click.stop>
        <template v-if="menu.kind === 'tab'">
          <button class="ctxmenu__item" @click="closeTab(menu.id)">
            关闭 <span class="ctxmenu__shortcut">Ctrl+W</span>
          </button>
          <div class="ctxmenu__sep" />
          <div class="ctxmenu__label">移动到分组</div>
          <button
            v-for="group in ws.tabGroups"
            :key="group.id"
            class="ctxmenu__item ctxmenu__item--indent"
            @click="moveTabTo(menu.id, group.id)"
          >
            <span class="ctxmenu__dot" :style="{ background: group.color }" />
            {{ group.name }}
          </button>
          <button class="ctxmenu__item ctxmenu__item--indent" @click="moveTabTo(menu.id, '')">
            未分组
          </button>
          <div class="ctxmenu__sep" />
          <button class="ctxmenu__item" @click="openCreateGroup(menu.id)">新建分组并移入…</button>
          <button class="ctxmenu__item" @click="moveTabTo(menu.id, '')">从分组移出</button>
        </template>
        <template v-else>
          <button class="ctxmenu__item" @click="openRenameGroup(menu.id)">重命名 / 改颜色…</button>
          <button class="ctxmenu__item" @click="toggleHiddenFromMenu(menu.id)">
            {{ isHidden(menu.id) ? "显示该组" : "隐藏该组" }}
          </button>
          <button class="ctxmenu__item ctxmenu__item--danger" @click="closeGroup(menu.id)">
            全部关闭（{{ sessionsInGroup(menu.id).length }}）…
          </button>
          <div class="ctxmenu__sep" />
          <button class="ctxmenu__item" @click="deleteGroup(menu.id)">删除分组（标签保留）</button>
        </template>
      </div>
    </div>

    <Modal
      :open="groupDialogOpen"
      :title="groupDialogMode === 'create' ? '新建标签分组' : '编辑标签分组'"
      width="420px"
      @close="groupDialogOpen = false"
    >
      <div class="group-form">
        <label>
          <span>分组名称</span>
          <input
            v-model="groupName"
            class="group-input"
            maxlength="24"
            placeholder="例如：生产环境"
            spellcheck="false"
            @keyup.enter="submitGroupDialog"
          />
        </label>
        <div class="group-colors">
          <span>颜色</span>
          <div class="group-colors__list">
            <button
              v-for="color in TAB_GROUP_COLORS"
              :key="color"
              class="group-colors__swatch"
              :class="{ 'group-colors__swatch--active': groupColor === color }"
              :style="{ background: color }"
              :title="color"
              @click="groupColor = color"
            >
              <Icon v-if="groupColor === color" name="check" :size="12" :stroke="2.4" />
            </button>
          </div>
        </div>
      </div>
      <template #footer>
        <button class="btn btn--sm" @click="groupDialogOpen = false">取消</button>
        <button class="btn btn--primary btn--sm" @click="submitGroupDialog">
          {{ groupDialogMode === "create" ? "创建" : "保存" }}
        </button>
      </template>
    </Modal>

    <div class="term-area__body">
      <template v-for="session in props.sessions" :key="session.id">
        <!-- 连接中 / 连接失败：显示连接日志占位面板，成功后切换为终端。 -->
        <ConnectLogPane
          v-if="isConnecting(session.id) || isFailed(session.id)"
          v-show="session.id === props.activeId"
          :session="session"
          @retry="(hostId) => emit('retry', hostId)"
          @close="(id) => emit('close', id)"
        />
        <TerminalPane
          v-else
          :ref="(el) => setPane(session.id, el)"
          :session="session"
          :active="session.id === props.activeId"
          :preferences="props.preferences"
        />
      </template>
      <div v-if="props.sessions.length === 0" class="term-area__empty">
        <div class="term-area__empty-inner">
          <div class="term-area__logo">
            <Icon name="terminal" :size="30" :stroke="1.5" />
          </div>
          <h2>还没有打开的终端</h2>
          <p>从左侧双击主机开始连接，或用 <kbd>Ctrl</kbd> + <kbd>K</kbd> 快速搜索。</p>
        </div>
      </div>
    </div>
  </section>
</template>

<style scoped>
.term-area {
  flex: 1;
  display: flex;
  flex-direction: column;
  min-width: 0;
  background: #0d1117;
}

.tabbar {
  display: flex;
  align-items: center;
  gap: 8px;
  height: 38px;
  padding: 0 8px;
  background: var(--bg-elevated);
  border-bottom: 1px solid var(--border);
  flex-shrink: 0;
  position: relative;
}

.tabbar__tabs {
  display: flex;
  align-items: center;
  gap: 3px;
  overflow-x: auto;
  scrollbar-width: none;
  flex: 1;
  min-width: 0;
}

.tabbar__tabs::-webkit-scrollbar {
  display: none;
}

.tabbar__tabs--drop {
  border-radius: var(--radius-sm);
  background: var(--accent-soft);
}

.tgroup {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  flex-shrink: 0;
  padding-left: 4px;
  border-left: 1px solid var(--border);
}

.tgroup__head {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  height: 28px;
  padding: 0 5px;
  border-radius: var(--radius-sm);
  color: var(--text-dim);
  font-size: 11.5px;
  cursor: pointer;
  user-select: none;
}

.tgroup__head:hover,
.tgroup--drop .tgroup__head {
  background: var(--panel-2);
  color: var(--text);
}

.tgroup--drop .tgroup__head {
  background: var(--accent-soft);
  color: var(--accent);
}

.tgroup__dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  flex-shrink: 0;
}

.tgroup__name {
  max-width: 96px;
  white-space: nowrap;
}

.tgroup__count {
  font-size: 10px;
  color: var(--text-faint);
}

.tgroup__more {
  padding: 0 2px;
  color: var(--text-faint);
  font-size: 14px;
  line-height: 1;
}

.tgroup__more:hover {
  color: var(--text);
}

.tab {
  position: relative;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 28px;
  max-width: 190px;
  padding: 0 7px 0 9px;
  border-radius: var(--radius-sm);
  color: var(--text-dim);
  font-size: 12.5px;
  flex-shrink: 0;
  transition: background 0.12s ease, color 0.12s ease, opacity 0.12s ease;
}

.tab:hover {
  background: var(--panel-2);
  color: var(--text);
}

.tab--active {
  background: var(--panel-3);
  color: var(--text);
  font-weight: 500;
}

.tab--add {
  padding: 0 8px;
}

.tab--dragging {
  opacity: 0.45;
}

.tab--before::before,
.tab--after::after {
  content: "";
  position: absolute;
  top: 3px;
  bottom: 3px;
  width: 2px;
  border-radius: 2px;
  background: var(--accent);
}

.tab--before::before {
  left: -2px;
}

.tab--after::after {
  right: -2px;
}

.tab__dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--text-faint);
  flex-shrink: 0;
}

.tab__dot--live {
  background: var(--success);
}

.tab__dot--connecting {
  background: var(--accent);
  animation: tab-dot-pulse 0.9s ease-in-out infinite;
}

@keyframes tab-dot-pulse {
  50% {
    opacity: 0.35;
  }
}

.tab__dot--dead {
  background: var(--danger);
}

.tab__title {
  min-width: 0;
}

.tab__close {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 16px;
  height: 16px;
  border-radius: 3px;
  color: var(--text-faint);
  opacity: 0;
}

.tab:hover .tab__close,
.tab--active .tab__close {
  opacity: 1;
}

.tab__close:hover {
  background: var(--danger-soft);
  color: var(--danger);
}

.tabbar__meta {
  display: flex;
  align-items: center;
  gap: 8px;
  max-width: 320px;
  font-size: 11.5px;
  color: var(--text-faint);
  flex-shrink: 0;
}

/* ---------- 右键菜单 ---------- */
.ctxmenu {
  position: fixed;
  z-index: 900;
  min-width: 196px;
  max-height: calc(100vh - 40px);
  overflow-y: auto;
  padding: 4px;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  background: var(--panel);
  box-shadow: var(--shadow-lg);
}

.ctxmenu__item {
  display: flex;
  align-items: center;
  gap: 6px;
  width: 100%;
  padding: 6px 8px;
  border-radius: 4px;
  font-size: 12px;
  text-align: left;
  color: var(--text);
  white-space: nowrap;
}

.ctxmenu__item:hover {
  background: var(--panel-2);
}

.ctxmenu__item--indent {
  padding-left: 18px;
  color: var(--text-dim);
}

.ctxmenu__item--danger {
  color: var(--danger);
}

.ctxmenu__item--danger:hover {
  background: var(--danger-soft);
}

.ctxmenu__shortcut {
  margin-left: auto;
  font-size: 10px;
  color: var(--text-faint);
}

.ctxmenu__label {
  padding: 4px 8px 2px;
  font-size: 10.5px;
  color: var(--text-faint);
}

.ctxmenu__sep {
  height: 1px;
  margin: 4px 2px;
  background: var(--border);
}

.ctxmenu__dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  flex-shrink: 0;
}

/* ---------- 分组编辑 ---------- */
.group-form {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.group-form label,
.group-colors {
  display: flex;
  flex-direction: column;
  gap: 6px;
  font-size: 12px;
  color: var(--text-dim);
}

.group-input {
  width: 100%;
  padding: 7px 9px;
  font-size: 12.5px;
}

.group-colors__list {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}

.group-colors__swatch {
  width: 22px;
  height: 22px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border-radius: 50%;
  color: #0d1117;
}

.group-colors__swatch--active {
  outline: 2px solid var(--text);
  outline-offset: 2px;
}

.term-area__body {
  position: relative;
  flex: 1;
  min-height: 0;
}

.term-area__empty {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  background: #0d1117;
}

.term-area__empty-inner {
  text-align: center;
  color: #6e7681;
}

.term-area__logo {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 62px;
  height: 62px;
  border-radius: 16px;
  background: rgba(45, 212, 191, 0.1);
  color: #2dd4bf;
  margin-bottom: 14px;
}

.term-area__empty h2 {
  margin: 0 0 6px;
  font-size: 15px;
  font-weight: 600;
  color: #b1bac4;
}

.term-area__empty p {
  margin: 0;
  font-size: 12.5px;
}

.term-area__empty kbd {
  background: #161b22;
  border-color: #2b323c;
  color: #b1bac4;
}
</style>
