<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";

import type { Preferences, SessionInfo } from "../api/types";
import { isConnecting, isFailed } from "../runtime/connectLog";
import {
  computeLayout,
  usePanesStore,
  type DividerSlot,
  type PaneRect,
  type SplitDir,
} from "../stores/panes";
import { useWorkspaceStore } from "../stores/workspace";
import { TAB_GROUP_COLORS } from "../utils/tabGroups";
import ConnectLogPane from "./ConnectLogPane.vue";
import TerminalPane from "./TerminalPane.vue";
import Icon from "./ui/Icon.vue";

const props = defineProps<{
  sessions: SessionInfo[];
  activeId: string;
  preferences: Preferences | null;
}>();

const emit = defineEmits<{
  activate: [id: string];
  close: [id: string];
  closeMany: [ids: string[]];
  /** 重连断开的会话：传会话 ID，由上层原位替换标签。 */
  reconnect: [sessionId: string];
  /** 新区域还没有会话，交给上层打开快速连接面板。 */
  pick: [leafId: string];
}>();

const ws = useWorkspaceStore();
const panes = usePanesStore();
const paneRefs = ref<Record<string, InstanceType<typeof TerminalPane>>>({});

/** 区域标签栏高度，与样式里的 .region__tabs 保持一致（终端层要扣掉它）。 */
const TAB_H = 34;

function setPane(id: string, el: unknown) {
  if (el) paneRefs.value[id] = el as InstanceType<typeof TerminalPane>;
}

/** 向当前活动终端写入命令（收藏面板/历史面板调用）。 */
function sendCommand(command: string, execute: boolean) {
  const pane = paneRefs.value[props.activeId];
  pane?.sendCommand(command, execute);
}

/** 面板切换回终端时重新适配尺寸（display:none 期间无法测量容器）。 */
function fitActive() {
  paneRefs.value[props.activeId]?.fit();
}

/**
 * 让所有已挂载的终端重新适配尺寸。
 * 侧边栏调宽/折叠、分屏比例变化后，非活动分屏的容器尺寸也变了；
 * 只 fit 当前活动页的话，其余分屏会停留在旧列数上。
 */
function fitAll() {
  for (const pane of Object.values(paneRefs.value)) pane?.fit();
}

defineExpose({ sendCommand, fitActive, fitAll, splitRight, splitDown, closeActivePane });

// ---------- 分屏布局 ----------
/**
 * 拖拽分隔条时用临时比例渲染，松手才写回 store：
 * 逐帧提交会让每个分屏都重新 fit，拖动明显发涩。
 */
const drag = ref<{ id: string; dir: SplitDir; node: PaneRect; ratio: number } | null>(null);
const gridEl = ref<HTMLElement | null>(null);

const view = computed(() =>
  computeLayout(panes.root, drag.value ? { id: drag.value.id, ratio: drag.value.ratio } : null),
);

function regionStyle(rect: PaneRect) {
  return {
    left: `${rect.x}%`,
    top: `${rect.y}%`,
    width: `${rect.w}%`,
    height: `${rect.h}%`,
  };
}

/** 终端槽位：区域的矩形再往下让出一条标签栏。 */
function bodyStyle(rect: PaneRect) {
  return {
    left: `${rect.x}%`,
    top: `calc(${rect.y}% + ${TAB_H}px)`,
    width: `${rect.w}%`,
    height: `calc(${rect.h}% - ${TAB_H}px)`,
  };
}

function dividerStyle(divider: DividerSlot) {
  return divider.dir === "row"
    ? { left: `${divider.rect.x}%`, top: `${divider.rect.y}%`, height: `${divider.rect.h}%` }
    : { top: `${divider.rect.y}%`, left: `${divider.rect.x}%`, width: `${divider.rect.w}%` };
}

// ---------- 区域内的标签 ----------
const sessionMap = computed(() => {
  const map = new Map<string, SessionInfo>();
  for (const session of props.sessions) map.set(session.id, session);
  return map;
});

/** 某块区域的标签，顺序即标签栏顺序（由分屏 store 持有）。 */
function regionSessions(leafId: string): SessionInfo[] {
  const list: SessionInfo[] = [];
  for (const id of panes.tabsOf(leafId)) {
    const session = sessionMap.value.get(id);
    if (session) list.push(session);
  }
  return list;
}

function groupOf(sessionId: string): string {
  return ws.sessionGroup[sessionId] ?? "";
}

/** 解析 "#rrggbb"，解析不了就退回主题色。 */
function rgbOf(hex: string): [number, number, number] {
  const raw = hex.replace("#", "");
  if (raw.length !== 6) return [45, 212, 191];
  return [
    Number.parseInt(raw.slice(0, 2), 16),
    Number.parseInt(raw.slice(2, 4), 16),
    Number.parseInt(raw.slice(4, 6), 16),
  ];
}

/**
 * 把分组色转成指定透明度的 rgba，作为 CSS 变量喂给样式。
 * 不用 color-mix()：Wails 的 WebView 版本跨度较大，rgba 最稳。
 */
function tint(hex: string, alpha: number): string {
  const [red, green, blue] = rgbOf(hex);
  return `rgba(${red}, ${green}, ${blue}, ${alpha})`;
}

/**
 * 浅色主题下分组色直接当文字色会看不清（亮绿/亮黄压在白底上）。
 * 预生成一份压暗的版本，由 CSS 按 data-theme 切换。
 */
function ink(hex: string): string {
  const [red, green, blue] = rgbOf(hex);
  const dim = (value: number) => Math.round(value * 0.52);
  return `rgb(${dim(red)}, ${dim(green)}, ${dim(blue)})`;
}

function isHidden(groupId: string): boolean {
  return Boolean(groupId) && ws.hiddenGroups.includes(groupId);
}

/** 收起的分组不渲染标签，所以"看得见的标签"要单独算一遍。 */
function visibleSessions(leafId: string): SessionInfo[] {
  return regionSessions(leafId).filter((session) => !isHidden(groupOf(session.id)));
}

function regionGroups(leafId: string) {
  const present = new Set<string>();
  for (const session of regionSessions(leafId)) {
    const gid = groupOf(session.id);
    if (gid) present.add(gid);
  }
  return ws.tabGroups.filter((group) => present.has(group.id));
}

function sessionsInGroup(leafId: string, groupId: string): SessionInfo[] {
  return regionSessions(leafId).filter((session) => groupOf(session.id) === groupId);
}

function regionUngrouped(leafId: string): SessionInfo[] {
  return regionSessions(leafId).filter((session) => !groupOf(session.id));
}

/**
 * 区域里真正要显示的标签。活动标签被收起的分组藏起来时，
 * 自动退到第一张可见标签，避免整块区域白掉。
 */
function effectiveActive(leafId: string): string {
  const leaf = panes.findLeaf(leafId);
  if (!leaf) return "";
  const list = visibleSessions(leafId);
  if (list.some((session) => session.id === leaf.activeId)) return leaf.activeId;
  return list[0]?.id ?? "";
}

function regionMeta(leafId: string): string {
  const session = sessionMap.value.get(effectiveActive(leafId));
  return session ? `${session.username}@${session.address}` : "";
}

/** 不在任何区域里的会话仍然挂载（保活），只是不占位置。 */
function slotStyle(sessionId: string) {
  const leafId = panes.regionOf(sessionId);
  const rect = leafId ? panes.rectOf(leafId) : null;
  if (!rect) return { display: "none" };
  const shown = effectiveActive(leafId) === sessionId;
  return { ...bodyStyle(rect), display: shown ? undefined : "none" };
}

function focusRegion(leafId: string) {
  panes.focus(leafId);
  const sessionId = effectiveActive(leafId);
  if (sessionId && sessionId !== props.activeId) emit("activate", sessionId);
}

function onSlotMouseDown(sessionId: string) {
  // 点哪块区域的终端就切到那个会话：Ctrl+W 关的、状态栏显示的都是它。
  if (sessionId !== props.activeId) emit("activate", sessionId);
}

// ---------- 分屏动作 ----------
/**
 * 切分指定区域。
 * 源区域还有别的标签时，当前标签连同会话一起搬进新区域；
 * 只剩一张标签时新区域留空，直接打开快速连接面板——
 * "分屏"永远是多出一块区域，不会出现点了没反应的情况。
 */
function splitRegion(leafId: string, dir: SplitDir) {
  panes.focus(leafId);
  const created = panes.split(dir);
  if (!created) return;
  if (created.tabs.length === 0) emit("pick", created.id);
  nextTick(() => fitAll());
}

function splitRight() {
  splitRegion(panes.focusedLeafId, "row");
}

function splitDown() {
  splitRegion(panes.focusedLeafId, "col");
}

/** 从标签右键菜单分屏：先把这张标签设为该区域的活动标签，它才会被搬过去。 */
function splitTabIntoPane(sessionId: string, dir: SplitDir) {
  menu.value = null;
  const leafId = panes.regionOf(sessionId);
  if (!leafId) return;
  panes.activateIn(leafId, sessionId);
  splitRegion(leafId, dir);
}

function closeRegion(leafId: string) {
  panes.closeLeaf(leafId);
  nextTick(() => fitAll());
}

/** Alt+Shift+W：关掉焦点区域，组内标签并入相邻区域，会话一个都不关。 */
function closeActivePane() {
  if (panes.leafCount <= 1) return;
  closeRegion(panes.focusedLeafId);
}

function pickIn(leafId: string) {
  panes.focus(leafId);
  emit("pick", leafId);
}

// 焦点区域换了活动标签时，把全局 activeSessionId 一起带过去。
watch(
  () => panes.focusedLeaf?.activeId ?? "",
  (sessionId) => {
    if (sessionId && sessionId !== props.activeId) emit("activate", sessionId);
  },
);

// 兜底：会话列表里已经没有的会话，不能继续挂在区域里（否则标签点开是空的）。
watch(
  () => props.sessions.map((session) => session.id).join(","),
  () => {
    const alive = new Set(props.sessions.map((session) => session.id));
    for (const leaf of panes.leaves) {
      for (const id of [...leaf.tabs]) {
        if (!alive.has(id)) panes.detach(id);
      }
    }
  },
);

// ---------- 分隔条拖拽 ----------
function onDividerDown(event: PointerEvent, divider: DividerSlot) {
  if (event.button !== 0) return;
  event.preventDefault();
  event.stopPropagation();
  drag.value = { id: divider.id, dir: divider.dir, node: divider.node, ratio: divider.ratio };
  document.body.classList.add(`is-resizing-split-${divider.dir}`);
  (event.currentTarget as HTMLElement).setPointerCapture?.(event.pointerId);
  window.addEventListener("pointermove", onDividerMove);
  window.addEventListener("pointerup", onDividerUp);
  window.addEventListener("pointercancel", onDividerUp);
}

function onDividerMove(event: PointerEvent) {
  const state = drag.value;
  const grid = gridEl.value;
  if (!state || !grid) return;
  const box = grid.getBoundingClientRect();
  if (state.dir === "row") {
    const left = box.left + (state.node.x / 100) * box.width;
    const width = (state.node.w / 100) * box.width;
    if (width < 40) return;
    state.ratio = clampRatio((event.clientX - left) / width);
  } else {
    const top = box.top + (state.node.y / 100) * box.height;
    const height = (state.node.h / 100) * box.height;
    if (height < 40) return;
    state.ratio = clampRatio((event.clientY - top) / height);
  }
}

function onDividerUp() {
  window.removeEventListener("pointermove", onDividerMove);
  window.removeEventListener("pointerup", onDividerUp);
  window.removeEventListener("pointercancel", onDividerUp);
  if (drag.value) {
    document.body.classList.remove(`is-resizing-split-${drag.value.dir}`);
    panes.setRatio(drag.value.id, drag.value.ratio);
  }
  drag.value = null;
  nextTick(() => fitAll());
}

function clampRatio(value: number): number {
  return Math.min(0.85, Math.max(0.15, value));
}

// ---------- 右键菜单 ----------
type MenuKind = "tab" | "group";
interface MenuState {
  kind: MenuKind;
  id: string;
  /** 分组菜单来自哪块区域：组内标签的计数与"关闭组内标签"都只作用于这块区域。 */
  leafId: string;
  x: number;
  y: number;
}
const menu = ref<MenuState | null>(null);
const menuEl = ref<HTMLElement | null>(null);
/** 贴近视口边缘时把菜单整体推回来，避免被裁掉。 */
const menuShift = ref({ x: 0, y: 0 });

function openMenu(event: MouseEvent, kind: MenuKind, id: string, leafId = "") {
  event.preventDefault();
  event.stopPropagation();
  menu.value = { kind, id, leafId, x: event.clientX, y: event.clientY };
}

function closeMenu() {
  menu.value = null;
}

watch(menu, async (state) => {
  menuShift.value = { x: 0, y: 0 };
  if (!state) return;
  await nextTick();
  const el = menuEl.value;
  if (!el) return;
  const box = el.getBoundingClientRect();
  menuShift.value = {
    x: Math.min(0, window.innerWidth - 10 - box.right),
    y: Math.min(0, window.innerHeight - 10 - box.bottom),
  };
});

const menuStyle = computed(() => {
  if (!menu.value) return {};
  return {
    left: `${menu.value.x + menuShift.value.x}px`,
    top: `${menu.value.y + menuShift.value.y}px`,
  };
});

function groupById(groupId: string) {
  return ws.tabGroups.find((group) => group.id === groupId) ?? null;
}

function closeTab(id: string) {
  emit("close", id);
  menu.value = null;
}

/** 只有断开或连接失败的标签才提供重连。 */
function canReconnect(id: string) {
  const status = ws.sessions.find((s) => s.id === id)?.status;
  return status === "closed" || status === "error";
}

function reconnectTab(id: string) {
  if (!canReconnect(id)) return;
  emit("reconnect", id);
  menu.value = null;
}

function moveTabTo(sessionId: string, groupId: string) {
  // 点当前所属分组不应把标签重新排到组尾，直接关掉菜单即可。
  if (groupOf(sessionId) !== groupId) ws.moveSessionToGroup(sessionId, groupId);
  menu.value = null;
}

function closeGroup(leafId: string, groupId: string) {
  const ids = sessionsInGroup(leafId, groupId).map((session) => session.id);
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

function setGroupColor(groupId: string, color: string) {
  const group = groupById(groupId);
  if (!group) return;
  ws.renameTabGroup(groupId, group.name, color);
  menu.value = null;
}

// ---------- 分组内联重命名 ----------
/**
 * 双击组名就地变成输入框，回车/失焦提交，Esc 放弃。
 *
 * 组名同时是"收起分组"的点击热区，两者在同一个元素上：单击延迟一小会儿再执行，
 * 双击时把这次待执行的收起取消掉。箭头、圆点、计数这些明确不是组名的位置
 * 仍然立即收起，不背这个延迟。
 */
const editingGroupId = ref("");
const editingName = ref("");
let renameInput: HTMLInputElement | null = null;
let groupClickTimer = 0;

function setRenameInput(el: unknown) {
  renameInput = (el as HTMLInputElement | null) ?? null;
}

function onGroupHeadClick(groupId: string) {
  if (editingGroupId.value === groupId) return;
  window.clearTimeout(groupClickTimer);
  groupClickTimer = window.setTimeout(() => {
    groupClickTimer = 0;
    ws.toggleGroupHidden(groupId);
  }, 220);
}

async function startRenameGroup(groupId: string) {
  const group = groupById(groupId);
  if (!group) return;
  window.clearTimeout(groupClickTimer);
  groupClickTimer = 0;
  menu.value = null;
  editingGroupId.value = groupId;
  editingName.value = group.name;
  await nextTick();
  renameInput?.focus();
  renameInput?.select();
}

function commitGroupName() {
  const id = editingGroupId.value;
  if (!id) return;
  const next = editingName.value;
  editingGroupId.value = "";
  const group = groupById(id);
  if (!group || group.name === next.trim()) return;
  ws.renameTabGroup(id, next, group.color);
}

function cancelGroupName() {
  editingGroupId.value = "";
}

// ---------- 拖拽 ----------
type DropZone = "before" | "into" | "after";

const draggingId = ref("");
/** region:<leafId> | group:<groupId> | tab:<id>:before|into|after */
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

/** 标签左 30% 插到前面、右 30% 插到后面，中间 40% 是"并进同一个分组"。 */
function zoneOf(event: DragEvent, el: HTMLElement): DropZone {
  const rect = el.getBoundingClientRect();
  const x = event.clientX - rect.left;
  if (x < rect.width * 0.3) return "before";
  if (x > rect.width * 0.7) return "after";
  return "into";
}

function onTabDragOver(event: DragEvent, targetId: string) {
  if (!draggingId.value || draggingId.value === targetId) return;
  event.preventDefault();
  event.stopPropagation();
  clearHoverTimer();
  const zone = zoneOf(event, event.currentTarget as HTMLElement);
  dropTarget.value = `tab:${targetId}:${zone}`;
}

function onTabDrop(event: DragEvent, targetId: string) {
  event.preventDefault();
  event.stopPropagation();
  const current = dropTarget.value;
  const zone: DropZone = current.startsWith(`tab:${targetId}:`)
    ? (current.split(":")[2] as DropZone)
    : "after";
  const id = draggingId.value || event.dataTransfer?.getData("text/plain") || "";
  resetDrag();
  if (!id || id === targetId) return;

  // 拖到标签正中间：并入目标标签所在分组（目标没分组就现场建一个）。
  if (zone === "into") {
    ws.groupTabs(id, targetId);
    return;
  }

  const leafId = panes.regionOf(targetId);
  if (!leafId) return;
  const tabs = panes.tabsOf(leafId);
  const at = tabs.indexOf(targetId);
  const beforeId = zone === "before" ? targetId : (tabs[at + 1] ?? "");
  panes.moveTab(id, leafId, beforeId);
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

/** 拖到区域标签栏的空白处：把这个会话搬到那块区域（追加到末尾）。 */
function onRegionDragOver(event: DragEvent, leafId: string) {
  if (!draggingId.value) return;
  event.preventDefault();
  event.stopPropagation();
  if (event.dataTransfer) event.dataTransfer.dropEffect = "move";
  dropTarget.value = `region:${leafId}`;
}

function onRegionDrop(event: DragEvent, leafId: string) {
  event.preventDefault();
  event.stopPropagation();
  const id = draggingId.value || event.dataTransfer?.getData("text/plain") || "";
  resetDrag();
  if (!id) return;
  // 落在未分组尾巴上：顺手退出分组，符合"拖出去就是移出分组"的直觉。
  if (groupOf(id)) ws.moveSessionToGroup(id, "");
  else panes.moveTab(id, leafId, "");
}

/** 标签 tooltip：跳板会话补上链路，排查"为什么连不上"时能一眼看到路径。 */
function tabTitle(session: SessionInfo): string {
  const base = `${session.username}@${session.address}`;
  const via = session.jump_hosts?.length ? ` · 经 ${session.jump_hosts.join(" → ")}` : "";
  return base + via;
}

function tabClasses(session: SessionInfo): Record<string, boolean> {
  return {
    "tab--active": session.id === props.activeId,
    "tab--dragging": draggingId.value === session.id,
    "tab--before": dropTarget.value === `tab:${session.id}:before`,
    "tab--after": dropTarget.value === `tab:${session.id}:after`,
    "tab--into": dropTarget.value === `tab:${session.id}:into`,
  };
}

function dotClass(session: SessionInfo): Record<string, boolean> {
  return {
    "tab__dot--live": session.status === "active",
    "tab__dot--dead": session.status === "closed" || session.status === "error",
    "tab__dot--connecting": session.status === "connecting",
  };
}

/**
 * 点击菜单以外的任何位置都关掉它。
 * 用捕获阶段的 pointerdown：xterm 等元素会在冒泡阶段拦掉 click/mousedown，
 * 若只监听 window 的 click，点在终端上时菜单会关不掉；捕获阶段先于它们执行。
 * 菜单内部由 .ctxmenu 命中判断放行，不影响菜单项点击。
 */
function onGlobalPointerDown(event: PointerEvent) {
  if (!menu.value) return;
  const target = event.target as Element | null;
  if (target?.closest?.(".ctxmenu")) return;
  closeMenu();
}

onMounted(() => {
  window.addEventListener("pointerdown", onGlobalPointerDown, true);
  window.addEventListener("keydown", onMenuKeydown);
  window.addEventListener("blur", closeMenu);
  window.addEventListener("resize", closeMenu);
});

onBeforeUnmount(() => {
  clearHoverTimer();
  window.removeEventListener("pointerdown", onGlobalPointerDown, true);
  window.removeEventListener("keydown", onMenuKeydown);
  window.removeEventListener("blur", closeMenu);
  window.removeEventListener("resize", closeMenu);
  window.removeEventListener("pointermove", onDividerMove);
  window.removeEventListener("pointerup", onDividerUp);
  window.removeEventListener("pointercancel", onDividerUp);
  document.body.classList.remove("is-resizing-split-row", "is-resizing-split-col");
});

/** Esc 关闭右键菜单（与系统菜单一致）。 */
function onMenuKeydown(event: KeyboardEvent) {
  if (event.key === "Escape" && menu.value) {
    event.stopPropagation();
    menu.value = null;
  }
}
</script>

<template>
  <section class="term-area">
    <div ref="gridEl" class="term-area__body">
      <!-- 终端层：每会话一个绝对定位槽位。布局只改坐标，xterm 实例不重建。 -->
      <template v-for="session in props.sessions" :key="session.id">
        <div class="slot" :style="slotStyle(session.id)" @mousedown="onSlotMouseDown(session.id)">
          <!-- 连接中 / 连接失败：显示连接日志占位面板，成功后切换为终端。 -->
          <ConnectLogPane
            v-if="isConnecting(session.id) || isFailed(session.id)"
            :session="session"
            @retry="(sessionId) => emit('reconnect', sessionId)"
            @close="(id) => emit('close', id)"
          />
          <TerminalPane
            v-else
            :ref="(el) => setPane(session.id, el)"
            :session="session"
            :active="session.id === props.activeId"
            :preferences="props.preferences"
          />
        </div>
      </template>

      <!-- 区域外壳：标签栏 + 空态。整块 pointer-events:none，只有子元素可交互。 -->
      <div
        v-for="slot in view.leaves"
        :key="slot.leaf.id"
        class="region"
        :class="{ 'region--focused': panes.multi && panes.focusedLeafId === slot.leaf.id }"
        :style="regionStyle(slot.rect)"
      >
        <div
          class="region__tabs"
          :class="{ 'region__tabs--drop': dropTarget === `region:${slot.leaf.id}` }"
          @mousedown="focusRegion(slot.leaf.id)"
          @dragover="onRegionDragOver($event, slot.leaf.id)"
          @drop="onRegionDrop($event, slot.leaf.id)"
        >
          <div class="region__strip">
            <template v-for="group in regionGroups(slot.leaf.id)" :key="group.id">
              <div
                class="tgroup"
                :class="{
                  'tgroup--drop': dropTarget === 'group:' + group.id,
                  'tgroup--hidden': isHidden(group.id),
                }"
                :style="{
                  '--tgroup-color': group.color,
                  '--tgroup-ink': ink(group.color),
                  '--tgroup-soft': tint(group.color, 0.07),
                  '--tgroup-tint': tint(group.color, 0.13),
                  '--tgroup-strong': tint(group.color, 0.24),
                  '--tgroup-edge': tint(group.color, 0.42),
                }"
              >
                <div
                  class="tgroup__head"
                  :title="isHidden(group.id) ? `展开分组「${group.name}」` : `收起分组「${group.name}」`"
                  @click="onGroupHeadClick(group.id)"
                  @dblclick="startRenameGroup(group.id)"
                  @contextmenu="openMenu($event, 'group', group.id, slot.leaf.id)"
                  @dragenter="onGroupDragEnter($event, group.id)"
                  @dragover="onGroupDragOver($event, group.id)"
                  @dragleave="clearHoverTimer"
                  @drop="onGroupDrop($event, group.id)"
                >
                  <span class="tgroup__chevron" @click.stop="ws.toggleGroupHidden(group.id)">
                    <Icon :name="isHidden(group.id) ? 'chevron-right' : 'chevron-down'" :size="12" />
                  </span>
                  <span
                    class="tgroup__dot"
                    :style="{ background: group.color }"
                    @click.stop="ws.toggleGroupHidden(group.id)"
                  />
                  <input
                    v-if="editingGroupId === group.id"
                    :ref="setRenameInput"
                    v-model="editingName"
                    class="tgroup__input"
                    maxlength="24"
                    spellcheck="false"
                    @click.stop
                    @mousedown.stop
                    @dblclick.stop
                    @keydown.enter.prevent.stop="commitGroupName"
                    @keydown.esc.prevent.stop="cancelGroupName"
                    @blur="commitGroupName"
                  />
                  <span
                    v-else
                    class="tgroup__name truncate"
                    title="双击重命名分组"
                    @click.stop="onGroupHeadClick(group.id)"
                    >{{ group.name }}</span
                  >
                  <span
                    class="tgroup__count"
                    @click.stop="ws.toggleGroupHidden(group.id)"
                    >{{ sessionsInGroup(slot.leaf.id, group.id).length }}</span
                  >
                  <button
                    class="tgroup__more"
                    title="分组菜单"
                    @click.stop="openMenu($event, 'group', group.id, slot.leaf.id)"
                  >
                    ⋯
                  </button>
                </div>
                <template v-if="!isHidden(group.id)">
                  <button
                    v-for="session in sessionsInGroup(slot.leaf.id, group.id)"
                    :key="session.id"
                    class="tab"
                    :class="tabClasses(session)"
                    draggable="true"
                    :title="tabTitle(session)"
                    @click="emit('activate', session.id)"
                    @mousedown.middle.prevent="emit('close', session.id)"
                    @contextmenu="openMenu($event, 'tab', session.id)"
                    @dragstart="onTabDragStart($event, session.id)"
                    @dragend="resetDrag"
                    @dragover="onTabDragOver($event, session.id)"
                    @drop="onTabDrop($event, session.id)"
                  >
                    <span class="tab__dot" :class="dotClass(session)" />
                    <span class="tab__title truncate">{{ session.title }}</span>
                    <span class="tab__close" @click.stop="emit('close', session.id)">
                      <Icon name="x" :size="12" :stroke="2.2" />
                    </span>
                  </button>
                </template>
              </div>
            </template>

            <button
              v-for="session in regionUngrouped(slot.leaf.id)"
              :key="session.id"
              class="tab"
              :class="tabClasses(session)"
              draggable="true"
              :title="tabTitle(session)"
              @click="emit('activate', session.id)"
              @mousedown.middle.prevent="emit('close', session.id)"
              @contextmenu="openMenu($event, 'tab', session.id)"
              @dragstart="onTabDragStart($event, session.id)"
              @dragend="resetDrag"
              @dragover="onTabDragOver($event, session.id)"
              @drop="onTabDrop($event, session.id)"
            >
              <span class="tab__dot" :class="dotClass(session)" />
              <span class="tab__title truncate">{{ session.title }}</span>
              <span class="tab__close" @click.stop="emit('close', session.id)">
                <Icon name="x" :size="12" :stroke="2.2" />
              </span>
            </button>

            <button class="tab tab--add" title="打开新的会话连接（从连接列表选择）" @click.stop="pickIn(slot.leaf.id)">
              <Icon name="plus" :size="14" />
            </button>
          </div>

          <div class="region__actions">
            <span v-if="!panes.multi" class="region__meta mono truncate">{{ regionMeta(slot.leaf.id) }}</span>
            <button
              class="strip-btn strip-btn--split"
              title="向右分屏 (Alt+Shift+→)"
              @click.stop="splitRegion(slot.leaf.id, 'row')"
            >
              <Icon name="split-right" :size="13" />
            </button>
            <button
              class="strip-btn strip-btn--split"
              title="向下分屏 (Alt+Shift+↓)"
              @click.stop="splitRegion(slot.leaf.id, 'col')"
            >
              <Icon name="split-down" :size="13" />
            </button>
            <button
              v-if="panes.multi"
              class="strip-btn strip-btn--danger"
              title="关闭这块区域（标签并入相邻区域）"
              @click.stop="closeRegion(slot.leaf.id)"
            >
              <Icon name="x" :size="11" :stroke="2.2" />
            </button>
          </div>
        </div>

        <!-- 空区域：还没绑定会话时给一个入口，点开快速连接面板。 -->
        <div
          v-if="visibleSessions(slot.leaf.id).length === 0"
          class="region__empty"
          @mousedown="focusRegion(slot.leaf.id)"
        >
          <div class="empty-pane">
            <div class="empty-pane__icon">
              <Icon name="split-right" :size="18" :stroke="1.6" />
            </div>
            <p class="empty-pane__title">这块分屏还没有连接</p>
            <p class="empty-pane__sub">连接一台主机，或把别的标签拖到这条标签栏上</p>
            <button class="btn btn--primary btn--sm" @click="pickIn(slot.leaf.id)">选择连接</button>
          </div>
        </div>
      </div>

      <!-- 分隔条：拖拽调整比例，双击恢复 50%。 -->
      <div
        v-for="divider in view.dividers"
        :key="divider.id"
        class="divider"
        :class="`divider--${divider.dir}`"
        :style="dividerStyle(divider)"
        :title="divider.dir === 'row' ? '拖动调整左右宽度' : '拖动调整上下高度'"
        @pointerdown="onDividerDown($event, divider)"
        @dblclick="panes.setRatio(divider.id, 0.5)"
      >
        <span class="divider__line" />
      </div>

      <!-- 只有一个区域且没有会话时才铺这张"空桌面"：多区域时每块区域自己的空面板
           已经说明了情况，再盖一层会把下面几块区域的标签栏挡住。 -->
      <div v-if="props.sessions.length === 0 && !panes.multi" class="term-area__empty">
        <div class="term-area__empty-inner">
          <div class="term-area__logo">
            <Icon name="terminal" :size="30" :stroke="1.5" />
          </div>
          <h2>还没有打开的终端</h2>
          <p>从左侧双击主机开始连接，或用 <kbd>Ctrl</kbd> + <kbd>K</kbd> 快速搜索。</p>
        </div>
      </div>
    </div>

    <Teleport to="body">
      <div v-if="menu" ref="menuEl" class="ctxmenu" :style="menuStyle" @click.stop>
        <template v-if="menu.kind === 'tab'">
          <template v-if="canReconnect(menu.id)">
            <button class="ctxmenu__item" @click="reconnectTab(menu.id)">
              <Icon name="refresh" :size="13" />
              <span class="ctxmenu__text">重连</span>
            </button>
            <div class="ctxmenu__sep" />
          </template>
          <button class="ctxmenu__item" @click="closeTab(menu.id)">
            <Icon name="x" :size="13" />
            <span class="ctxmenu__text">关闭标签</span>
            <span class="ctxmenu__shortcut">Ctrl+W</span>
          </button>
          <div class="ctxmenu__sep" />
          <button class="ctxmenu__item" @click="splitTabIntoPane(menu.id, 'row')">
            <Icon name="split-right" :size="13" />
            <span class="ctxmenu__text">移到右侧新分屏</span>
            <span class="ctxmenu__shortcut">Alt+Shift+→</span>
          </button>
          <button class="ctxmenu__item" @click="splitTabIntoPane(menu.id, 'col')">
            <Icon name="split-down" :size="13" />
            <span class="ctxmenu__text">移到下方新分屏</span>
            <span class="ctxmenu__shortcut">Alt+Shift+↓</span>
          </button>
          <div class="ctxmenu__sep" />
          <div class="ctxmenu__label">移动到分组</div>
          <button
            v-for="group in ws.tabGroups"
            :key="group.id"
            class="ctxmenu__item"
            @click="moveTabTo(menu.id, group.id)"
          >
            <span class="ctxmenu__dot" :style="{ background: group.color }" />
            <span class="ctxmenu__text truncate">{{ group.name }}</span>
            <Icon
              v-if="groupOf(menu.id) === group.id"
              name="check"
              :size="12"
              :stroke="2.4"
              class="ctxmenu__check"
            />
          </button>
          <button class="ctxmenu__item" @click="moveTabTo(menu.id, '')">
            <span class="ctxmenu__dot ctxmenu__dot--none" />
            <span class="ctxmenu__text">未分组</span>
            <Icon
              v-if="!groupOf(menu.id)"
              name="check"
              :size="12"
              :stroke="2.4"
              class="ctxmenu__check"
            />
          </button>
          <p v-if="ws.tabGroups.length === 0" class="ctxmenu__hint">
            把标签拖到另一个标签正中间，即可自动成组
          </p>
          <div class="ctxmenu__sep" />
          <button class="ctxmenu__item" @click="startRenameGroup(groupOf(menu.id))">
            <Icon name="edit" :size="13" />
            <span class="ctxmenu__text">重命名所在分组</span>
          </button>
        </template>
        <template v-else>
          <div class="ctxmenu__label truncate">标签分组「{{ groupById(menu.id)?.name ?? "" }}」</div>
          <button class="ctxmenu__item" @click="startRenameGroup(menu.id)">
            <Icon name="edit" :size="13" />
            <span class="ctxmenu__text">重命名</span>
          </button>
          <button class="ctxmenu__item" @click="toggleHiddenFromMenu(menu.id)">
            <Icon :name="isHidden(menu.id) ? 'chevron-down' : 'chevron-right'" :size="13" />
            <span class="ctxmenu__text">{{ isHidden(menu.id) ? "展开该组" : "收起该组" }}</span>
          </button>
          <div class="ctxmenu__label">颜色</div>
          <div class="ctxmenu__swatches">
            <button
              v-for="color in TAB_GROUP_COLORS"
              :key="color"
              class="ctxmenu__swatch"
              :class="{ 'ctxmenu__swatch--active': groupById(menu.id)?.color === color }"
              :style="{ background: color }"
              :title="color"
              @click="setGroupColor(menu.id, color)"
            />
          </div>
          <div class="ctxmenu__sep" />
          <button class="ctxmenu__item ctxmenu__item--danger" @click="closeGroup(menu.leafId, menu.id)">
            <Icon name="x" :size="13" />
            <span class="ctxmenu__text">
              关闭组内 {{ sessionsInGroup(menu.leafId, menu.id).length }} 个标签
            </span>
          </button>
          <button class="ctxmenu__item" @click="deleteGroup(menu.id)">
            <Icon name="trash" :size="13" />
            <span class="ctxmenu__text">删除分组（标签保留）</span>
          </button>
        </template>
      </div>
    </Teleport>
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

.term-area__body {
  position: relative;
  flex: 1;
  min-height: 0;
}

/* ---------- 区域 ---------- */
/* 外壳只负责画标签栏与空态，本身不吃鼠标事件：终端在它下面那一层。 */
.region {
  position: absolute;
  z-index: 5;
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  pointer-events: none;
  /* 让标签栏按自身宽度做取舍：区域窄了就把分屏按钮收起来，把宽度留给标签。 */
  container-type: inline-size;
}

.region--focused::after {
  /* 终端会盖住 inset box-shadow，焦点框必须用伪元素画在内容之上。 */
  content: "";
  position: absolute;
  inset: 0;
  z-index: 3;
  pointer-events: none;
  box-shadow: inset 0 0 0 1px rgba(45, 212, 191, 0.5);
}

.region__tabs {
  display: flex;
  align-items: center;
  gap: 4px;
  height: 34px;
  padding: 0 4px 0 6px;
  flex-shrink: 0;
  pointer-events: auto;
  background: var(--bg-elevated);
  border-bottom: 1px solid var(--border);
  position: relative;
}

.region--focused .region__tabs {
  background: #1a2029;
  border-bottom-color: #2b3a4a;
}

.region__tabs--drop {
  background: var(--accent-soft);
}

.region__strip {
  display: flex;
  align-items: center;
  gap: 3px;
  overflow-x: auto;
  scrollbar-width: none;
  flex: 1;
  min-width: 0;
}

.region__strip::-webkit-scrollbar {
  display: none;
}

.region__actions {
  display: flex;
  align-items: center;
  gap: 1px;
  flex-shrink: 0;
}

.region__meta {
  max-width: 220px;
  padding-right: 6px;
  font-size: 11px;
  color: var(--text-faint);
}

.strip-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 21px;
  height: 22px;
  border-radius: 4px;
  color: var(--text-faint);
}

.strip-btn:hover {
  background: var(--panel-2);
  color: var(--text);
}

.strip-btn--danger:hover {
  background: var(--danger-soft);
  color: var(--danger);
}

/* 区域窄到放不下"标签 + 三个按钮"时，分屏按钮让位。
   状态栏按钮与 Alt+Shift+→/↓ 作用于焦点区域，功能不会丢。
   必须写在 .strip-btn 之后，否则同优先级的 display:inline-flex 会把它盖掉。 */
@container (max-width: 250px) {
  .strip-btn--split {
    display: none;
  }
}

.region__empty {
  position: absolute;
  left: 0;
  right: 0;
  top: 34px;
  bottom: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  pointer-events: auto;
  background: #0d1117;
}

.empty-pane {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 5px;
  padding: 20px;
  text-align: center;
  color: #6e7681;
}

.empty-pane__icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 40px;
  height: 40px;
  margin-bottom: 3px;
  border-radius: 10px;
  background: rgba(45, 212, 191, 0.1);
  color: #2dd4bf;
}

.empty-pane__title {
  margin: 0;
  font-size: 12.5px;
  font-weight: 600;
  color: #b1bac4;
}

.empty-pane__sub {
  margin: 0 0 6px;
  font-size: 11.5px;
}

/* 区域很窄时副标题会碎成三四行，只留标题和按钮。 */
@container (max-width: 220px) {
  .empty-pane__sub {
    display: none;
  }
}

/* ---------- 标签分组 ---------- */
/*
 * 分组是一块"有自己颜色的容器"：淡色底 + 同色描边 + 左侧 3px 色条，
 * 把组标题和它的所有标签圈在一起。未分组标签仍是中性色，两边一眼可分。
 */
.tgroup {
  /* 深色主题用原色、浅色主题用压暗版；只切这一个变量就够了。 */
  --tgroup-fg: var(--tgroup-ink);
  position: relative;
  display: inline-flex;
  align-items: center;
  gap: 2px;
  flex-shrink: 0;
  padding: 2px 4px 2px 7px;
  border-radius: 7px;
  border: 1px solid var(--tgroup-edge);
  background: var(--tgroup-soft);
}

/* 两层都写进 :global()，否则 scoped 编译器会丢掉后面的 .tgroup 选择器。 */
:global(html[data-theme="dark"] .tgroup) {
  --tgroup-fg: var(--tgroup-color);
}

/* 左侧色条是"这一串标签属于同组"最强的视觉线索。 */
.tgroup::before {
  content: "";
  position: absolute;
  left: 1px;
  top: 5px;
  bottom: 5px;
  width: 3px;
  border-radius: 3px;
  background: var(--tgroup-color);
}

.tgroup--hidden {
  background: transparent;
  border-color: var(--tgroup-edge);
}

.tgroup--hidden::before {
  opacity: 0.55;
}

/* 拖标签进组时整块容器点亮，命中范围比只亮标题大得多。 */
.tgroup--drop {
  background: var(--tgroup-tint);
  border-color: var(--tgroup-color);
  box-shadow: 0 0 0 1px var(--tgroup-color);
}

.tgroup__head {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  height: 23px;
  padding: 0 5px;
  border-radius: 5px;
  background: var(--tgroup-tint);
  color: var(--tgroup-fg);
  font-size: 11.5px;
  font-weight: 600;
  cursor: pointer;
  user-select: none;
}

.tgroup__head:hover {
  background: var(--tgroup-strong);
}

.tgroup--drop .tgroup__head {
  background: var(--tgroup-strong);
}

.tgroup__chevron {
  display: inline-flex;
  align-items: center;
  flex-shrink: 0;
}

.tgroup__dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--tgroup-color);
  box-shadow: 0 0 0 2px var(--tgroup-soft);
  flex-shrink: 0;
}

/* 组名双击就地改名：光标给文本形状，单击仍然是收起/展开（带一点延迟）。 */
.tgroup__name {
  max-width: 92px;
  white-space: nowrap;
  cursor: text;
}

.tgroup__input {
  width: 92px;
  height: 19px;
  padding: 0 4px;
  font-size: 11.5px;
  border-radius: 3px;
  background: var(--panel);
  border: 1px solid var(--tgroup-fg);
  color: var(--text);
  outline: none;
}

/* 圆形计数徽标，比原来灰扑扑的一个数字更像"这一组有几张标签"。 */
.tgroup__count {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 16px;
  height: 16px;
  padding: 0 4px;
  border-radius: 8px;
  background: var(--tgroup-strong);
  color: var(--tgroup-fg);
  font-size: 10px;
  font-weight: 700;
  line-height: 1;
}

.tgroup__more {
  padding: 0 1px;
  color: var(--tgroup-fg);
  opacity: 0.65;
  font-size: 14px;
  line-height: 1;
}

.tgroup__more:hover {
  opacity: 1;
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

/* 组内成员：左缘一条组色细线，活动项再补一条组色下划线。
   与未分组的中性标签拉开层次，但又不会像换背景那样盖掉连接状态点。 */
.tgroup .tab {
  box-shadow: inset 2px 0 0 var(--tgroup-edge);
}

.tgroup .tab--active {
  box-shadow: inset 2px 0 0 var(--tgroup-color), inset 0 -2px 0 var(--tgroup-color);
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

/* 拖到标签正中间 = 并进同一个分组，用整圈描边和"插入线"区分开。
   组内版本写在 .tgroup .tab--active 之后，保证拖放反馈不会被组色下划线盖掉。 */
.tab--into,
.tgroup .tab--into {
  background: var(--accent-soft);
  color: var(--accent);
  box-shadow: inset 0 0 0 1px var(--accent);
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

/* ---------- 右键菜单 ---------- */
.ctxmenu {
  position: fixed;
  z-index: 900;
  min-width: 214px;
  max-width: 300px;
  max-height: calc(100vh - 20px);
  overflow-y: auto;
  padding: 5px;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  background: var(--panel);
  box-shadow: var(--shadow-lg);
}

.ctxmenu__item {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
  min-height: 28px;
  padding: 5px 8px;
  border-radius: 5px;
  color: var(--text);
  font-size: 12px;
  text-align: left;
  white-space: nowrap;
}

.ctxmenu__item > svg {
  flex-shrink: 0;
  color: var(--text-faint);
}

.ctxmenu__item:hover {
  background: var(--panel-2);
}

.ctxmenu__item:hover > svg {
  color: var(--text-dim);
}

/* 文本列独占剩余宽度，长分组名省略而不是把菜单撑开。 */
.ctxmenu__text {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
}

.ctxmenu__item--danger {
  color: var(--danger);
}

.ctxmenu__item--danger > svg {
  color: var(--danger);
}

.ctxmenu__item--danger:hover {
  background: var(--danger-soft);
}

.ctxmenu__shortcut {
  flex-shrink: 0;
  font-size: 10px;
  letter-spacing: 0.02em;
  color: var(--text-faint);
}

.ctxmenu__label {
  padding: 6px 8px 3px;
  font-size: 10.5px;
  letter-spacing: 0.05em;
  color: var(--text-faint);
}

.ctxmenu__hint {
  margin: 2px 8px 4px 26px;
  font-size: 11px;
  line-height: 1.4;
  color: var(--text-faint);
  white-space: normal;
}

.ctxmenu__sep {
  height: 1px;
  margin: 5px 4px;
  background: var(--border);
}

.ctxmenu__dot {
  width: 7px;
  height: 7px;
  margin: 0 3px;
  border-radius: 50%;
  flex-shrink: 0;
}

.ctxmenu__dot--none {
  background: transparent;
  border: 1px solid var(--border-strong);
}

.ctxmenu__check {
  flex-shrink: 0;
  color: var(--accent);
}

.ctxmenu__item:hover .ctxmenu__check {
  color: var(--accent);
}

.ctxmenu__swatches {
  display: flex;
  flex-wrap: wrap;
  gap: 7px;
  padding: 2px 8px 6px;
}

.ctxmenu__swatch {
  width: 17px;
  height: 17px;
  border-radius: 50%;
}

.ctxmenu__swatch--active {
  outline: 2px solid var(--text);
  outline-offset: 2px;
}

/* ---------- 终端槽位 ---------- */
.slot {
  position: absolute;
  z-index: 1;
  overflow: hidden;
  background: #0d1117;
}

/* ---------- 分隔条 ---------- */
/* 分隔条压在分屏边界上，7px 命中区、1px 视觉线。 */
.divider {
  position: absolute;
  z-index: 8;
  display: flex;
  align-items: center;
  justify-content: center;
  touch-action: none;
}

.divider--row {
  width: 7px;
  transform: translateX(-50%);
  cursor: col-resize;
}

.divider--col {
  height: 7px;
  transform: translateY(-50%);
  cursor: row-resize;
}

.divider__line {
  background: #21262d;
  transition: background 0.12s ease;
}

.divider--row .divider__line {
  width: 1px;
  height: 100%;
}

.divider--col .divider__line {
  width: 100%;
  height: 1px;
}

.divider:hover .divider__line {
  background: var(--accent);
}

.divider--row:hover .divider__line {
  width: 2px;
}

.divider--col:hover .divider__line {
  height: 2px;
}

:global(body.is-resizing-split-row) {
  cursor: col-resize;
  user-select: none;
}

:global(body.is-resizing-split-row) * {
  cursor: col-resize !important;
}

:global(body.is-resizing-split-col) {
  cursor: row-resize;
  user-select: none;
}

:global(body.is-resizing-split-col) * {
  cursor: row-resize !important;
}

.term-area__empty {
  position: absolute;
  /* 让出区域标签栏，空态出现时 "+" 仍然可点。 */
  top: 34px;
  left: 0;
  right: 0;
  bottom: 0;
  z-index: 9;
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
