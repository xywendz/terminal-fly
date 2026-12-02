<script setup lang="ts">
import { computed, ref, watch } from "vue";

import { api } from "../api/client";
import type { Preferences, SessionInfo } from "../api/types";
import { trackShellCommand } from "../runtime/sessionCwd";
import { textToB64 } from "../utils/base64";
import Icon from "./ui/Icon.vue";

const props = defineProps<{
  sessions: SessionInfo[];
  activeSessionId: string;
  preferences: Preferences | null;
  active: boolean;
}>();

const emit = defineEmits<{ execute: [] }>();

type RunMode = "parallel" | "sequential";
type SessionState = "ready" | "sending" | "done" | "stopped" | "failed";

interface Progress {
  sent: number;
  total: number;
  status: SessionState;
}

const commandText = ref("");
const mode = ref<RunMode>("parallel");
const interval = ref(300);
const recordHistory = ref(true);
const running = ref(false);
const stopRequested = ref(false);
const selectedIds = ref<Set<string>>(new Set());
const progress = ref<Record<string, Progress>>({});
let manualSelection = false;

const selectableSessions = computed(() =>
  props.sessions.filter((s) => s.status === "active"),
);

const commands = computed(() =>
  commandText.value
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter((line) => line.length > 0 && !line.startsWith("#")),
);

const canRun = computed(
  () => !running.value && commands.value.length > 0 && selectedIds.value.size > 0,
);

// 首次挂载与活动连接变化时，默认跟随当前连接，除非用户手动改过勾选。
function initSelection() {
  if (manualSelection) return;
  selectedIds.value = props.activeSessionId ? new Set([props.activeSessionId]) : new Set();
}
initSelection();

watch(() => props.activeSessionId, initSelection);

function toggleSession(id: string) {
  manualSelection = true;
  const next = new Set(selectedIds.value);
  if (next.has(id)) next.delete(id);
  else next.add(id);
  selectedIds.value = next;
}

function selectAll() {
  manualSelection = true;
  selectedIds.value = new Set(selectableSessions.value.map((s) => s.id));
}

function clearSelection() {
  manualSelection = true;
  selectedIds.value = new Set();
}

function clear() {
  if (running.value) return;
  commandText.value = "";
  progress.value = {};
  manualSelection = false;
  initSelection();
}

function statusLabel(id: string): string {
  const p = progress.value[id];
  if (!p) return "待执行";
  switch (p.status) {
    case "sending":
      return `${p.sent}/${p.total}`;
    case "done":
      return "完成";
    case "stopped":
      return `${p.sent}/${p.total} 已停止`;
    case "failed":
      return `${p.sent}/${p.total} 失败`;
    default:
      return "待执行";
  }
}

function statusClass(id: string): string {
  const status = progress.value[id]?.status;
  if (status === "sending") return "chip--accent";
  if (status === "done") return "chip--success";
  if (status === "failed" || status === "stopped") return "chip--danger";
  return "";
}

function delay(ms: number): Promise<void> {
  return new Promise((resolve) => window.setTimeout(resolve, ms));
}

async function sendOne(id: string, command: string) {
  const p = progress.value[id];
  if (!p) return;
  if (!props.sessions.some((s) => s.id === id && s.status === "active")) {
    p.status = "failed";
    return;
  }
  // cd 命令需要同步更新会话目录，传输面板的"当前目录"依赖它。
  trackShellCommand(id, command);
  try {
    await api.writeSession(id, textToB64(`${command}\r`));
    p.sent += 1;
    p.status = "sending";
    if (recordHistory.value && props.preferences?.capture_history !== false) {
      void api
        .recordCommand({ session_id: id, command, source: "batch" })
        .catch(() => undefined);
    }
  } catch {
    p.status = "failed";
  }
}

async function run() {
  if (!canRun.value) return;
  const targets = Array.from(selectedIds.value).filter((id) =>
    props.sessions.some((s) => s.id === id && s.status === "active"),
  );
  const lines = commands.value.slice();
  if (targets.length === 0 || lines.length === 0) return;

  emit("execute"); // 让主视图切回终端，方便观察输出
  running.value = true;
  stopRequested.value = false;
  const next: Record<string, Progress> = {};
  for (const id of targets) next[id] = { sent: 0, total: lines.length, status: "ready" };
  progress.value = next;

  const pause = Math.max(0, Math.min(5000, Number(interval.value) || 0));
  try {
    if (mode.value === "parallel") {
      // 每条命令同时发到所有目标；单个目标内部仍保持行顺序。
      for (let i = 0; i < lines.length; i += 1) {
        if (stopRequested.value) break;
        await Promise.all(targets.map((id) => sendOne(id, lines[i] ?? "")));
        if (i < lines.length - 1 && pause > 0) await delay(pause);
      }
    } else {
      for (const id of targets) {
        if (stopRequested.value) break;
        for (let i = 0; i < lines.length; i += 1) {
          if (stopRequested.value) break;
          await sendOne(id, lines[i] ?? "");
          if (i < lines.length - 1 && pause > 0) await delay(pause);
        }
      }
    }
  } finally {
    for (const id of targets) {
      const p = progress.value[id];
      if (!p || p.status === "failed") continue;
      p.status = stopRequested.value && p.sent < p.total ? "stopped" : "done";
    }
    running.value = false;
  }
}

function stop() {
  stopRequested.value = true;
}
</script>

<template>
  <section class="batch">
    <header class="panel-header">
      <Icon name="terminal" :size="15" class="dim" />
      <span class="panel-title">批量执行</span>
      <div class="spacer" />
      <span class="faint batch__hint">向多个已打开连接发送相同命令</span>
    </header>

    <div class="batch__body">
      <label class="batch__label">命令（每行一条，空行和 # 行跳过）</label>
      <textarea
        v-model="commandText"
        class="mono batch__commands"
        rows="6"
        spellcheck="false"
        placeholder="cd /var/www&#10;git pull"
        @keydown.ctrl.enter="run"
      />

      <div class="batch__row">
        <span class="batch__label">目标连接（仅已打开）</span>
        <div class="spacer" />
        <button class="btn btn--sm btn--ghost" @click="selectAll">全选</button>
        <button class="btn btn--sm btn--ghost" @click="clearSelection">清空</button>
      </div>

      <div class="batch__sessions">
        <label v-for="session in selectableSessions" :key="session.id" class="batch__session">
          <input
            type="checkbox"
            :checked="selectedIds.has(session.id)"
            @change="toggleSession(session.id)"
          />
          <span class="truncate batch__name">{{ session.title }}</span>
          <span class="faint mono truncate batch__addr">{{ session.username }}@{{ session.address }}</span>
          <span class="chip" :class="statusClass(session.id)">{{ statusLabel(session.id) }}</span>
        </label>
        <div v-if="selectableSessions.length === 0" class="empty">
          <Icon name="server" :size="18" />
          <p>暂无已打开的连接</p>
        </div>
      </div>

      <div class="batch__options">
        <label class="checkbox">
          <input v-model="mode" type="radio" value="parallel" /> 并发发送
        </label>
        <label class="checkbox">
          <input v-model="mode" type="radio" value="sequential" /> 逐连接顺序
        </label>
        <label class="checkbox">
          间隔 <input v-model.number="interval" type="number" min="0" max="5000" /> ms
        </label>
        <label class="checkbox">
          <input v-model="recordHistory" type="checkbox" /> 记录历史
        </label>
      </div>

      <div class="batch__actions">
        <button class="btn btn--primary btn--sm" :disabled="!canRun" @click="run">
          <Icon name="play" :size="13" /> 执行
        </button>
        <button class="btn btn--sm" :disabled="!running" @click="stop">停止</button>
        <button class="btn btn--sm btn--ghost" :disabled="running" @click="clear">清空</button>
        <div class="spacer" />
        <span class="faint">{{ commands.length }} 条命令 · 已选 {{ selectedIds.size }} 个连接</span>
      </div>

      <p class="faint batch__note">状态仅表示“已发送”，执行结果请查看各连接的终端输出。</p>
    </div>
  </section>
</template>

<style scoped>
.batch {
  flex: 1;
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
  background: var(--bg);
}

.spacer {
  flex: 1;
}

.batch__hint {
  font-size: 11px;
  white-space: nowrap;
}

.batch__body {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 12px;
  display: flex;
  flex-direction: column;
  gap: 9px;
}

.batch__label {
  font-size: 11.5px;
  color: var(--text-dim);
}

.batch__commands {
  width: 100%;
  font-size: 12px;
  line-height: 1.5;
  resize: vertical;
}

.batch__row {
  display: flex;
  align-items: center;
  gap: 6px;
}

.batch__sessions {
  display: flex;
  flex-direction: column;
  gap: 2px;
  max-height: 220px;
  overflow-y: auto;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  padding: 4px;
  background: var(--bg-elevated);
}

.batch__session {
  display: flex;
  align-items: center;
  gap: 7px;
  padding: 5px 6px;
  border-radius: var(--radius-sm);
  font-size: 12px;
  cursor: pointer;
}

.batch__session:hover {
  background: var(--panel);
}

.batch__session input {
  accent-color: var(--accent);
  padding: 0;
}

.batch__name {
  min-width: 0;
  flex: 1;
}

.batch__addr {
  font-size: 10.5px;
  max-width: 130px;
}

.batch__options {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
  font-size: 11.5px;
  color: var(--text-dim);
}

.batch__options input[type="number"] {
  width: 62px;
  padding: 3px 5px;
}

.batch__actions {
  display: flex;
  align-items: center;
  gap: 7px;
  font-size: 11px;
}

.batch__note {
  margin: 0;
  font-size: 10.5px;
  line-height: 1.5;
}
</style>
