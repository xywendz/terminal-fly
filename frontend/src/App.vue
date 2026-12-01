<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";

import { api, EVENTS, onEvent, requestUpdateCheck, toAppError } from "./api/client";
import type {
  Host,
  HostKeyEvent,
  NotifyEvent,
  Preferences,
  SessionInfo,
  TerminalDataEvent,
} from "./api/types";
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
import { clearTerminalHandlers, dispatchTerminalData } from "./runtime/terminalBus";
import { confirmAction } from "./stores/confirm";
import { useToastStore } from "./stores/toast";
import { useWorkspaceStore } from "./stores/workspace";

const ws = useWorkspaceStore();
const toast = useToastStore();

const tabs = ref<InstanceType<typeof TerminalTabs> | null>(null);

// ---------- 对话框状态 ----------
const hostDialogOpen = ref(false);
const editingHost = ref<Host | null>(null);
const newHostGroup = ref("");
const keyDialogOpen = ref(false);
const settingsOpen = ref(false);
const paletteOpen = ref(false);
const paletteQuery = ref("");
const paletteIndex = ref(0);

const keys = ref<Awaited<ReturnType<typeof api.listKeys>>>([]);

const preferences = computed<Preferences | null>(() => ws.preferences);
const hasSession = computed(() => ws.sessions.length > 0);

const paletteResults = computed(() => {
  const kw = paletteQuery.value.trim().toLowerCase();
  const list = kw
    ? ws.hosts.filter((h) =>
        `${h.name} ${h.address} ${h.username} ${h.group}`.toLowerCase().includes(kw),
      )
    : ws.hosts;
  return list.slice(0, 8);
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
  ];

  window.addEventListener("keydown", onGlobalKeydown);
});

onBeforeUnmount(() => {
  offs.forEach((off) => off());
  window.removeEventListener("keydown", onGlobalKeydown);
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
  await ws.openSession(host);
}

async function removeHost(host: Host) {
  const ok = await confirmAction({
    title: "删除主机",
    message: `确定删除「${host.name}」吗？`,
    detail: "该主机保存的密码与 passphrase 也会一并清除。",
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
    settingsOpen.value = true;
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
    if (view === "terminal") {
      requestAnimationFrame(() => tabs.value?.fitActive());
    }
  },
);

const statusText = computed(() => {
  const active = ws.activeSession;
  if (!active) return "未连接";
  return `${active.username}@${active.address} · ${active.cols}×${active.rows}`;
});
</script>

<template>
  <div class="app">
    <div class="app__body">
      <Sidebar
        :groups="ws.groupedHosts"
        :hosts="ws.hosts"
        :sessions="ws.sessions"
        :view="ws.view"
        :filter="ws.hostFilter"
        :version="ws.info?.version ?? 'dev'"
        @connect="connect"
        @edit="openEditHost"
        @remove="removeHost"
        @new-host="openNewHost"
        @new-host-in-group="openNewHostInGroup"
        @update:filter="ws.hostFilter = $event"
        @update:view="ws.view = $event"
        @open-keys="keyDialogOpen = true"
        @open-settings="settingsOpen = true"
      />

      <main class="app__main">
        <TerminalTabs
          v-show="ws.view === 'terminal'"
          ref="tabs"
          :sessions="ws.sessions"
          :active-id="ws.activeSessionId"
          :preferences="preferences"
          @activate="ws.activate"
          @close="closeSession"
          @create="openNewHost"
        />
        <FavoritesPanel
          v-if="ws.view === 'favorites'"
          :preferences="preferences"
          :has-session="hasSession"
          :active="ws.view === 'favorites'"
          @send="sendToTerminal"
        />
        <HistoryPanel
          v-else-if="ws.view === 'history'"
          :has-session="hasSession"
          :active="ws.view === 'history'"
          @send="sendToTerminal"
        />
        <TransferPanel
          v-else-if="ws.view === 'transfer'"
          :sessions="ws.sessions"
          :active-session-id="ws.activeSessionId"
          :preferences="preferences"
          :active="ws.view === 'transfer'"
        />
      </main>
    </div>

    <footer class="statusbar">
      <span class="statusbar__item">
        <Icon name="terminal" :size="12" />
        {{ statusText }}
      </span>
      <span v-if="ws.sessions.length > 0" class="statusbar__item faint">
        {{ ws.sessions.length }} 个会话
      </span>
      <div class="spacer" />
      <span class="statusbar__item faint" :title="ws.settings?.data_dir">
        <Icon name="shield" :size="12" />
        {{ ws.settings?.cipher_name ?? "—" }}
      </span>
      <span class="statusbar__item faint">v{{ ws.info?.version ?? "dev" }}</span>
      <button class="statusbar__btn" title="检查更新" @click="requestUpdateCheck">
        <Icon name="refresh" :size="12" /> 更新
      </button>
      <button class="statusbar__btn" title="设置 (Ctrl+,)" @click="settingsOpen = true">
        <Icon name="settings" :size="12" />
      </button>
    </footer>

    <HostDialog
      :open="hostDialogOpen"
      :host="editingHost"
      :keys="keys"
      :groups="ws.groups"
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
      :settings="ws.settings"
      @close="settingsOpen = false"
      @saved="onSettingsSaved"
    />

    <Modal
      :open="paletteOpen"
      title="快速连接"
      subtitle="输入主机名、地址或分组，回车连接"
      width="520px"
      @close="paletteOpen = false"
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
        <button
          v-for="(host, index) in paletteResults"
          :key="host.id"
          class="palette__item"
          :class="{ 'palette__item--active': index === paletteIndex }"
          @click="paletteOpen = false; connect(host)"
          @mouseenter="paletteIndex = index"
        >
          <span class="palette__dot" :style="{ background: host.color || 'var(--text-faint)' }" />
          <span class="palette__name truncate">{{ host.name }}</span>
          <span class="palette__addr mono truncate">{{ host.username }}@{{ host.address }}</span>
        </button>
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

.palette__addr {
  font-size: 11px;
  color: var(--text-faint);
  max-width: 200px;
}
</style>
