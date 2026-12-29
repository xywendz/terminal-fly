<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";

import { api, EVENTS, onEvent, toAppError } from "./api/client";
import type {
  Host,
  HostKeyEvent,
  NotifyEvent,
  Preferences,
  SessionInfo,
  SessionLogEvent,
  SyncAppliedEvent,
  SyncEvent,
  SyncStatus,
  TerminalDataEvent,
} from "./api/types";
import BatchPanel from "./components/BatchPanel.vue";
import FavoritesPanel from "./components/FavoritesPanel.vue";
import HistoryPanel from "./components/HistoryPanel.vue";
import HostDialog from "./components/HostDialog.vue";
import KeyDialog from "./components/KeyDialog.vue";
import SettingsDialog from "./components/SettingsDialog.vue";
import Sidebar from "./components/Sidebar.vue";
import TerminalTabs from "./components/TerminalTabs.vue";
import TransferPanel from "./components/TransferPanel.vue";
import ConfirmDialog from "./components/ui/ConfirmDialog.vue";
import Icon from "./components/ui/Icon.vue";
import Modal from "./components/ui/Modal.vue";
import ToastHost from "./components/ui/ToastHost.vue";
import { appendConnectLog, clearConnectLog } from "./runtime/connectLog";
import { clearSessionCwd } from "./runtime/sessionCwd";
import { clearTerminalHandlers, dispatchTerminalData } from "./runtime/terminalBus";
import { confirmAction } from "./stores/confirm";
import { usePanesStore } from "./stores/panes";
import { useToastStore } from "./stores/toast";
import { useUpdateStore } from "./stores/update";
import { useWorkspaceStore } from "./stores/workspace";
import { formatRelative } from "./utils/format";
import {
  SIDEBAR_DEFAULT_WIDTH,
  SIDEBAR_RAIL_WIDTH,
  clampSidebarWidth,
  readStoredCollapsed,
  readStoredWidth,
  storeCollapsed,
  storeWidth,
} from "./utils/sidebarLayout";
import {
  TRANSFER_PANEL_DEFAULT_HEIGHT,
  clampTransferHeight,
  readStoredTransferHeight,
  storeTransferHeight,
} from "./utils/transferPanelLayout";

const ws = useWorkspaceStore();
const toast = useToastStore();
const panes = usePanesStore();
const update = useUpdateStore();

const tabs = ref<InstanceType<typeof TerminalTabs> | null>(null);
/** 空分屏等待绑定的叶子；连接成功后会话会落进这个分屏。 */
const pendingLeaf = ref("");

// ---------- 侧边栏布局（折叠 + 调宽） ----------
const sidebarCollapsed = ref(readStoredCollapsed());
const sidebarWidth = ref(readStoredWidth());
const sidebarResizing = ref(false);
/**
 * 拖拽期间的临时宽度。只影响样式，不写回 sidebarWidth，
 * 这样 xterm 不会在每一帧都重新 fit——否则拖动会明显卡顿。
 */
const dragWidth = ref(sidebarWidth.value);

const sidebarStyle = computed(() => ({
  width: `${sidebarCollapsed.value ? SIDEBAR_RAIL_WIDTH : dragWidth.value}px`,
}));

// ---------- 右侧面板（收藏 / 历史 / 批量执行） ----------
// 参考 db-fly：工具栏右侧按钮切换一个与主工作区并排的侧栏，
// 这些面板不再占据整个主区域，终端或传输始终留在左侧。
type RightPanel = "none" | "favorites" | "history" | "batch";
const rightPanel = ref<RightPanel>("none");
const rightWidth = ref(400);
const rightDragWidth = ref(rightWidth.value);
const rightResizing = ref(false);

const rightPanelStyle = computed(() => ({ width: `${rightDragWidth.value}px` }));

function clampRightWidth(width: number): number {
  const max = Math.max(320, window.innerWidth - 360);
  return Math.max(320, Math.min(560, width, max));
}

function toggleRightPanel(which: Exclude<RightPanel, "none">) {
  rightPanel.value = rightPanel.value === which ? "none" : which;
  rightDragWidth.value = rightWidth.value;
  nextTick(() => tabs.value?.fitAll());
}

/** 批量执行开始时切回终端，方便查看各连接的命令输出。 */
function onBatchExecute() {
  ws.view = "terminal";
}

function toggleSidebar() {
  sidebarCollapsed.value = !sidebarCollapsed.value;
  storeCollapsed(sidebarCollapsed.value);
  // 折叠/展开会改变终端可用宽度，等布局落地后再 fit。
  nextTick(() => tabs.value?.fitAll());
}

/** 双击拖柄恢复默认宽度。 */
function resetSidebarWidth() {
  dragWidth.value = clampSidebarWidth(SIDEBAR_DEFAULT_WIDTH, window.innerWidth);
  sidebarWidth.value = dragWidth.value;
  storeWidth(sidebarWidth.value);
  nextTick(() => tabs.value?.fitAll());
}

let dragStartX = 0;
let dragStartWidth = 0;

function onResizeStart(event: PointerEvent) {
  if (sidebarCollapsed.value) return;
  if (event.button !== 0) return;
  event.preventDefault();
  dragStartX = event.clientX;
  dragStartWidth = sidebarWidth.value;
  sidebarResizing.value = true;
  dragWidth.value = dragStartWidth;
  document.body.classList.add("is-resizing-sidebar");
  (event.currentTarget as HTMLElement).setPointerCapture?.(event.pointerId);
  window.addEventListener("pointermove", onResizeMove);
  window.addEventListener("pointerup", onResizeEnd);
  window.addEventListener("pointercancel", onResizeEnd);
}

function onResizeMove(event: PointerEvent) {
  if (!sidebarResizing.value) return;
  const next = dragStartWidth + (event.clientX - dragStartX);
  dragWidth.value = clampSidebarWidth(next, window.innerWidth);
}

function onResizeEnd() {
  window.removeEventListener("pointermove", onResizeMove);
  window.removeEventListener("pointerup", onResizeEnd);
  window.removeEventListener("pointercancel", onResizeEnd);
  if (!sidebarResizing.value) return;
  sidebarResizing.value = false;
  document.body.classList.remove("is-resizing-sidebar");
  // 松手才正式提交宽度并让终端重新计算列数。
  sidebarWidth.value = dragWidth.value;
  storeWidth(sidebarWidth.value);
  nextTick(() => tabs.value?.fitAll());
}

// 右侧面板拖柄：面板在右边，向左拖动才变宽。
let rightDragStartX = 0;
let rightDragStartWidth = 0;

function onRightResizeStart(event: PointerEvent) {
  if (event.button !== 0) return;
  event.preventDefault();
  rightDragStartX = event.clientX;
  rightDragStartWidth = rightWidth.value;
  rightResizing.value = true;
  rightDragWidth.value = rightDragStartWidth;
  document.body.classList.add("is-resizing-right");
  (event.currentTarget as HTMLElement).setPointerCapture?.(event.pointerId);
  window.addEventListener("pointermove", onRightResizeMove);
  window.addEventListener("pointerup", onRightResizeEnd);
  window.addEventListener("pointercancel", onRightResizeEnd);
}

function onRightResizeMove(event: PointerEvent) {
  if (!rightResizing.value) return;
  rightDragWidth.value = clampRightWidth(
    rightDragStartWidth - (event.clientX - rightDragStartX),
  );
}

function onRightResizeEnd() {
  window.removeEventListener("pointermove", onRightResizeMove);
  window.removeEventListener("pointerup", onRightResizeEnd);
  window.removeEventListener("pointercancel", onRightResizeEnd);
  if (!rightResizing.value) return;
  rightResizing.value = false;
  document.body.classList.remove("is-resizing-right");
  rightWidth.value = rightDragWidth.value;
  nextTick(() => tabs.value?.fitAll());
}

/** 双击拖柄恢复默认宽度。 */
function resetRightWidth() {
  rightDragWidth.value = clampRightWidth(400);
  rightWidth.value = rightDragWidth.value;
  nextTick(() => tabs.value?.fitAll());
}

// ---------- 终端下方传输分栏 ----------
/**
 * 状态栏「传输」按钮把文件传输作为下半框打开，终端留在上半框，
 * 这样传文件时还能看远端命令输出。整页传输视图与下方分栏互斥。
 */
/**
 * 传输分栏按会话归属：每个会话各自记着是否打开，
 * 切到别的会话就隐藏，切回来才恢复。还没有会话时用空串临时占位。
 */
const transferOpenSessionIds = ref<Set<string>>(new Set());
const bottomTransferOpen = computed(() =>
  transferOpenSessionIds.value.has(ws.activeSessionId),
);
const bottomTransferHeight = ref(readStoredTransferHeight());
/** 拖拽期间的临时高度，松手才写回；避免 xterm 每一帧都重新 fit。 */
const dragHeight = ref(bottomTransferHeight.value);
const bottomResizing = ref(false);
const bottomTransferStyle = computed(() => ({ height: `${dragHeight.value}px` }));

/** 打开状态记在当前会话名下，而不是一个全局布尔值。 */
function setBottomTransfer(open: boolean, sessionId = ws.activeSessionId) {
  const next = new Set(transferOpenSessionIds.value);
  if (open) next.add(sessionId);
  else next.delete(sessionId);
  transferOpenSessionIds.value = next;
}

function closeBottomTransfer() {
  setBottomTransfer(false);
  nextTick(() => tabs.value?.fitAll());
}

function toggleBottomTransfer() {
  if (ws.view === "transfer") {
    // 从整页传输一键回到"终端 + 下半框传输"，归当前会话所有。
    ws.view = "terminal";
    setBottomTransfer(true);
  } else {
    setBottomTransfer(!bottomTransferOpen.value);
  }
  nextTick(() => tabs.value?.fitAll());
}

let bottomDragStartY = 0;
let bottomDragStartHeight = 0;

function onBottomResizeStart(event: PointerEvent) {
  if (event.button !== 0) return;
  event.preventDefault();
  bottomDragStartY = event.clientY;
  bottomDragStartHeight = bottomTransferHeight.value;
  bottomResizing.value = true;
  dragHeight.value = bottomDragStartHeight;
  document.body.classList.add("is-resizing-bottom");
  (event.currentTarget as HTMLElement).setPointerCapture?.(event.pointerId);
  window.addEventListener("pointermove", onBottomResizeMove);
  window.addEventListener("pointerup", onBottomResizeEnd);
  window.addEventListener("pointercancel", onBottomResizeEnd);
}

function onBottomResizeMove(event: PointerEvent) {
  if (!bottomResizing.value) return;
  // 向上拖动增大下方分栏高度。
  dragHeight.value = clampTransferHeight(
    bottomDragStartHeight + (bottomDragStartY - event.clientY),
    window.innerHeight,
  );
}

function onBottomResizeEnd() {
  window.removeEventListener("pointermove", onBottomResizeMove);
  window.removeEventListener("pointerup", onBottomResizeEnd);
  window.removeEventListener("pointercancel", onBottomResizeEnd);
  if (!bottomResizing.value) return;
  bottomResizing.value = false;
  document.body.classList.remove("is-resizing-bottom");
  bottomTransferHeight.value = dragHeight.value;
  storeTransferHeight(bottomTransferHeight.value);
  nextTick(() => tabs.value?.fitAll());
}

/** 双击拖柄恢复默认高度。 */
function resetBottomHeight() {
  dragHeight.value = clampTransferHeight(TRANSFER_PANEL_DEFAULT_HEIGHT, window.innerHeight);
  bottomTransferHeight.value = dragHeight.value;
  storeTransferHeight(bottomTransferHeight.value);
  nextTick(() => tabs.value?.fitAll());
}

/**
 * 窗口变窄时把超限的宽度收回来，避免侧边栏挤压主区域。
 * 拖拽期间不干预，否则会和 onResizeMove 抢着改宽度。
 */
function onWindowResize() {
  let changed = false;
  const clamped = clampSidebarWidth(sidebarWidth.value, window.innerWidth);
  if (clamped !== sidebarWidth.value) {
    sidebarWidth.value = clamped;
    dragWidth.value = clamped;
    storeWidth(clamped);
    changed = true;
  }
  const clampedRight = clampRightWidth(rightWidth.value);
  if (clampedRight !== rightWidth.value) {
    rightWidth.value = clampedRight;
    rightDragWidth.value = clampedRight;
    changed = true;
  }
  if (!bottomResizing.value) {
    const clampedBottom = clampTransferHeight(bottomTransferHeight.value, window.innerHeight);
    if (clampedBottom !== bottomTransferHeight.value) {
      bottomTransferHeight.value = clampedBottom;
      dragHeight.value = clampedBottom;
      storeTransferHeight(clampedBottom);
      changed = true;
    }
  }
  if (changed) nextTick(() => tabs.value?.fitAll());
}

// ---------- 对话框状态 ----------
const hostDialogOpen = ref(false);
const editingHost = ref<Host | null>(null);
const newHostGroup = ref("");
const keyDialogOpen = ref(false);
const settingsOpen = ref(false);
/** 从状态栏「更新」或托盘进来时直接打开设置页的「关于」。 */
const settingsTab = ref("appearance");

function openSettings(tab = "appearance") {
  settingsTab.value = tab;
  settingsOpen.value = true;
}

/** 状态栏「更新」：把设置页切到关于页并直接开始检查，进度只在设置页里看。 */
function openUpdateSettings() {
  openSettings("about");
  update.start();
}
const paletteOpen = ref(false);
const paletteQuery = ref("");
const paletteIndex = ref(0);

const keys = ref<Awaited<ReturnType<typeof api.listKeys>>>([]);
const syncStatus = ref<SyncStatus | null>(null);
/** 远端数据落地后递增，让收藏面板等重新读取。 */
const dataRefreshKey = ref(0);

const preferences = computed<Preferences | null>(() => ws.preferences);
const hasSession = computed(() => ws.sessions.length > 0);

const paletteResults = computed(() => {
  const kw = paletteQuery.value.trim().toLowerCase();
  const list = kw
    ? ws.hosts.filter((h) =>
        `${h.name} ${h.address} ${h.username} ${h.group} ${h.wsl_distro ?? ""} ${
          h.wsl_user ?? ""
        } ${h.kind === "wsl" ? "wsl" : ""}`
          .toLowerCase()
          .includes(kw),
      )
    : [...ws.hosts];
  // 按分组排序（组内保持原顺序），让列表显示顺序与键盘上下选择的顺序一致。
  // 未分组的连接排在最后。
  return list.sort((a, b) => {
    const ga = a.group?.trim() ?? "";
    const gb = b.group?.trim() ?? "";
    if (!ga || !gb) return Number(!ga) - Number(!gb);
    return ga.localeCompare(gb, "zh-CN");
  });
});

/** 连接列表按分组分段；index 保留主机在扁平列表中的位置，供键盘导航复用。 */
const paletteSections = computed(() => {
  const map = new Map<string, { host: Host; index: number }[]>();
  paletteResults.value.forEach((host, index) => {
    const key = host.group?.trim() ?? "";
    const list = map.get(key) ?? [];
    list.push({ host, index });
    map.set(key, list);
  });
  return Array.from(map, ([key, items]) => ({ key, label: key || "未分组", items }));
});

// ---------- 事件订阅 ----------
let offs: (() => void)[] = [];

onMounted(async () => {
  await ws.bootstrap();
  await refreshKeys();

  offs = [
    onEvent<TerminalDataEvent>(EVENTS.terminalData, (payload) => {
      if (!payload?.session_id) return;
      dispatchTerminalData(payload.session_id, base64ToBytes(payload.data));
    }),
    onEvent<SessionLogEvent>(EVENTS.sessionLog, (event) => {
      if (!event?.message) return;
      // 占位标签页在前端创建时就知道 log_id；会话建立后事件里的
      // session_id 也会被 workspace 换绑，这里只管按 log_id 追加。
      appendConnectLog(event.log_id || event.session_id, {
        time: event.time,
        level: event.level,
        message: event.message,
      });
    }),
    onEvent<SessionInfo>(EVENTS.terminalState, (info) => {
      if (!info?.id) return;
      ws.updateSession(info);
      if (info.status === "closed") {
        // 会话已结束，释放该会话可能残留的待回放缓冲。
        clearTerminalHandlers(info.id);
        if (info.exit_reason) {
          toast.info(`${info.title} 已断开：${info.exit_reason}`);
        }
      }
    }),
    onEvent<HostKeyEvent>(EVENTS.hostKey, (event) => {
      if (!event) return;
      if (event.changed) {
        toast.error(`主机 ${event.address} 指纹变化，连接已被拒绝`);
      } else if (event.first_seen) {
        toast.info(`已信任新主机 ${event.address}（${event.fingerprint.slice(0, 26)}…）`);
      }
    }),
    onEvent<NotifyEvent>(EVENTS.notify, (event) => {
      if (!event?.message) return;
      const level = event.level === "success" ? "success" : event.level === "error" ? "error" : event.level === "warning" ? "warning" : "info";
      toast.push(level, event.message);
    }),
    onEvent<SyncEvent>(EVENTS.syncState, (event) => {
      if (!event) return;
      const wasLoggedIn = syncStatus.value?.logged_in === true;
      syncStatus.value = event;
      // 授权完成后立即拉取本机数据，不等下一次 sync:applied（远端可能没有变化）。
      if (!wasLoggedIn && event.logged_in) {
        void ws.refreshHosts();
        void refreshKeys();
      }
    }),
    onEvent<SyncAppliedEvent>(EVENTS.syncApplied, (event) => {
      // 同步本身保持静默；只在远端数据真的落地时刷新界面。
      void ws.refreshHosts();
      void refreshKeys();
      dataRefreshKey.value += 1;
      if (event?.missing_private_keys) {
        toast.warning(`有 ${event.missing_private_keys} 个密钥缺少私钥，请在本机重新导入后再连接`);
      }
    }),
    onEvent<string | null>(EVENTS.openSettings, (tab) => {
      openSettings(tab ?? "appearance");
    }),
  ];

  // 更新进度是应用级的：订阅一次即可，设置页开关不影响它。
  update.init();

  window.addEventListener("keydown", onGlobalKeydown);
  window.addEventListener("resize", onWindowResize);
  try {
    syncStatus.value = await api.syncStatus();
  } catch {
    syncStatus.value = null;
  }
});

onBeforeUnmount(() => {
  offs.forEach((off) => off());
  window.removeEventListener("keydown", onGlobalKeydown);
  window.removeEventListener("resize", onWindowResize);
  window.removeEventListener("pointermove", onResizeMove);
  window.removeEventListener("pointerup", onResizeEnd);
  window.removeEventListener("pointercancel", onResizeEnd);
  window.removeEventListener("pointermove", onRightResizeMove);
  window.removeEventListener("pointerup", onRightResizeEnd);
  window.removeEventListener("pointercancel", onRightResizeEnd);
  window.removeEventListener("pointermove", onBottomResizeMove);
  window.removeEventListener("pointerup", onBottomResizeEnd);
  window.removeEventListener("pointercancel", onBottomResizeEnd);
  document.body.classList.remove("is-resizing-sidebar");
  document.body.classList.remove("is-resizing-right");
  document.body.classList.remove("is-resizing-bottom");
});

function base64ToBytes(b64: string): Uint8Array {
  const bin = atob(b64);
  const out = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i += 1) out[i] = bin.charCodeAt(i);
  return out;
}

async function refreshKeys() {
  try {
    keys.value = await api.listKeys();
  } catch {
    keys.value = [];
  }
}

// ---------- 主机操作 ----------
function openNewHost() {
  openNewHostInGroup("");
}

/** 从分组右键菜单进入：新建主机时预填该分组。 */
function openNewHostInGroup(group: string) {
  editingHost.value = null;
  newHostGroup.value = group;
  hostDialogOpen.value = true;
}

function openEditHost(host: Host) {
  editingHost.value = host;
  hostDialogOpen.value = true;
}

async function connect(host: Host) {
  // 空分屏点了"选择连接"：先把焦点挪过去，连接完成后由"跟随焦点"逻辑自动绑定。
  const leaf = pendingLeaf.value;
  pendingLeaf.value = "";
  if (leaf) panes.focus(leaf);
  await ws.openSession(host);
}

/** 分屏里的空面板请求连接：复用快速连接面板，选中的主机落进该分屏。 */
function pickConnectionForPane(leafId: string) {
  panes.focus(leafId);
  pendingLeaf.value = leafId;
  paletteQuery.value = "";
  paletteIndex.value = 0;
  paletteOpen.value = true;
}

function closePalette() {
  paletteOpen.value = false;
  pendingLeaf.value = "";
}

function pickPaletteHost(host: Host) {
  paletteOpen.value = false;
  void connect(host);
}

async function removeHost(host: Host) {
  // 被用作跳板机时，删除会让依赖它的主机退回直连，必须提前说清楚。
  const dependents = ws.hosts.filter((h) => h.jump_host_id === host.id);
  const jumpNote =
    dependents.length > 0
      ? `该主机正被 ${dependents.length} 台主机用作跳板（${dependents
          .map((h) => h.name)
          .join("、")}），删除后它们将改为直连。`
      : "";
  const ok = await confirmAction({
    title: "删除主机",
    message: `确定删除「${host.name}」吗？`,
    detail: `${jumpNote}该主机保存的密码与 passphrase 也会一并清除。`,
    danger: true,
    confirmText: "删除",
  });
  if (!ok) return;
  try {
    await api.deleteHost(host.id);
    await ws.refreshHosts();
    toast.success("主机已删除");
  } catch (err) {
    toast.error(toAppError(err).message);
  }
}

async function onHostSaved() {
  await ws.refreshHosts();
  toast.success("主机已保存");
}

/** 设置保存后同步到全局状态，并立刻应用主题。 */
function onSettingsSaved(prefs: Preferences) {
  if (ws.settings) ws.settings.preferences = prefs;
  ws.applyTheme(prefs.theme);
}

async function onHostDeleted(host: Host) {
  hostDialogOpen.value = false;
  await removeHost(host);
}

// ---------- 终端操作 ----------
async function closeSession(id: string) {
  const session = ws.sessions.find((s) => s.id === id);
  if (!session) return;
  if (preferences.value?.confirm_close) {
    const ok = await confirmAction({
      title: "断开连接",
      message: `确定关闭「${session.title}」吗？`,
      detail: "远程会话中正在运行的任务会被终止。",
      danger: true,
      confirmText: "断开",
    });
    if (!ok) return;
  }
  await ws.closeSession(id);
  clearSessionCwd(id);
  clearConnectLog(id);
}

/** 分组“全部关闭”：无条件二次确认，逐个断开会话，分组本身保留。 */
async function closeMany(ids: string[]) {
  if (ids.length === 0) return;
  const ok = await confirmAction({
    title: "关闭分组",
    message: `确定关闭该组中的 ${ids.length} 个连接吗？`,
    detail: "远程会话中正在运行的任务会被终止。分组会保留，但标签栏中暂不显示，直到再次移入标签。",
    danger: true,
    confirmText: "关闭全部",
  });
  if (!ok) return;
  for (const id of ids) {
    await ws.closeSession(id);
    clearSessionCwd(id);
    clearConnectLog(id);
  }
}

/** 断开/失败标签的重连：清理旧会话运行时数据，在原标签位置重新建链。 */
async function reconnectSession(id: string) {
  const session = ws.sessions.find((s) => s.id === id);
  if (!session) return;
  const host = ws.hosts.find((h) => h.id === session.host_id);
  if (!host) {
    toast.error("找不到原主机配置，请从主机列表重新连接");
    return;
  }
  clearTerminalHandlers(id);
  clearSessionCwd(id);
  clearConnectLog(id);
  await ws.openSession(host, session.cols || 120, session.rows || 32, id);
}

function sendToTerminal(command: string, execute: boolean) {
  if (!ws.activeSessionId) {
    toast.warning("请先打开一个终端会话");
    return;
  }
  ws.view = "terminal";
  requestAnimationFrame(() => {
    tabs.value?.sendCommand(command, execute);
  });
}

// ---------- 快捷键与命令面板 ----------
function onGlobalKeydown(event: KeyboardEvent) {
  // 分屏：Alt+Shift+→/↓ 切分当前分屏，Alt+Shift+W 关掉当前分屏（会话保留）。
  if (event.altKey && event.shiftKey && !event.ctrlKey && !event.metaKey) {
    if (event.key === "ArrowRight") {
      event.preventDefault();
      tabs.value?.splitRight();
      return;
    }
    if (event.key === "ArrowDown") {
      event.preventDefault();
      tabs.value?.splitDown();
      return;
    }
    if (event.key.toLowerCase() === "w") {
      event.preventDefault();
      tabs.value?.closeActivePane();
      return;
    }
  }

  // Alt+F / Alt+H 与 db-fly 一致：切换右侧收藏 / 历史面板；Alt+M 打开批量执行。
  if (event.altKey && !event.ctrlKey && !event.metaKey && !event.shiftKey) {
    const key = event.key.toLowerCase();
    if (key === "f") {
      event.preventDefault();
      toggleRightPanel("favorites");
      return;
    }
    if (key === "h") {
      event.preventDefault();
      toggleRightPanel("history");
      return;
    }
    if (key === "m") {
      event.preventDefault();
      toggleRightPanel("batch");
      return;
    }
  }

  const mod = event.ctrlKey || event.metaKey;
  if (!mod) return;

  if (event.key.toLowerCase() === "k") {
    event.preventDefault();
    paletteOpen.value = true;
    paletteQuery.value = "";
    paletteIndex.value = 0;
    return;
  }
  if (event.key === ",") {
    event.preventDefault();
    openSettings();
    return;
  }
  if (event.key.toLowerCase() === "w" && ws.view === "terminal" && ws.activeSessionId) {
    event.preventDefault();
    void closeSession(ws.activeSessionId);
    return;
  }
  if (event.key.toLowerCase() === "t") {
    event.preventDefault();
    openNewHost();
    return;
  }
  // Ctrl+B 切换侧边栏，和主流编辑器一致。
  if (event.key.toLowerCase() === "b") {
    event.preventDefault();
    toggleSidebar();
  }
}

function onPaletteKey(event: KeyboardEvent) {
  if (event.key === "ArrowDown") {
    event.preventDefault();
    paletteIndex.value = Math.min(paletteIndex.value + 1, paletteResults.value.length - 1);
  } else if (event.key === "ArrowUp") {
    event.preventDefault();
    paletteIndex.value = Math.max(paletteIndex.value - 1, 0);
  } else if (event.key === "Enter") {
    event.preventDefault();
    const host = paletteResults.value[paletteIndex.value];
    if (host) {
      paletteOpen.value = false;
      void connect(host);
    }
  }
}

watch(paletteResults, () => {
  paletteIndex.value = 0;
});

watch(
  () => ws.view,
  (view) => {
    // 侧边栏切到整页传输时收起下方分栏，避免同时出现两个传输面板。
    if (view === "transfer") transferOpenSessionIds.value = new Set();
    if (view === "terminal") {
      requestAnimationFrame(() => tabs.value?.fitActive());
    }
  },
);

/** 面板因切换会话而隐藏时，终端重新占满高度，xterm 要跟着重算列行。 */
watch(bottomTransferOpen, (open) => {
  if (!open) nextTick(() => tabs.value?.fitAll());
});

watch(
  [() => ws.activeSessionId, () => ws.sessions.map((s) => s.id).join(",")],
  ([activeId, sessionIds], [previousActiveId]) => {
    const open = transferOpenSessionIds.value;
    const alive = new Set(sessionIds ? sessionIds.split(",") : []);
    let next = open;
    // 连接占位页（log_xxx）被真实会话替换时，把面板归属一起迁过去，
    // 否则刚连上就看到面板突然消失。
    if (
      activeId &&
      previousActiveId?.startsWith("log_") &&
      open.has(previousActiveId) &&
      !alive.has(previousActiveId)
    ) {
      next = new Set(next);
      next.delete(previousActiveId);
      next.add(activeId);
    }
    // 会话已关闭：清掉残留归属，避免以后新建会话撞上旧标记。
    for (const id of next) {
      if (id && !alive.has(id)) {
        if (next === open) next = new Set(next);
        next.delete(id);
      }
    }
    if (next !== open) transferOpenSessionIds.value = next;
  },
);

/** 快速连接 / 下拉框里的一行地址；WSL 显示 user@<distro> 或 <distro>。 */
function hostSubtitle(host: Host): string {
  if (host.kind === "wsl") {
    const user = host.wsl_user?.trim() ?? "";
    return user ? `${user}@${host.wsl_distro}` : host.wsl_distro ?? "wsl";
  }
  return `${host.username}@${host.address}`;
}

const statusText = computed(() => {
  const active = ws.activeSession;
  if (!active) return "未连接";
  const label =
    active.kind === "wsl"
      ? active.username
        ? `${active.username}@${active.address}`
        : active.address
      : `${active.username}@${active.address}`;
  return `${label} · ${active.cols}×${active.rows}`;
});
</script>

<template>
  <div class="app">
    <!-- 全局工具栏：右侧按钮切换收藏 / 历史侧栏，设置也从这里打开。 -->
    <header class="toolbar">
      <span class="toolbar__sep" />
      <span class="toolbar__meta faint">{{ ws.hosts.length }} 台主机 · {{ ws.sessions.length }} 个会话</span>
      <div class="toolbar__spacer" />
      <button
        class="toolbar__btn"
        :class="{ 'toolbar__btn--active': rightPanel === 'favorites' }"
        title="收藏面板 (Alt+F)"
        @click="toggleRightPanel('favorites')"
      >
        <Icon name="star" :size="14" /> 收藏
      </button>
      <button
        class="toolbar__btn"
        :class="{ 'toolbar__btn--active': rightPanel === 'history' }"
        title="历史面板 (Alt+H)"
        @click="toggleRightPanel('history')"
      >
        <Icon name="history" :size="14" /> 历史
      </button>
      <button
        class="toolbar__btn"
        :class="{ 'toolbar__btn--active': rightPanel === 'batch' }"
        title="批量执行 (Alt+M)：向多个已打开连接发送相同命令"
        @click="toggleRightPanel('batch')"
      >
        <Icon name="play" :size="14" /> 批量
      </button>
      <span class="toolbar__sep" />
      <button class="toolbar__btn toolbar__btn--icon" title="设置 (Ctrl+,)" @click="openSettings()">
        <Icon name="settings" :size="15" />
      </button>
    </header>

    <div class="app__body">
      <Sidebar
        :groups="ws.groupedHosts"
        :ungrouped-hosts="ws.ungroupedHosts"
        :hosts="ws.hosts"
        :sessions="ws.sessions"
        :view="ws.view"
        :filter="ws.hostFilter"
        :version="ws.info?.version ?? 'dev'"
        :rail="sidebarCollapsed"
        :style="sidebarStyle"
        @connect="connect"
        @edit="openEditHost"
        @remove="removeHost"
        @new-host="openNewHost"
        @new-host-in-group="openNewHostInGroup"
        @move-host="(host, group) => ws.moveHostToGroup(host, group)"
        @toggle-collapse="toggleSidebar"
        @update:filter="ws.hostFilter = $event"
        @update:view="ws.view = $event"
        @open-keys="keyDialogOpen = true"
      />

      <!-- 拖拽调宽手柄；折叠时隐藏，双击恢复默认宽度。 -->
      <div
        v-show="!sidebarCollapsed"
        class="sidebar-resizer"
        :class="{ 'sidebar-resizer--active': sidebarResizing }"
        title="拖动调整侧边栏宽度，双击恢复默认"
        @pointerdown="onResizeStart"
        @dblclick="resetSidebarWidth"
      >
        <span class="sidebar-resizer__line" />
      </div>

      <main class="app__main">
        <TerminalTabs
          v-show="ws.view === 'terminal'"
          ref="tabs"
          :sessions="ws.sessions"
          :active-id="ws.activeSessionId"
          :preferences="preferences"
          @activate="ws.activate"
          @close="closeSession"
          @close-many="closeMany"
          @reconnect="reconnectSession"
          @pick="pickConnectionForPane"
        />
        <TransferPanel
          v-if="ws.view === 'transfer'"
          :sessions="ws.sessions"
          :active-session-id="ws.activeSessionId"
          :preferences="preferences"
          :active="true"
        />
        <!-- 状态栏「传输」打开的下半框：新建实例时会按当前终端连接选中会话与目录。 -->
        <template v-if="ws.view === 'terminal' && bottomTransferOpen">
          <div
            class="bottom-splitter"
            :class="{ 'bottom-splitter--active': bottomResizing }"
            title="拖动调整高度，双击恢复默认"
            @pointerdown="onBottomResizeStart"
            @dblclick="resetBottomHeight"
          >
            <span class="bottom-splitter__line" />
          </div>
          <div class="bottom-transfer" :style="bottomTransferStyle">
            <TransferPanel
              :sessions="ws.sessions"
              :active-session-id="ws.activeSessionId"
              :preferences="preferences"
              :active="true"
              closable
              @close="closeBottomTransfer"
            />
          </div>
        </template>
      </main>

      <!-- 收藏 / 历史 / 批量执行作为右侧面板与主工作区分栏显示，不再占满主区域。 -->
      <template v-if="rightPanel !== 'none'">
        <div
          class="right-splitter"
          :class="{ 'right-splitter--active': rightResizing }"
          title="拖动调整宽度，双击恢复默认"
          @pointerdown="onRightResizeStart"
          @dblclick="resetRightWidth"
        >
          <span class="right-splitter__line" />
        </div>
        <aside class="right-panel" :style="rightPanelStyle">
          <BatchPanel
            v-if="rightPanel === 'batch'"
            :sessions="ws.sessions"
            :active-session-id="ws.activeSessionId"
            :preferences="preferences"
            :active="true"
            @execute="onBatchExecute"
          />
          <HistoryPanel
            v-else-if="rightPanel === 'history'"
            :has-session="hasSession"
            :active="true"
            @send="sendToTerminal"
          />
          <FavoritesPanel
            v-else
            :preferences="preferences"
            :has-session="hasSession"
            :active="true"
            :refresh-key="dataRefreshKey"
            @send="sendToTerminal"
          />
        </aside>
      </template>
    </div>

    <footer class="statusbar">
      <span class="statusbar__item">
        <Icon name="terminal" :size="12" />
        {{ statusText }}
      </span>
      <span v-if="ws.sessions.length > 0" class="statusbar__item faint">
        {{ ws.sessions.length }} 个会话
      </span>
      <button
        v-if="syncStatus?.logged_in"
        class="statusbar__item statusbar__btn"
        :title="syncStatus.last_error || 'GitHub 同步：点击打开设置'"
        @click="openSettings()"
      >
        <Icon name="refresh" :size="12" />
        {{ syncStatus.state === "error" ? "同步待重试" : `已同步 · ${formatRelative(syncStatus.last_success_at)}` }}
      </button>
      <div class="spacer" />
      <span class="statusbar__item faint" :title="ws.settings?.data_dir">
        <Icon name="shield" :size="12" />
        {{ ws.settings?.cipher_name ?? "—" }}
      </span>
      <template v-if="ws.activeSessionId">
        <span class="statusbar__sep" />
        <button class="statusbar__btn" title="向右分屏 (Alt+Shift+→)" @click="tabs?.splitRight()">
          <Icon name="split-right" :size="12" />
        </button>
        <button class="statusbar__btn" title="向下分屏 (Alt+Shift+↓)" @click="tabs?.splitDown()">
          <Icon name="split-down" :size="12" />
        </button>
        <span v-if="panes.multi" class="statusbar__item faint" title="当前分屏数">
          {{ panes.leafCount }} 分屏
        </span>
      </template>
      <button
        class="statusbar__btn"
        :class="{ 'statusbar__btn--active': bottomTransferOpen || ws.view === 'transfer' }"
        title="在终端下方打开传输面板"
        @click="toggleBottomTransfer"
      >
        <Icon name="upload" :size="12" /> 传输
      </button>
      <span class="statusbar__item faint">v{{ ws.info?.version ?? "dev" }}</span>
      <button class="statusbar__btn" title="在设置页检查更新" @click="openUpdateSettings()">
        <Icon name="refresh" :size="12" /> 更新
      </button>
      <button class="statusbar__btn" title="设置 (Ctrl+,)" @click="openSettings()">
        <Icon name="settings" :size="12" />
      </button>
    </footer>

    <HostDialog
      :open="hostDialogOpen"
      :host="editingHost"
      :keys="keys"
      :groups="ws.groups"
      :hosts="ws.hosts"
      :platform="ws.settings?.platform"
      :default-group="newHostGroup"
      @close="hostDialogOpen = false"
      @saved="onHostSaved"
      @deleted="onHostDeleted"
      @manage-keys="keyDialogOpen = true"
      @group-created="ws.groups = $event"
    />

    <KeyDialog
      :open="keyDialogOpen"
      :keys="keys"
      @close="keyDialogOpen = false"
      @changed="refreshKeys"
    />

    <SettingsDialog
      :open="settingsOpen"
      :initial-tab="settingsTab"
      :settings="ws.settings"
      @close="settingsOpen = false"
      @saved="onSettingsSaved"
    />

    <Modal
      :open="paletteOpen"
      :title="pendingLeaf ? '选择连接' : '快速连接'"
      :subtitle="
        pendingLeaf
          ? '从列表中选择一台主机打开会话，也可输入主机名、地址或发行版搜索'
          : '输入主机名、地址、发行版或分组，回车连接'
      "
      width="520px"
      @close="closePalette"
    >
      <input
        v-model="paletteQuery"
        class="palette__input"
        placeholder="搜索主机…"
        spellcheck="false"
        autofocus
        @keydown="onPaletteKey"
      />
      <div class="palette__list">
        <template v-for="section in paletteSections" :key="section.key">
          <div v-if="paletteSections.length > 1 || section.key" class="palette__group">
            <span class="truncate">{{ section.label }}</span>
            <span class="palette__group-count">{{ section.items.length }}</span>
          </div>
          <button
            v-for="item in section.items"
            :key="item.host.id"
            class="palette__item"
            :class="{ 'palette__item--active': item.index === paletteIndex }"
            @click="pickPaletteHost(item.host)"
            @mouseenter="paletteIndex = item.index"
          >
            <span class="palette__dot" :style="{ background: item.host.color || 'var(--text-faint)' }" />
            <span class="palette__name truncate">{{ item.host.name }}</span>
            <span v-if="item.host.kind === 'wsl'" class="palette__tag">WSL</span>
            <span class="palette__addr mono truncate">{{ hostSubtitle(item.host) }}</span>
          </button>
        </template>
        <div v-if="paletteResults.length === 0" class="empty">
          <p>没有匹配的主机</p>
        </div>
      </div>
    </Modal>

    <ToastHost />
    <ConfirmDialog />
  </div>
</template>

<style scoped>
.app {
  display: flex;
  flex-direction: column;
  height: 100%;
}

.app__body {
  flex: 1;
  display: flex;
  min-height: 0;
}

.app__main {
  flex: 1;
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
}

/* ---------- 顶部工具栏 ---------- */
.toolbar {
  height: 38px;
  flex-shrink: 0;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 0 10px;
  border-bottom: 1px solid var(--border);
  background: var(--bg-elevated);
}

.toolbar__brand {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  color: var(--accent);
  white-space: nowrap;
}

.toolbar__brand strong {
  color: var(--text);
  font-size: 12.5px;
  font-weight: 600;
}

.toolbar__sep {
  width: 1px;
  height: 16px;
  flex-shrink: 0;
  background: var(--border);
}

.toolbar__meta {
  font-size: 11px;
  white-space: nowrap;
}

.toolbar__spacer {
  flex: 1;
}

.toolbar__btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 5px;
  height: 26px;
  padding: 0 8px;
  border-radius: 7px;
  color: var(--text-dim);
  font-size: 12px;
  white-space: nowrap;
  transition: background 0.12s ease, color 0.12s ease;
}

.toolbar__btn:hover {
  background: var(--panel-2);
  color: var(--text);
}

.toolbar__btn--active,
.toolbar__btn--active:hover {
  background: var(--accent-soft);
  color: var(--accent);
  font-weight: 600;
}

.toolbar__btn--icon {
  width: 28px;
  padding: 0;
}

.toolbar__btn:focus-visible {
  outline: 2px solid var(--accent);
  outline-offset: -2px;
}

/* 右侧面板拖柄与主区域共享同一套视觉，不额外占用布局宽度。 */
.right-splitter {
  position: relative;
  z-index: 5;
  width: 7px;
  margin-left: -4px;
  margin-right: -3px;
  flex-shrink: 0;
  display: flex;
  justify-content: center;
  align-items: stretch;
  cursor: col-resize;
  touch-action: none;
}

.right-splitter__line {
  width: 1px;
  background: transparent;
  transition: background 0.12s ease;
}

.right-splitter:hover .right-splitter__line,
.right-splitter--active .right-splitter__line {
  background: var(--accent);
  width: 2px;
}

:global(body.is-resizing-right) {
  cursor: col-resize;
  user-select: none;
}

:global(body.is-resizing-right) * {
  cursor: col-resize !important;
}

/* ---------- 终端下方的传输分栏 ---------- */
.bottom-splitter {
  position: relative;
  z-index: 5;
  height: 7px;
  margin-top: -3px;
  margin-bottom: -4px;
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  cursor: row-resize;
  touch-action: none;
}

.bottom-splitter__line {
  width: 100%;
  height: 1px;
  background: transparent;
  transition: background 0.12s ease;
}

.bottom-splitter:hover .bottom-splitter__line,
.bottom-splitter--active .bottom-splitter__line {
  background: var(--accent);
  height: 2px;
}

:global(body.is-resizing-bottom) {
  cursor: row-resize;
  user-select: none;
}

:global(body.is-resizing-bottom) * {
  cursor: row-resize !important;
}

.bottom-transfer {
  flex-shrink: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  border-top: 1px solid var(--border);
  background: var(--bg);
}

.right-panel {
  flex-shrink: 0;
  min-width: 0;
  min-height: 0;
  display: flex;
  flex-direction: column;
  overflow: hidden;
  border-left: 1px solid var(--border);
  background: var(--bg);
}

/*
 * 拖拽手柄叠在侧边栏右边缘上（负边距抵消自身宽度），
 * 这样它不占布局宽度，也不影响 --border 的视觉位置。
 */
.sidebar-resizer {
  position: relative;
  z-index: 5;
  width: 7px;
  margin-left: -4px;
  margin-right: -3px;
  flex-shrink: 0;
  cursor: col-resize;
  display: flex;
  justify-content: center;
  align-items: stretch;
  touch-action: none;
}

.sidebar-resizer__line {
  width: 1px;
  background: transparent;
  transition: background 0.12s ease;
}

.sidebar-resizer:hover .sidebar-resizer__line,
.sidebar-resizer--active .sidebar-resizer__line {
  background: var(--accent);
  width: 2px;
}

/* 拖拽过程中全局禁选，光标保持为列宽调整样式。 */
:global(body.is-resizing-sidebar) {
  cursor: col-resize;
  user-select: none;
}

:global(body.is-resizing-sidebar) * {
  cursor: col-resize !important;
}

.statusbar {
  display: flex;
  align-items: center;
  gap: 12px;
  height: 26px;
  padding: 0 10px;
  background: var(--bg-elevated);
  border-top: 1px solid var(--border);
  font-size: 11px;
  color: var(--text-dim);
  flex-shrink: 0;
}

.statusbar__item {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.statusbar__btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  padding: 2px 6px;
  border-radius: 4px;
  color: var(--text-dim);
  font-size: 11px;
}

.statusbar__btn:hover {
  background: var(--panel-2);
  color: var(--text);
}

.statusbar__btn--active,
.statusbar__btn--active:hover {
  background: var(--accent-soft);
  color: var(--accent);
  font-weight: 600;
}

.statusbar__sep {
  width: 1px;
  height: 12px;
  flex-shrink: 0;
  background: var(--border);
}

.spacer {
  flex: 1;
}

.palette__input {
  width: 100%;
  margin-bottom: 10px;
}

.palette__list {
  display: flex;
  flex-direction: column;
  gap: 2px;
  max-height: 300px;
  overflow-y: auto;
}

.palette__group {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 9px 9px 3px;
  font-size: 11px;
  font-weight: 600;
  color: var(--text-faint);
}

.palette__group:not(:first-child) {
  margin-top: 6px;
  padding-top: 10px;
  border-top: 1px solid var(--border);
}

.palette__group-count {
  padding: 0 5px;
  border-radius: 8px;
  background: var(--panel-2);
  font-size: 10px;
  font-weight: 500;
  color: var(--text-dim);
}

.palette__item {
  display: flex;
  align-items: center;
  gap: 9px;
  padding: 7px 9px;
  border-radius: var(--radius-sm);
  font-size: 12.5px;
  text-align: left;
}

.palette__item--active {
  background: var(--accent-soft);
}

.palette__dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  flex-shrink: 0;
}

.palette__name {
  flex: 1;
  min-width: 0;
}

.palette__tag {
  flex: none;
  padding: 0 4px;
  border-radius: 4px;
  background: var(--panel-3);
  color: var(--text-dim);
  font-size: 9px;
  font-weight: 600;
  line-height: 14px;
}

.palette__addr {
  font-size: 11px;
  color: var(--text-faint);
  max-width: 200px;
}
</style>
