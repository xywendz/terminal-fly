<script setup lang="ts">
// 单个终端面板：xterm.js 实例 + 与后端的字节流双向绑定。
//
// 输入输出都走 base64 字节流而不是字符串，原因见 api/client.ts 的 WriteSession 注释：
// 终端数据可能是任意字节，且多字节 UTF-8 会在网络分块处被截断。
import { FitAddon } from "@xterm/addon-fit";
import { WebLinksAddon } from "@xterm/addon-web-links";
import { Terminal } from "@xterm/xterm";
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";

import { api } from "../api/client";
import type { Preferences, SessionInfo } from "../api/types";
import { trackShellCommand, trackTerminalOutput } from "../runtime/sessionCwd";
import { onTerminalData } from "../runtime/terminalBus";
import { AltScreenDetector } from "../utils/altScreen";
import { textToB64 } from "../utils/base64";
import { CommandTracker } from "../utils/commandTracker";
import { TerminalHighlighter } from "../utils/terminalHighlighter";
import Icon from "./ui/Icon.vue";

const props = defineProps<{
  session: SessionInfo;
  active: boolean;
  preferences: Preferences | null;
}>();

const host = ref<HTMLDivElement | null>(null);
const disconnected = ref(props.session.status === "closed");
const exitReason = ref(props.session.exit_reason || "");

let term: Terminal | null = null;
let fitAddon: FitAddon | null = null;
let resizeObserver: ResizeObserver | null = null;
let unsubscribe: (() => void) | null = null;
let tracker: CommandTracker | null = null;
let highlighter: TerminalHighlighter | null = null;
let altScreen: AltScreenDetector | null = null;
let inAltScreen = false;
let fitTimer = 0;

const fontSize = computed(() => props.preferences?.font_size ?? 14);
const fontFamily = computed(
  () => props.preferences?.font_family ?? "Cascadia Mono, Consolas, monospace",
);

/** 终端主题固定为深色：终端内容以 ANSI 深色为默认，浅色底会破坏对比度。 */
const terminalTheme = {
  background: "#0d1117",
  foreground: "#d7e0ea",
  cursor: "#2dd4bf",
  cursorAccent: "#0d1117",
  selectionBackground: "rgba(45, 212, 191, 0.28)",
  black: "#161b22",
  red: "#ff7b72",
  green: "#3fb950",
  yellow: "#d29922",
  blue: "#58a6ff",
  magenta: "#bc8cff",
  cyan: "#39c5cf",
  white: "#b1bac4",
  brightBlack: "#6e7681",
  brightRed: "#ffa198",
  brightGreen: "#56d364",
  brightYellow: "#e3b341",
  brightBlue: "#79c0ff",
  brightMagenta: "#d2a8ff",
  brightCyan: "#56d4dd",
  brightWhite: "#f0f6fc",
};

/** 从系统剪贴板读取文本并粘贴到终端（右键 / Ctrl+V 共用）。 */
async function pasteFromClipboard() {
  try {
    const text = await navigator.clipboard.readText();
    if (text) term?.paste(text);
  } catch {
    /* 剪贴板权限被拒绝时忽略 */
  }
}

function buildTerminal() {
  const prefs = props.preferences;
  term = new Terminal({
    fontFamily: fontFamily.value,
    fontSize: fontSize.value,
    lineHeight: prefs?.line_height ?? 1.2,
    cursorStyle: (prefs?.cursor_style as "block" | "bar" | "underline") ?? "block",
    cursorBlink: true,
    scrollback: prefs?.scrollback ?? 5000,
    allowTransparency: true,
    convertEol: false,
    macOptionIsMeta: true,
    theme: terminalTheme,
  });

  fitAddon = new FitAddon();
  term.loadAddon(fitAddon);
  term.loadAddon(new WebLinksAddon());

  if (host.value) {
    term.open(host.value);
  }

  term.onData((data) => {
    void api.writeSession(props.session.id, textToB64(data)).catch(() => {
      // 会话已关闭时后端会拒绝写入，这里静默即可，避免打断用户。
    });
    const committed = tracker?.feed(data);
    if (committed) {
      // 传输面板的"连接当前目录"依赖 cd 记录，与历史采集开关无关。
      trackShellCommand(props.session.id, committed);
      if (props.preferences?.capture_history) {
        void api
          .recordCommand({
            session_id: props.session.id,
            command: committed,
            source: "terminal",
          })
          .catch(() => undefined);
      }
    }
  });

  term.onResize(({ cols, rows }) => {
    void api.resizeSession(props.session.id, cols, rows).catch(() => undefined);
  });

  term.onSelectionChange(() => {
    if (!props.preferences?.copy_on_select) return;
    const selection = term?.getSelection();
    if (selection) void navigator.clipboard.writeText(selection).catch(() => undefined);
  });

  // Ctrl+V：从系统剪贴板粘贴，而不是把 ^V 当控制字符发给远端。
  // 浏览器仍可能同时派发原生 paste 事件，捕获阶段拦掉，避免粘贴两次。
  let ctrlVPending = false;
  term.attachCustomKeyEventHandler((event) => {
    if (
      event.type === "keydown" &&
      event.ctrlKey &&
      !event.altKey &&
      !event.metaKey &&
      event.key.toLowerCase() === "v"
    ) {
      event.preventDefault();
      ctrlVPending = true;
      // 若浏览器没有派发 paste 事件，也别让标志残留影响后续粘贴。
      window.setTimeout(() => { ctrlVPending = false; }, 0);
      void pasteFromClipboard();
      return false;
    }
    return true;
  });
  host.value?.addEventListener(
    "paste",
    (event) => {
      if (!ctrlVPending) return;
      ctrlVPending = false;
      event.preventDefault();
      event.stopPropagation();
    },
    true,
  );

  // 右键：有选中内容时复制，否则粘贴。
  host.value?.addEventListener("contextmenu", async (event) => {
    event.preventDefault();
    const selection = term?.getSelection();
    if (selection) {
      await navigator.clipboard.writeText(selection).catch(() => undefined);
      term?.clearSelection();
      return;
    }
    void pasteFromClipboard();
  });

  tracker = new CommandTracker();
  highlighter = new TerminalHighlighter();
  altScreen = new AltScreenDetector();
  unsubscribe = onTerminalData(props.session.id, (bytes) => {
    // less / vim 等全屏程序期间暂停采集；退出时清掉残留按键，
    // 否则 q、/ 之类的字符会拼到下一条 shell 命令前面。
    const screenEvent = altScreen?.feed(bytes) ?? 0;
    if (screenEvent === 1) {
      inAltScreen = true;
      tracker?.suspend();
      highlighter?.reset();
    } else if (screenEvent === -1) {
      inAltScreen = false;
      tracker?.resume();
      highlighter?.reset();
    }
    // 密码提示出现在输出里时，让 CommandTracker 跳过紧随其后的输入行。
    tracker?.observeOutput(bytes);
    trackTerminalOutput(props.session.id, bytes);
    // 历史/目录跟踪都用原始字节；只有写屏数据做词法着色。
    const rendered = highlighter?.transform(bytes, !inAltScreen) ?? bytes;
    term?.write(rendered);
  });

  nextTick(() => {
    fit();
    if (props.active) term?.focus();
  });
}

function fit() {
  if (!fitAddon || !term) return;
  const { clientWidth, clientHeight } = host.value ?? { clientWidth: 0, clientHeight: 0 };
  if (clientWidth < 20 || clientHeight < 20) return;
  try {
    fitAddon.fit();
  } catch {
    /* 容器尚未完成布局时 fit 会抛错，忽略即可 */
  }
}

function scheduleFit() {
  window.clearTimeout(fitTimer);
  fitTimer = window.setTimeout(fit, 40);
}

/** 把命令写入终端。execute=true 时补回车直接执行。 */
function sendCommand(command: string, execute: boolean) {
  const payload = execute ? `${command}\r` : command;
  if (execute) trackShellCommand(props.session.id, command);
  void api.writeSession(props.session.id, textToB64(payload)).catch(() => undefined);
  term?.focus();
}

function focus() {
  term?.focus();
}

defineExpose({ sendCommand, focus, fit });

onMounted(() => {
  buildTerminal();
  resizeObserver = new ResizeObserver(scheduleFit);
  if (host.value) resizeObserver.observe(host.value);
});

watch(
  () => props.active,
  (active) => {
    if (!active) return;
    nextTick(() => {
      fit();
      term?.focus();
    });
  },
);

watch(
  () => props.session.status,
  (status) => {
    if (status === "closed") {
      disconnected.value = true;
      exitReason.value = props.session.exit_reason || "";
    }
  },
);

watch(
  () => [fontSize.value, fontFamily.value, props.preferences?.line_height, props.preferences?.scrollback],
  () => {
    if (!term) return;
    term.options.fontSize = fontSize.value;
    term.options.fontFamily = fontFamily.value;
    term.options.lineHeight = props.preferences?.line_height ?? 1.2;
    term.options.scrollback = props.preferences?.scrollback ?? 5000;
    scheduleFit();
  },
);

onBeforeUnmount(() => {
  window.clearTimeout(fitTimer);
  unsubscribe?.();
  resizeObserver?.disconnect();
  term?.dispose();
  term = null;
});
</script>

<template>
  <!-- 可见性由外层分屏槽位控制：分屏只改槽位坐标，这里始终保留实例。 -->
  <div class="pane">
    <div ref="host" class="pane__terminal" />
    <div v-if="disconnected" class="pane__overlay">
      <div class="pane__overlay-card">
        <Icon name="power" :size="22" />
        <div>
          <p class="pane__overlay-title">会话已断开</p>
          <p class="pane__overlay-sub">{{ exitReason || "远程连接已关闭" }}</p>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.pane {
  position: absolute;
  inset: 0;
  background: #0d1117;
}

.pane__terminal {
  position: absolute;
  inset: 0;
  padding: 6px 4px 4px 10px;
}

.pane__terminal :deep(.xterm) {
  height: 100%;
}

.pane__terminal :deep(.xterm-viewport) {
  background: transparent !important;
}

.pane__overlay {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: flex-end;
  justify-content: center;
  padding-bottom: 24px;
  background: linear-gradient(to top, rgba(13, 17, 23, 0.92), rgba(13, 17, 23, 0));
  pointer-events: none;
}

.pane__overlay-card {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 16px;
  border-radius: var(--radius);
  background: rgba(30, 36, 44, 0.96);
  border: 1px solid #2b323c;
  color: #e8edf4;
  box-shadow: var(--shadow-md);
}

.pane__overlay-card svg {
  color: #f97066;
}

.pane__overlay-title {
  margin: 0;
  font-size: 12.5px;
  font-weight: 600;
}

.pane__overlay-sub {
  margin: 1px 0 0;
  font-size: 11.5px;
  color: #9aa6b5;
}
</style>
