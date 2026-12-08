<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from "vue";

import { useWorkspaceStore, type MainView } from "../stores/workspace";
import type { Host, SessionInfo } from "../api/types";
import { formatRelative, hasRealTime } from "../utils/format";
import Icon from "./ui/Icon.vue";
import Modal from "./ui/Modal.vue";

const workspace = useWorkspaceStore();

const props = defineProps<{
  groups: { group: string; hosts: Host[] }[];
  /** 顶层连接：不属于任何分组，直接显示在根层级。 */
  ungroupedHosts: Host[];
  hosts: Host[];
  sessions: SessionInfo[];
  view: MainView;
  filter: string;
  version: string;
  /**
   * 整个侧边栏是否折叠成图标条。
   * 注意与下面 `collapsed`（单个分组是否折叠）区分开。
   */
  rail?: boolean;
}>();

const emit = defineEmits<{
  connect: [host: Host];
  edit: [host: Host];
  remove: [host: Host];
  newHost: [];
  newHostInGroup: [group: string];
  /** 拖拽主机：group 为空表示移到最外层，不属于任何分组。 */
  moveHost: [host: Host, group: string];
  toggleCollapse: [];
  "update:filter": [value: string];
  "update:view": [view: MainView];
  openKeys: [];
}>();

const collapsed = ref<Set<string>>(new Set());
const selectedId = ref("");

function toggleGroup(group: string) {
  const next = new Set(collapsed.value);
  if (next.has(group)) next.delete(group);
  else next.add(group);
  collapsed.value = next;
}

const activeHostIds = computed(() => new Set(props.sessions.map((s) => s.host_id)));

function connectedCount(hostId: string) {
  return props.sessions.filter((s) => s.host_id === hostId && s.status === "active").length;
}

// ---------- 主机列表：分组行 + 顶层连接行 ----------
interface SidebarRow {
  key: string;
  group?: { group: string; hosts: Host[] };
  host?: Host;
  /** 主机所在分组；为空表示顶层连接。 */
  parentGroup?: string;
}

/** 分组内的主机缩进显示；无分组主机不套“未分组”节点，直接铺在根层级。 */
const rows = computed<SidebarRow[]>(() => {
  const out: SidebarRow[] = [];
  for (const group of props.groups) {
    out.push({ key: `g:${group.group}`, group });
    if (collapsed.value.has(group.group)) continue;
    for (const host of group.hosts) {
      out.push({ key: `h:${host.id}`, host, parentGroup: group.group });
    }
  }
  for (const host of props.ungroupedHosts) {
    out.push({ key: `h:${host.id}`, host });
  }
  return out;
});

// ---------- 拖拽分组 ----------
const draggingHostId = ref("");
const dropGroup = ref("");

function onHostDragStart(event: DragEvent, host: Host) {
  draggingHostId.value = host.id;
  if (event.dataTransfer) {
    event.dataTransfer.effectAllowed = "move";
    event.dataTransfer.setData("text/plain", host.id);
  }
}

function onDragEnd() {
  draggingHostId.value = "";
  dropGroup.value = "";
}

/** 列表空白区是“移到最外层”的落点。 */
function onRootDragOver() {
  if (!draggingHostId.value) return;
  dropGroup.value = "";
}

function onGroupDragOver(event: DragEvent, group: string) {
  if (!draggingHostId.value) return;
  event.preventDefault();
  if (event.dataTransfer) event.dataTransfer.dropEffect = "move";
  dropGroup.value = group;
}

function draggedHost(event: DragEvent): Host | undefined {
  const id = draggingHostId.value || event.dataTransfer?.getData("text/plain") || "";
  draggingHostId.value = "";
  dropGroup.value = "";
  return props.hosts.find((host) => host.id === id);
}

function onGroupDrop(event: DragEvent, group: string) {
  const host = draggedHost(event);
  if (host) emit("moveHost", host, group);
}

function onRootDrop(event: DragEvent) {
  const host = draggedHost(event);
  // 落在节点上时不改变分组；空白区才表示移到最外层。
  if ((event.target as HTMLElement | null)?.closest?.(".host, .host-group")) return;
  if (host) emit("moveHost", host, "");
}

// 收藏 / 历史已迁到顶部工具栏，作为右侧面板切换；这里只保留主视图。
const navItems: { key: MainView; label: string; icon: string; hint: string }[] = [
  { key: "terminal", label: "终端", icon: "terminal", hint: "终端标签页" },
  { key: "transfer", label: "传输", icon: "upload", hint: "SCP / SFTP / lrzsz" },
];

/** 活跃会话数：在传输视图下也能看到还有几个终端在跑。 */
const activeSessions = computed(
  () => props.sessions.filter((s) => s.status === "active").length,
);

function navTitle(item: { key: MainView; hint: string }) {
  if (item.key === "terminal" && activeSessions.value > 0) {
    return `${item.hint}（${activeSessions.value} 个活跃会话）`;
  }
  return item.hint;
}

// ---------- 分组管理 ----------
const UNGROUPED = "未分组";
type GroupMode = "create" | "rename" | "delete";

const groupDialogOpen = ref(false);
const groupMode = ref<GroupMode>("create");
const groupOriginal = ref("");
const groupName = ref("");
const groupMoveTo = ref("");
const groupBusy = ref(false);

/** 删除分组时可迁入的其它分组；"未分组"用空值表示。 */
const moveTargets = computed(() =>
  props.groups
    .map((g) => g.group)
    .filter((g) => g !== UNGROUPED && g !== groupOriginal.value),
);

const groupDialogTitle = computed(() => {
  if (groupMode.value === "create") return "新建分组";
  if (groupMode.value === "rename") return `重命名分组「${groupOriginal.value}」`;
  return `删除分组「${groupOriginal.value}」`;
});

function openGroupDialog(mode: GroupMode, name = "") {
  groupMode.value = mode;
  groupOriginal.value = name;
  groupName.value = mode === "rename" ? name : "";
  groupMoveTo.value = "";
  groupDialogOpen.value = true;
}

async function submitGroup() {
  groupBusy.value = true;
  try {
    let ok = false;
    if (groupMode.value === "create") {
      ok = await workspace.createGroup(groupName.value);
    } else if (groupMode.value === "rename") {
      const next = groupName.value.trim();
      if (!next || next === groupOriginal.value) return;
      ok = await workspace.renameGroup(groupOriginal.value, next);
      if (ok && collapsed.value.has(groupOriginal.value)) {
        toggleGroup(groupOriginal.value);
        toggleGroup(next);
      }
    } else {
      ok = await workspace.deleteGroup(groupOriginal.value, groupMoveTo.value);
      if (ok) collapsed.value.delete(groupOriginal.value);
    }
    if (ok) groupDialogOpen.value = false;
  } finally {
    groupBusy.value = false;
  }
}

// ---------- 分组右键菜单 ----------
// main.ts 的全局监听只 preventDefault（挡掉原生菜单里的"重新加载"），
// 并没有 stopPropagation，所以这里的自定义 contextmenu 仍能正常收到事件。
interface GroupMenuState {
  group: string;
  x: number;
  y: number;
}
const groupMenu = ref<GroupMenuState | null>(null);
const MENU_WIDTH = 176;
const MENU_HEIGHT = 124;

function openGroupMenu(event: MouseEvent, group: string) {
  event.preventDefault();
  groupMenu.value = {
    group,
    x: Math.max(4, Math.min(event.clientX, window.innerWidth - MENU_WIDTH - 4)),
    y: Math.max(4, Math.min(event.clientY, window.innerHeight - MENU_HEIGHT - 4)),
  };
}

function closeGroupMenu() {
  groupMenu.value = null;
}

function onGlobalPointerDown(event: PointerEvent) {
  if (groupMenu.value && !(event.target as Element)?.closest?.(".group-menu")) {
    closeGroupMenu();
  }
}

function onGlobalKeydown(event: KeyboardEvent) {
  if (event.key === "Escape") closeGroupMenu();
}

onMounted(() => {
  window.addEventListener("pointerdown", onGlobalPointerDown, true);
  window.addEventListener("keydown", onGlobalKeydown);
  window.addEventListener("blur", closeGroupMenu);
  window.addEventListener("resize", closeGroupMenu);
});

onBeforeUnmount(() => {
  window.removeEventListener("pointerdown", onGlobalPointerDown, true);
  window.removeEventListener("keydown", onGlobalKeydown);
  window.removeEventListener("blur", closeGroupMenu);
  window.removeEventListener("resize", closeGroupMenu);
});

function menuNewHost(group: string) {
  closeGroupMenu();
  emit("newHostInGroup", group);
}

function menuRename(group: string) {
  closeGroupMenu();
  openGroupDialog("rename", group);
}

function menuDelete(group: string) {
  closeGroupMenu();
  openGroupDialog("delete", group);
}

function menuToggle(group: string) {
  closeGroupMenu();
  toggleGroup(group);
}
</script>

<template>
  <aside class="sidebar" :class="{ 'sidebar--rail': props.rail }">
    <!-- 折叠态：只留图标条，主机列表整体隐藏。 -->
    <template v-if="props.rail">
      <div class="rail">
        <button
          class="rail__btn rail__btn--brand"
          title="展开侧边栏 (Ctrl+B)"
          @click="emit('toggleCollapse')"
        >
          <Icon name="terminal" :size="17" :stroke="2" />
        </button>

        <button class="rail__btn" title="新建主机 (Ctrl+T)" @click="emit('newHost')">
          <Icon name="plus" :size="15" :stroke="2.1" />
        </button>

        <div class="rail__sep" />

        <button
          v-for="item in navItems"
          :key="item.key"
          class="rail__btn"
          :class="{ 'rail__btn--active': props.view === item.key }"
          :title="navTitle(item)"
          @click="emit('update:view', item.key)"
        >
          <Icon :name="item.icon" :size="16" />
          <span
            v-if="item.key === 'terminal' && activeSessions > 0"
            class="rail__badge"
          >{{ activeSessions }}</span>
        </button>

        <div class="spacer" />

        <button class="rail__btn" title="密钥管理" @click="emit('openKeys')">
          <Icon name="key" :size="15" />
        </button>
        <button class="rail__btn rail__btn--expand" title="展开侧边栏 (Ctrl+B)" @click="emit('toggleCollapse')">
          <Icon name="panel-left" :size="15" />
        </button>
      </div>
    </template>

    <template v-else>
    <header class="sidebar__brand">
      <div class="sidebar__logo">
        <Icon name="terminal" :size="17" :stroke="2" />
      </div>
      <div class="sidebar__brand-text">
        <strong>terminal-fly</strong>
        <span class="faint">{{ props.version }}</span>
      </div>
      <div class="sidebar__tools">
        <button class="icon-btn" title="密钥管理" @click="emit('openKeys')">
          <Icon name="key" :size="15" />
        </button>
      </div>
        <button class="sidebar__new" title="新建主机 (Ctrl+T)" @click="emit('newHost')">
          <Icon name="plus" :size="15" :stroke="2.1" />
        </button>
        <button
          class="icon-btn sidebar__collapse"
          title="折叠侧边栏 (Ctrl+B)"
          @click="emit('toggleCollapse')"
        >
          <Icon name="panel-left" :size="15" />
        </button>
    </header>

    <div class="sidebar__search">
      <Icon name="search" :size="14" class="sidebar__search-icon" />
      <input
        :value="props.filter"
        placeholder="搜索主机 / 地址 / 标签"
        spellcheck="false"
        @input="emit('update:filter', ($event.target as HTMLInputElement).value)"
      />
      <button
        v-if="props.filter"
        class="icon-btn"
        title="清空"
        @click="emit('update:filter', '')"
      >
        <Icon name="x" :size="13" />
      </button>
    </div>

    <div class="sidebar__section-head">
      <span>主机分组</span>
      <span class="faint">{{ props.groups.length }}</span>
      <div class="spacer" />
      <button class="icon-btn" title="新建分组" @click="openGroupDialog('create')">
        <Icon name="folder-plus" :size="13" />
      </button>
    </div>

    <div
      class="sidebar__list"
      :class="{ 'sidebar__list--drop-root': draggingHostId && !dropGroup }"
      @dragover.prevent="onRootDragOver"
      @drop.prevent="onRootDrop"
    >
      <div v-if="rows.length === 0" class="empty">
        <Icon name="server" :size="22" />
        <p v-if="props.hosts.length === 0">还没有主机<br />点击右上角 + 添加第一台</p>
        <p v-else>没有匹配的主机</p>
      </div>

      <template v-for="row in rows" :key="row.key">
        <!-- 分组节点：文件夹图标 + 计数徽标作为明显标识；拖主机到此处即移入。 -->
        <div
          v-if="row.group"
          class="host-group"
          :class="{ 'host-group--drop': dropGroup === row.group.group }"
          @dragover.stop.prevent="onGroupDragOver($event, row.group.group)"
          @drop.stop.prevent="onGroupDrop($event, row.group.group)"
        >
          <div class="host-group__head-row" @contextmenu="openGroupMenu($event, row.group.group)">
            <button
              class="host-group__head"
              :title="`分组：${row.group.group} · 拖拽主机到此处移入`"
              @click="toggleGroup(row.group.group)"
            >
              <Icon name="folder" :size="12" class="host-group__icon" />
              <Icon
                :name="collapsed.has(row.group.group) ? 'chevron-right' : 'chevron-down'"
                :size="12"
              />
              <span class="truncate">{{ row.group.group }}</span>
              <span class="host-group__count">{{ row.group.hosts.length }}</span>
            </button>
            <div class="host-group__tools">
              <button
                class="icon-btn"
                title="在此分组新建主机"
                @click.stop="emit('newHostInGroup', row.group.group)"
              >
                <Icon name="plus" :size="12" />
              </button>
              <button
                class="icon-btn"
                title="重命名分组"
                @click.stop="openGroupDialog('rename', row.group.group)"
              >
                <Icon name="edit" :size="12" />
              </button>
              <button
                class="icon-btn icon-btn--danger"
                title="删除分组"
                @click.stop="openGroupDialog('delete', row.group.group)"
              >
                <Icon name="trash" :size="12" />
              </button>
            </div>
          </div>
        </div>

        <!-- 连接节点：组内缩进；无 parentGroup 的顶层连接不带任何分组标识。 -->
        <div
          v-else-if="row.host"
          class="host"
          :class="{
            'host--selected': selectedId === row.host.id,
            'host--in-group': !!row.parentGroup,
          }"
          :title="`${row.host.username}@${row.host.address}:${row.host.port} · 拖拽可移入分组，拖到空白处移到最外层`"
          draggable="true"
          @click="selectedId = row.host.id"
          @dblclick="emit('connect', row.host)"
          @dragstart="onHostDragStart($event, row.host)"
          @dragend="onDragEnd"
          @dragover.stop.prevent="
            row.parentGroup ? onGroupDragOver($event, row.parentGroup) : onRootDragOver()
          "
          @drop.stop.prevent="
            row.parentGroup ? onGroupDrop($event, row.parentGroup) : onRootDrop($event)
          "
        >
          <span class="host__dot" :style="{ background: row.host.color || 'var(--text-faint)' }" />
          <div class="host__main">
            <div class="host__name truncate">{{ row.host.name }}</div>
            <div class="host__addr truncate">
              {{ row.host.username }}@{{ row.host.address }}
              <span v-if="hasRealTime(row.host.last_used_at)" class="faint">· {{ formatRelative(row.host.last_used_at) }}</span>
            </div>
          </div>
          <span v-if="connectedCount(row.host.id) > 0" class="host__badge">
            {{ connectedCount(row.host.id) }}
          </span>
          <div class="host__actions">
            <button class="icon-btn" title="连接" @click.stop="emit('connect', row.host)">
              <Icon name="play" :size="13" />
            </button>
            <button class="icon-btn" title="编辑" @click.stop="emit('edit', row.host)">
              <Icon name="edit" :size="13" />
            </button>
            <button
              class="icon-btn icon-btn--danger"
              title="删除"
              @click.stop="emit('remove', row.host)"
            >
              <Icon name="trash" :size="13" />
            </button>
          </div>
        </div>
      </template>
    </div>

    <!-- 底部导航只承载"切换主视图"；收藏/历史在工具栏右侧，设置也在工具栏。 -->
    <nav class="sidebar__nav">
      <div class="nav-track" role="tablist" aria-label="主视图">
        <button
          v-for="item in navItems"
          :key="item.key"
          class="nav-btn"
          :class="{ 'nav-btn--active': props.view === item.key }"
          :title="navTitle(item)"
          role="tab"
          :aria-selected="props.view === item.key"
          @click="emit('update:view', item.key)"
        >
          <span class="nav-btn__icon">
            <Icon :name="item.icon" :size="16" />
          </span>
          <span class="nav-btn__label">{{ item.label }}</span>
          <span
            v-if="item.key === 'terminal' && activeSessions > 0"
            class="nav-btn__badge"
          >
            {{ activeSessions }}
          </span>
        </button>
        <button class="nav-collapse" title="折叠侧边栏 (Ctrl+B)" @click="emit('toggleCollapse')">
          <Icon name="chevron-left" :size="14" />
        </button>
      </div>
    </nav>

    <Teleport to="body">
      <div
        v-if="groupMenu"
        class="group-menu"
        :style="{ left: `${groupMenu.x}px`, top: `${groupMenu.y}px` }"
        role="menu"
        @contextmenu.prevent
      >
        <button role="menuitem" @click="menuNewHost(groupMenu.group)">
          <Icon name="plus" :size="13" /> 在此分组新建主机
        </button>
        <template v-if="groupMenu.group !== UNGROUPED">
          <div class="group-menu__sep" />
          <button role="menuitem" @click="menuRename(groupMenu.group)">
            <Icon name="edit" :size="13" /> 重命名分组
          </button>
          <button role="menuitem" class="group-menu__danger" @click="menuDelete(groupMenu.group)">
            <Icon name="trash" :size="13" /> 删除分组
          </button>
        </template>
        <div class="group-menu__sep" />
        <button role="menuitem" @click="menuToggle(groupMenu.group)">
          <Icon name="chevron-down" :size="13" /> 折叠 / 展开
        </button>
      </div>
    </Teleport>

    <Modal
      :open="groupDialogOpen"
      :title="groupDialogTitle"
      :width="'400px'"
      @close="groupDialogOpen = false"
    >
      <div v-if="groupMode === 'delete'" class="group-form">
        <p class="group-note">
          组内 {{ props.groups.find((g) => g.group === groupOriginal)?.hosts.length ?? 0 }} 台主机将移动到所选位置，主机本身不会被删除。
        </p>
        <div class="field">
          <label>移动到</label>
          <select v-model="groupMoveTo">
            <option value="">未分组</option>
            <option v-for="name in moveTargets" :key="name" :value="name">{{ name }}</option>
          </select>
        </div>
      </div>
      <div v-else class="field">
        <label>分组名称 *</label>
        <input
          v-model="groupName"
          placeholder="例如：生产环境"
          spellcheck="false"
          @keyup.enter="submitGroup"
        />
      </div>
      <template #footer>
        <button class="btn" :disabled="groupBusy" @click="groupDialogOpen = false">取消</button>
        <button
          class="btn"
          :class="groupMode === 'delete' ? 'btn--danger' : 'btn--primary'"
          :disabled="groupBusy || (groupMode !== 'delete' && !groupName.trim())"
          @click="submitGroup"
        >
          {{ groupBusy ? "处理中…" : groupMode === 'delete' ? "删除分组" : "确定" }}
        </button>
      </template>
    </Modal>
    </template>
  </aside>
</template>

<style scoped>
.sidebar {
  display: flex;
  flex-direction: column;
  /* 宽度由 App.vue 的 sidebarStyle 注入，这里只作兜底。 */
  width: 262px;
  flex-shrink: 0;
  background: var(--bg-elevated);
  border-right: 1px solid var(--border);
  min-height: 0;
  overflow: hidden;
}

/* ---------- 折叠态图标条 ---------- */
.rail {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 2px;
  height: 100%;
  padding: 11px 0 10px;
  min-height: 0;
}

.rail__btn {
  position: relative;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 34px;
  height: 30px;
  flex-shrink: 0;
  border-radius: 7px;
  color: var(--text-dim);
  transition:
    background 0.12s ease,
    color 0.12s ease;
}

.rail__btn:hover {
  background: var(--panel-2);
  color: var(--text);
}

.rail__btn--active {
  background: var(--accent-soft);
  color: var(--accent);
}

/* 顶端品牌按钮与底部展开按钮：用品牌色提示可点击。 */
.rail__btn--brand {
  color: var(--accent);
  margin-bottom: 4px;
}

.rail__btn--expand {
  color: var(--accent);
  background: var(--accent-soft);
}

.rail__btn--expand:hover {
  background: var(--accent);
  color: var(--accent-text);
}

.rail__sep {
  width: 22px;
  height: 1px;
  margin: 6px 0;
  background: var(--border);
  flex-shrink: 0;
}

.rail__badge {
  position: absolute;
  top: 1px;
  right: 1px;
  min-width: 14px;
  height: 14px;
  padding: 0 3px;
  border-radius: 7px;
  background: var(--accent);
  color: var(--accent-text);
  font-size: 9px;
  font-weight: 700;
  line-height: 14px;
  text-align: center;
}

.sidebar__brand {
  display: flex;
  align-items: center;
  gap: 7px;
  padding: 11px 10px 9px;
}

.sidebar__tools {
  display: flex;
  align-items: center;
  gap: 1px;
  flex-shrink: 0;
}

.sidebar__brand .icon-btn {
  width: 26px;
  height: 26px;
  flex-shrink: 0;
}

/* 新建主机是这一栏唯一的主操作，用实心 accent 与两个次要图标区分开。 */
.sidebar__new {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 26px;
  height: 26px;
  flex-shrink: 0;
  border-radius: 7px;
  background: var(--accent);
  color: var(--accent-text);
  transition: background 0.12s ease;
}

.sidebar__new:hover {
  background: var(--accent-hover);
}

.sidebar__new:focus-visible {
  outline: 2px solid var(--accent);
  outline-offset: 2px;
}

.sidebar__logo {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  border-radius: 8px;
  background: var(--accent-soft);
  color: var(--accent);
  flex-shrink: 0;
}

.sidebar__brand-text {
  display: flex;
  flex-direction: column;
  line-height: 1.25;
  flex: 1;
  min-width: 0;
}

.sidebar__brand-text strong {
  font-size: 12.5px;
  letter-spacing: -0.01em;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.sidebar__brand-text span {
  font-size: 10.5px;
}

.sidebar__search {
  position: relative;
  display: flex;
  align-items: center;
  margin: 0 10px 8px;
}

.sidebar__search input {
  width: 100%;
  padding: 6px 28px 6px 28px;
  font-size: 12.5px;
  background: var(--panel-2);
}

.sidebar__search-icon {
  position: absolute;
  left: 9px;
  color: var(--text-faint);
  pointer-events: none;
}

.sidebar__search .icon-btn {
  position: absolute;
  right: 3px;
  width: 22px;
  height: 22px;
}

.sidebar__section-head {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 2px 12px 4px;
  font-size: 10.5px;
  font-weight: 600;
  letter-spacing: 0.04em;
  color: var(--text-faint);
}

.sidebar__section-head .icon-btn {
  width: 22px;
  height: 22px;
  margin-right: -3px;
}

.sidebar__list {
  flex: 1;
  overflow-y: auto;
  padding: 0 6px 8px;
  min-height: 0;
}

.spacer {
  flex: 1;
}

.host-group {
  margin-bottom: 2px;
}

.host-group__head-row {
  display: flex;
  align-items: center;
  gap: 1px;
}

.host-group__head {
  display: flex;
  align-items: center;
  gap: 5px;
  flex: 1;
  min-width: 0;
  padding: 5px 6px;
  border-radius: var(--radius-sm);
  font-size: 11px;
  font-weight: 600;
  letter-spacing: 0.03em;
  text-transform: uppercase;
  color: var(--text-faint);
  text-align: left;
}

.host-group__head:hover {
  background: var(--panel-2);
}

/* 分组标题用文件夹图标 + 主题色 + 计数徽标，和普通连接明显区分。 */
.host-group__icon {
  color: var(--accent);
}

.host-group--drop .host-group__head {
  background: var(--accent-soft);
  outline: 1px dashed var(--accent);
  outline-offset: -1px;
}

/* 拖到列表空白区表示移到最外层。 */
.sidebar__list--drop-root {
  outline: 1px dashed var(--accent);
  outline-offset: -3px;
}

/* 常驻显示：悬停才出现的话用户根本不知道分组可以重命名/删除。 */
.host-group__tools {
  display: flex;
  align-items: center;
  gap: 0;
  padding-right: 2px;
  opacity: 0.5;
  transition: opacity 0.12s ease;
}

.host-group__head-row:hover .host-group__tools {
  opacity: 1;
}

.host-group__tools .icon-btn {
  width: 22px;
  height: 22px;
  color: var(--text-faint);
}

.group-form {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.group-note {
  margin: 0;
  font-size: 12px;
  line-height: 1.5;
  color: var(--text-dim);
}

.group-menu {
  position: fixed;
  z-index: 900;
  width: 176px;
  padding: 4px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--bg-elevated);
  box-shadow: var(--shadow-md);
}

.group-menu button {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  padding: 6px 8px;
  border-radius: var(--radius-sm);
  font-size: 12px;
  color: var(--text-dim);
  text-align: left;
}

.group-menu button:hover {
  background: var(--panel-2);
  color: var(--text);
}

.group-menu__danger:hover {
  background: var(--danger-soft);
  color: var(--danger);
}

.group-menu__sep {
  height: 1px;
  margin: 4px 6px;
  background: var(--border);
}

.host-group__count {
  margin-left: auto;
  min-width: 17px;
  padding: 1px 5px;
  border-radius: 999px;
  background: var(--accent-soft);
  color: var(--accent);
  font-size: 10px;
  font-weight: 600;
  text-align: center;
}

.host {
  position: relative;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 8px;
  border-radius: var(--radius-sm);
  cursor: grab;
  user-select: none;
  transition: background 0.1s ease;
}

.host:active {
  cursor: grabbing;
}

/* 组内连接缩进一层，和 db-fly 的「分组 → 连接」层级一致。 */
.host--in-group {
  padding-left: 18px;
}

.host:hover {
  background: var(--panel-2);
}

.host--selected {
  background: var(--accent-soft);
}

.host__dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  flex-shrink: 0;
}

.host__main {
  flex: 1;
  min-width: 0;
  line-height: 1.35;
}

.host__name {
  font-size: 12.5px;
  font-weight: 500;
}

.host__addr {
  font-size: 11px;
  color: var(--text-faint);
  font-family: var(--font-mono);
}

.host__badge {
  min-width: 17px;
  height: 17px;
  padding: 0 4px;
  border-radius: 999px;
  background: var(--accent);
  color: var(--accent-text);
  font-size: 10.5px;
  font-weight: 600;
  display: inline-flex;
  align-items: center;
  justify-content: center;
}

.host__actions {
  display: none;
  align-items: center;
  gap: 1px;
  position: absolute;
  right: 4px;
  padding-left: 12px;
  background: linear-gradient(to right, transparent, var(--panel-2) 26%);
  border-radius: var(--radius-sm);
}

.host:hover .host__actions {
  display: flex;
}

.host:hover .host__badge {
  display: none;
}

.host__actions .icon-btn {
  width: 22px;
  height: 22px;
}

.sidebar__nav {
  flex-shrink: 0;
  padding: 7px 9px 9px;
  border-top: 1px solid var(--border);
}

/* 分段控件：四个等宽单元共享一条轨道，选中态用 accent-soft 抬起来。
   用 accent 而非 bg-elevated 做选中底色 —— 本项目的深色主题里 elevated
   比 panel-2 更暗，"抬高"的视觉语义会反过来。 */
.nav-track {
  display: flex;
  gap: 2px;
  padding: 3px;
  border-radius: 10px;
  background: var(--panel-2);
  align-items: stretch;
}

/*
 * 折叠按钮独立于分段控件之外，视觉上是一条细缝里的图标，
 * 不抢四个视图单元的注意力。
 */
.nav-collapse {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 20px;
  flex-shrink: 0;
  border-radius: 7px;
  color: var(--text-faint);
  transition:
    background 0.12s ease,
    color 0.12s ease;
}

.nav-collapse:hover {
  background: var(--bg-elevated);
  color: var(--text);
}

.nav-collapse:focus-visible {
  outline: 2px solid var(--accent);
  outline-offset: -1px;
}

.nav-btn {
  position: relative;
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 3px;
  padding: 5px 2px 4px;
  border-radius: 7px;
  color: var(--text-dim);
  transition: background 0.12s ease, color 0.12s ease;
}

.nav-btn:hover {
  background: var(--panel-3);
  color: var(--text);
}

.nav-btn:focus-visible {
  outline: 2px solid var(--accent);
  outline-offset: -2px;
}

.nav-btn--active,
.nav-btn--active:hover {
  background: var(--accent-soft);
  color: var(--accent);
}

.nav-btn__icon {
  position: relative;
  display: inline-flex;
}

.nav-btn__label {
  font-size: 11px;
  font-weight: 500;
  line-height: 1.15;
  white-space: nowrap;
}

.nav-btn--active .nav-btn__label {
  font-weight: 600;
}

/* 徽标挂在单元右上角而不是图标角上：终端图标是个方框，压住它的角会让图标看着缺一块。 */
.nav-btn__badge {
  position: absolute;
  top: 2px;
  right: 2px;
  min-width: 13px;
  height: 13px;
  padding: 0 3px;
  border-radius: 999px;
  background: var(--accent);
  color: var(--accent-text);
  font-size: 9px;
  font-weight: 700;
  line-height: 13px;
  text-align: center;
}
</style>
