<script setup lang="ts">
import { Dialogs } from "@wailsio/runtime";
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";

import { api, EVENTS, onEvent, toAppError } from "../api/client";
import type {
  Preferences,
  RemoteEntry,
  RemoteListResult,
  SessionInfo,
  TransferTask,
} from "../api/types";
import { ensureSessionCwd, getSessionCwd, setSessionCwd } from "../runtime/sessionCwd";
import { confirmAction } from "../stores/confirm";
import { useToastStore } from "../stores/toast";
import { formatBytes, formatRelative, formatSpeed } from "../utils/format";
import Icon from "./ui/Icon.vue";

const props = defineProps<{
  sessions: SessionInfo[];
  activeSessionId: string;
  preferences: Preferences | null;
  active: boolean;
  /** 下方分栏里显示关闭按钮；整页传输视图不需要。 */
  closable?: boolean;
}>();

const emit = defineEmits<{ close: [] }>();

const toast = useToastStore();
const targetSessionId = ref(props.activeSessionId);
const currentPath = ref("");
const entries = ref<RemoteEntry[]>([]);
const selected = ref<Set<string>>(new Set());
/** 勾选框默认隐藏，点“选择”后才显示；选中集合始终保留，下载流程不变。 */
const selectMode = ref(false);
const loading = ref(false);
const recursive = ref(true);
const tasks = ref<TransferTask[]>([]);
const scpCommand = ref("");
const scpRunning = ref(false);

let offTask: (() => void) | null = null;
/** 目录加载可能并发（切会话/手动输入），只接受最后一次请求的结果。 */
let browseSeq = 0;

const target = computed(() => {
  const id = targetSessionId.value || props.activeSessionId;
  return props.sessions.find((s) => s.id === id) ?? null;
});

const canBrowse = computed(() => !!target.value);
/** WSL 会话走 tar 管道文件面板，但不支持 scp 命令 / rz-sz。 */
const isWSLTarget = computed(() => target.value?.kind === "wsl");

function sessionSubtitle(session: SessionInfo): string {
  if (session.kind === "wsl") {
    return session.username ? `${session.username}@${session.address}` : session.address;
  }
  return `${session.username}@${session.address}`;
}

const selectedPaths = computed(() => Array.from(selected.value));

const activeTasks = computed(() =>
  tasks.value.filter((t) => t.status === "running" || t.status === "pending"),
);

onMounted(() => {
  offTask = onEvent<TransferTask>(EVENTS.transferTask, (task) => {
    const idx = tasks.value.findIndex((t) => t.id === task.id);
    if (idx >= 0) tasks.value[idx] = task;
    else tasks.value.unshift(task);
  });
  void refreshTasks();
  void openTargetDirectory();
});

onBeforeUnmount(() => {
  offTask?.();
  browseSeq += 1; // 丢弃卸载后到达的目录响应
});

watch(
  () => props.active,
  (active) => {
    if (active) void refreshTasks();
  },
);

watch(
  () => props.activeSessionId,
  (id, previous) => {
    // 跟随终端当前连接，除非用户已经在下拉框里手动选了别的会话。
    if (!targetSessionId.value || targetSessionId.value === previous) {
      targetSessionId.value = id;
    }
  },
);

watch(targetSessionId, () => {
  void openTargetDirectory();
});

/**
 * 选中连接后默认进入该连接的当前目录。
 * 目录来自终端里的 cd / OSC 7 跟踪；没有记录时回落到远端 home。
 */
async function openTargetDirectory() {
  const session = target.value;
  if (!session) {
    entries.value = [];
    selected.value = new Set();
    currentPath.value = "";
    return;
  }
  const expected = session.id;
  // 先把已跟踪到的目录填进地址栏，远程列表加载期间用户也能看到当前路径。
  currentPath.value = getSessionCwd(session.id);
  const path = await ensureSessionCwd(session);
  if (target.value?.id !== expected) return; // 期间用户换了连接
  currentPath.value = path;
  await browse(path, true);
}

async function refreshTasks() {
  try {
    tasks.value = await api.listTransfers();
  } catch {
    /* 传输记录读取失败不影响主流程 */
  }
}

/** 显式刷新：只重新读取数据，不重载页面（重载会断开所有 SSH 会话）。 */
async function refreshAll() {
  await Promise.all([
    refreshTasks(),
    canBrowse.value ? browse(currentPath.value) : Promise.resolve(),
  ]);
}

async function browse(path: string, fallbackHome = false) {
  if (!canBrowse.value) {
    toast.warning("请先打开一个终端会话");
    return;
  }
  const seq = ++browseSeq;
  const session = target.value;
  loading.value = true;
  try {
    const result: RemoteListResult = await api.listRemote({
      session_id: session?.id ?? "",
      host_id: session?.host_id ?? "",
      path,
    });
    if (seq !== browseSeq) return;
    currentPath.value = result.path;
    entries.value = result.entries;
    selected.value = new Set();
    if (session) setSessionCwd(session.id, result.path, false);
  } catch (err) {
    if (seq !== browseSeq) return;
    // 跟踪到的目录可能已被删掉：空路径让后端重新解析 home。
    if (fallbackHome && path) {
      await browse("");
      return;
    }
    toast.error(toAppError(err).message);
  } finally {
    if (seq === browseSeq) loading.value = false;
  }
}

function enter(entry: RemoteEntry) {
  if (entry.is_dir) void browse(entry.path);
}

function goUp() {
  if (!currentPath.value) return;
  const parts = currentPath.value.split("/").filter(Boolean);
  parts.pop();
  void browse("/" + parts.join("/"));
}

function toggleSelect(entry: RemoteEntry) {
  const next = new Set(selected.value);
  if (next.has(entry.path)) next.delete(entry.path);
  else next.add(entry.path);
  selected.value = next;
}

/** 非选择模式下单击行不改动选中项；双击仍可进入目录。 */
function onRowClick(entry: RemoteEntry) {
  if (selectMode.value) toggleSelect(entry);
}

function toggleSelectMode() {
  selectMode.value = !selectMode.value;
}

function clearSelection() {
  selected.value = new Set();
}

function selectAll() {
  if (selected.value.size === entries.value.length) selected.value = new Set();
  else selected.value = new Set(entries.value.map((e) => e.path));
}

async function pickUpload() {
  if (!canBrowse.value) {
    toast.warning("请先打开一个终端会话");
    return;
  }
  let picked: string | string[] | null = null;
  try {
    picked = await Dialogs.OpenFile({
      Title: "选择要上传的文件",
      CanChooseFiles: true,
      CanChooseDirectories: false,
      AllowsMultipleSelection: true,
    });
  } catch {
    return;
  }
  const paths = Array.isArray(picked) ? picked : picked ? [picked] : [];
  if (paths.length === 0) return;
  await startUpload(paths);
}

async function startUpload(paths: string[]) {
  try {
    const created = await api.upload({
      session_id: target.value?.id ?? "",
      host_id: target.value?.host_id ?? "",
      local_paths: paths,
      remote_paths: [],
      remote_dir: currentPath.value || ".",
      local_dir: "",
      recursive: recursive.value,
    });
    for (const task of created) {
      const idx = tasks.value.findIndex((t) => t.id === task.id);
      if (idx < 0) tasks.value.unshift(task);
    }
    toast.info(`已开始上传 ${paths.length} 个文件`);
  } catch (err) {
    toast.error(toAppError(err).message);
  }
}

async function download() {
  if (!canBrowse.value) {
    toast.warning("请先打开一个终端会话");
    return;
  }
  if (selectedPaths.value.length === 0) {
    toast.warning("请先选择要下载的文件");
    return;
  }
  let dir = props.preferences?.download_dir ?? "";
  try {
    const picked = await Dialogs.OpenFile({
      Title: "选择保存目录",
      CanChooseFiles: false,
      CanChooseDirectories: true,
      CanCreateDirectories: true,
      Directory: dir || undefined,
    });
    if (typeof picked === "string" && picked) dir = picked;
    else if (Array.isArray(picked) && picked[0]) dir = picked[0];
  } catch {
    return;
  }
  if (!dir) return;

  try {
    const created = await api.download({
      session_id: target.value?.id ?? "",
      host_id: target.value?.host_id ?? "",
      local_paths: [],
      remote_paths: selectedPaths.value,
      remote_dir: "",
      local_dir: dir,
      recursive: recursive.value,
    });
    for (const task of created) {
      const idx = tasks.value.findIndex((t) => t.id === task.id);
      if (idx < 0) tasks.value.unshift(task);
    }
    toast.info(`已开始下载 ${created.length} 个文件到 ${dir}`);
  } catch (err) {
    toast.error(toAppError(err).message);
  }
}

async function removeRemote() {
  if (selectedPaths.value.length === 0) {
    toast.warning("请先选择要删除的项");
    return;
  }
  const ok = await confirmAction({
    title: "删除远端文件",
    message: `确定删除选中的 ${selectedPaths.value.length} 项吗？`,
    detail: selectedPaths.value.join("\n"),
    danger: true,
    confirmText: "删除",
  });
  if (!ok) return;
  try {
    for (const path of selectedPaths.value) {
      await api.remoteRemove({
        session_id: target.value?.id ?? "",
        host_id: target.value?.host_id ?? "",
        path,
      });
    }
    toast.success("已删除");
    await browse(currentPath.value);
  } catch (err) {
    toast.error(toAppError(err).message);
  }
}

async function makeDir() {
  const name = window.prompt("新目录名称");
  if (!name || !name.trim()) return;
  const path = `${currentPath.value.replace(/\/$/, "")}/${name.trim()}`;
  try {
    await api.remoteMkdir({
      session_id: target.value?.id ?? "",
      host_id: target.value?.host_id ?? "",
      path,
    });
    await browse(currentPath.value);
  } catch (err) {
    toast.error(toAppError(err).message);
  }
}

async function runScp() {
  if (isWSLTarget.value || !scpCommand.value.trim()) return;
  scpRunning.value = true;
  try {
    const result = await api.runScpCommand(scpCommand.value.trim());
    for (const task of result.tasks) {
      const idx = tasks.value.findIndex((t) => t.id === task.id);
      if (idx < 0) tasks.value.unshift(task);
    }
    toast.success(`scp 已提交到 ${result.host_name}（${result.upload ? "上传" : "下载"}）`);
    scpCommand.value = "";
  } catch (err) {
    toast.error(toAppError(err).message);
  } finally {
    scpRunning.value = false;
  }
}

async function cancel(task: TransferTask) {
  try {
    await api.cancelTransfer(task.id);
  } catch (err) {
    toast.error(toAppError(err).message);
  }
}

async function clearFinished() {
  try {
    await api.clearFinishedTransfers();
    await refreshTasks();
  } catch (err) {
    toast.error(toAppError(err).message);
  }
}

function statusLabel(status: string): string {
  switch (status) {
    case "running":
      return "进行中";
    case "done":
      return "完成";
    case "failed":
      return "失败";
    case "canceled":
      return "已取消";
    default:
      return "等待";
  }
}

function percent(task: TransferTask): number {
  if (task.status === "done") return 100;
  if (task.total <= 0) return 0;
  return Math.min(100, Math.round((task.transferred / task.total) * 100));
}
</script>

<template>
  <section class="xfer">
    <header class="panel-header">
      <Icon name="upload" :size="15" class="dim" />
      <span class="panel-title">文件传输</span>
      <select v-model="targetSessionId" class="xfer__target">
        <option value="">选择会话</option>
        <option v-for="s in props.sessions" :key="s.id" :value="s.id">
          {{ s.title }} ({{ sessionSubtitle(s) }})
        </option>
      </select>
      <div class="spacer" />
      <label class="checkbox">
        <input v-model="recursive" type="checkbox" />
        包含子目录
      </label>
      <button
        class="btn btn--sm"
        title="刷新远端目录与传输记录（不会重载页面）"
        :disabled="loading"
        @click="refreshAll"
      >
        <Icon name="refresh" :size="13" /> 刷新
      </button>
      <button
        v-if="props.closable"
        class="icon-btn"
        title="关闭下方传输面板"
        @click="emit('close')"
      >
        <Icon name="x" :size="14" />
      </button>
    </header>

    <div class="xfer__body">
      <div class="xfer__browser">
        <div class="xfer__path">
          <button class="icon-btn" title="上级目录" :disabled="!canBrowse" @click="goUp">
            <Icon name="arrow-left" :size="14" />
          </button>
          <input
            :value="currentPath"
            class="mono"
            title="当前为连接的远端目录，可直接输入路径后回车"
            placeholder="/home/user"
            spellcheck="false"
            @keyup.enter="browse(($event.target as HTMLInputElement).value)"
          />
          <button v-if="selectMode" class="icon-btn" title="全选/取消全选" @click="selectAll">
            <Icon name="check" :size="14" />
          </button>
        </div>

        <div v-if="!canBrowse" class="empty">
          <Icon name="server" :size="20" />
          <p>请先打开一个终端会话<br />传输会复用该会话的连接</p>
        </div>

        <div v-else class="xfer__entries">
          <div
            v-for="entry in entries"
            :key="entry.path"
            class="frow"
            :class="{ 'frow--selected': selected.has(entry.path) }"
            @click="onRowClick(entry)"
            @dblclick="enter(entry)"
          >
            <input
              v-if="selectMode"
              type="checkbox"
              class="frow__check"
              :checked="selected.has(entry.path)"
              @click.stop="toggleSelect(entry)"
            />
            <Icon :name="entry.is_dir ? 'folder' : 'file'" :size="14" class="frow__icon" />
            <span class="frow__name truncate">{{ entry.name }}</span>
            <span class="frow__size mono faint">{{ entry.is_dir ? "—" : formatBytes(entry.size) }}</span>
            <span class="frow__time faint">{{ formatRelative(entry.mod_time) }}</span>
          </div>
          <div v-if="entries.length === 0 && !loading" class="empty">
            <p>目录为空</p>
          </div>
        </div>

        <div class="xfer__actions">
          <button class="btn btn--primary btn--sm" :disabled="!canBrowse" @click="pickUpload">
            <Icon name="upload" :size="13" /> 上传
          </button>
          <button
            class="btn btn--sm"
            :class="{ 'btn--primary': selectMode }"
            :disabled="!canBrowse"
            :title="selectMode ? '隐藏勾选框（保留已选文件）' : '显示勾选框以选择要下载的文件'"
            @click="toggleSelectMode"
          >
            <Icon name="check" :size="13" /> {{ selectMode ? "完成选择" : "选择" }}
          </button>
          <button class="btn btn--sm" :disabled="selectedPaths.length === 0" @click="download">
            <Icon name="download" :size="13" /> 下载
          </button>
          <button class="btn btn--sm" :disabled="!canBrowse" @click="makeDir">
            <Icon name="folder-plus" :size="13" /> 新建目录
          </button>
          <button
            class="btn btn--sm btn--danger"
            :disabled="selectedPaths.length === 0"
            @click="removeRemote"
          >
            <Icon name="trash" :size="13" /> 删除
          </button>
          <button
            v-if="selectedPaths.length > 0"
            class="btn btn--sm btn--ghost"
            title="清空已选文件"
            @click="clearSelection"
          >
            已选 {{ selectedPaths.length }} · 清空
          </button>
          <div class="spacer" />
          <span class="faint xfer__hint">
            {{ isWSLTarget ? "WSL 会话通过 tar 管道传输" : "rz / sz 可直接在终端里使用" }}
          </span>
        </div>
      </div>

      <div class="xfer__side">
        <div class="xfer__scp">
          <label class="xfer__scp-label">
            <Icon name="terminal" :size="12" />
            scp 命令
          </label>
          <textarea
            v-model="scpCommand"
            rows="2"
            class="mono"
            :disabled="isWSLTarget"
            :placeholder="
              isWSLTarget
                ? 'WSL 主机请直接使用上方文件列表上传/下载'
                : 'scp -r ./dist root@192.168.1.10:/var/www'
            "
            spellcheck="false"
            @keydown.ctrl.enter="runScp"
          />
          <div class="xfer__scp-actions">
            <span class="faint">
              {{ isWSLTarget ? "WSL 主机请直接使用上方文件列表上传/下载" : "Ctrl + Enter 执行" }}
            </span>
            <button
              class="btn btn--sm btn--primary"
              :disabled="scpRunning || isWSLTarget"
              @click="runScp"
            >
              {{ scpRunning ? "提交中…" : "执行" }}
            </button>
          </div>
        </div>

        <div class="xfer__tasks-head">
          <span class="panel-title">传输记录</span>
          <span v-if="activeTasks.length > 0" class="chip chip--accent">{{ activeTasks.length }} 进行中</span>
          <div class="spacer" />
          <button class="btn btn--sm btn--ghost" @click="clearFinished">清理已完成</button>
        </div>

        <div class="xfer__tasks">
          <div v-if="tasks.length === 0" class="empty">
            <Icon name="upload" :size="18" />
            <p>暂无传输记录</p>
          </div>
          <div v-for="task in tasks" :key="task.id" class="task">
            <div class="task__head">
              <Icon
                :name="task.direction === 'upload' ? 'upload' : 'download'"
                :size="13"
                :class="task.direction === 'upload' ? 'task__up' : 'task__down'"
              />
              <span class="task__name truncate">{{ task.name }}</span>
              <span class="chip" :class="{
                'chip--success': task.status === 'done',
                'chip--danger': task.status === 'failed',
                'chip--accent': task.status === 'running',
              }">{{ statusLabel(task.status) }}</span>
              <button
                v-if="task.status === 'running' || task.status === 'pending'"
                class="icon-btn icon-btn--danger"
                title="取消"
                @click="cancel(task)"
              >
                <Icon name="x" :size="12" />
              </button>
            </div>
            <div class="task__bar">
              <div class="task__bar-fill" :style="{ width: `${percent(task)}%` }" />
            </div>
            <div class="task__meta faint">
              <span>{{ formatBytes(task.transferred) }} / {{ formatBytes(task.total) }}</span>
              <span v-if="task.status === 'running'">{{ formatSpeed(task.speed) }}</span>
              <span v-if="task.error" class="task__error truncate">{{ task.error }}</span>
            </div>
          </div>
        </div>
      </div>
    </div>
  </section>
</template>

<style scoped>
.xfer {
  flex: 1;
  display: flex;
  flex-direction: column;
  min-width: 0;
  /*
   * 关键：flex 项默认 min-height:auto，会被内容撑到文件列表的完整高度，
   * 于是内部 overflow-y:auto 永远不触发、底部内容被外层裁掉。
   */
  min-height: 0;
  overflow: hidden;
  background: var(--bg);
}

.spacer {
  flex: 1;
}

.xfer__target {
  max-width: 260px;
  padding: 4px 8px;
  font-size: 12px;
  height: 28px;
}

.xfer__body {
  flex: 1;
  display: flex;
  min-height: 0;
  overflow: hidden;
}

.xfer__browser {
  flex: 1;
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
  border-right: 1px solid var(--border);
}

.xfer__path {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 9px 12px;
  border-bottom: 1px solid var(--border);
  flex-shrink: 0;
}

.xfer__path input {
  flex: 1;
  font-size: 12px;
  padding: 5px 9px;
}

.xfer__entries {
  flex: 1 1 0;
  min-height: 0;
  overflow-y: auto;
  overscroll-behavior: contain;
  padding: 6px 8px;
}

.frow {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 5px 8px;
  border-radius: var(--radius-sm);
  font-size: 12.5px;
  cursor: pointer;
}

.frow:hover {
  background: var(--panel);
}

.frow--selected {
  background: var(--accent-soft);
}

.frow__check {
  width: 14px;
  height: 14px;
  padding: 0;
  accent-color: var(--accent);
}

.frow__icon {
  color: var(--text-faint);
  flex-shrink: 0;
}

.frow__name {
  flex: 1;
  min-width: 0;
}

.frow__size {
  width: 78px;
  text-align: right;
  font-size: 11px;
}

.frow__time {
  width: 88px;
  text-align: right;
  font-size: 11px;
}

.xfer__actions {
  display: flex;
  align-items: center;
  gap: 7px;
  padding: 9px 12px;
  border-top: 1px solid var(--border);
  background: var(--bg-elevated);
  flex-shrink: 0;
}

.xfer__hint {
  font-size: 11px;
}

.xfer__side {
  width: 372px;
  flex-shrink: 0;
  display: flex;
  flex-direction: column;
  background: var(--bg-elevated);
  min-height: 0;
  overflow: hidden;
}

.xfer__scp {
  padding: 12px;
  border-bottom: 1px solid var(--border);
  display: flex;
  flex-direction: column;
  gap: 7px;
  flex-shrink: 0;
}

.xfer__scp-label {
  display: flex;
  align-items: center;
  gap: 5px;
  font-size: 11.5px;
  font-weight: 500;
  color: var(--text-dim);
}

.xfer__scp textarea {
  font-size: 11.5px;
  resize: vertical;
}

.xfer__scp textarea:disabled {
  opacity: 0.6;
  cursor: not-allowed;
  resize: none;
}

.xfer__scp-actions {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 11px;
}

.xfer__tasks-head {
  display: flex;
  align-items: center;
  gap: 7px;
  padding: 10px 12px 6px;
  flex-shrink: 0;
}

.xfer__tasks {
  flex: 1 1 0;
  min-height: 0;
  overflow-y: auto;
  overscroll-behavior: contain;
  padding: 0 12px 14px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.task {
  padding: 8px 10px;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  background: var(--panel);
}

.task__head {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  margin-bottom: 6px;
}

.task__name {
  flex: 1;
  min-width: 0;
}

.task__up {
  color: var(--accent);
}

.task__down {
  color: var(--success);
}

.task__bar {
  height: 4px;
  border-radius: 3px;
  background: var(--panel-3);
  overflow: hidden;
}

.task__bar-fill {
  height: 100%;
  background: var(--accent);
  border-radius: 3px;
  transition: width 0.2s ease;
}

.task__meta {
  display: flex;
  gap: 10px;
  margin-top: 4px;
  font-size: 10.5px;
}

.task__error {
  color: var(--danger);
  max-width: 190px;
}
</style>
