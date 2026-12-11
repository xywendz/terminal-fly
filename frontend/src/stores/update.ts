/**
 * 应用内更新的前端状态机。
 *
 * 更新全程跑在后端 goroutine 里（检查 → 下载 → 校验 → 替换 → 重启），
 * 这里只做两件事：把 Wails 更新器的事件翻译成一个阶段值，供底部进度条
 * 渲染；以及在用户点击时请求后端开始流程。因此关掉设置页、切换视图都
 * 不会影响进度——状态属于这个 store，而不是某个对话框。
 */
import { defineStore } from "pinia";
import { computed, ref } from "vue";

import { EVENTS, onEvent, requestUpdateCheck } from "../api/client";

export type UpdatePhase =
  | "idle"
  | "checking"
  | "available"
  | "downloading"
  | "verifying"
  | "installing"
  | "ready"
  | "uptodate"
  | "error";

/** wails:updater:update-available 的 payload（Release）。 */
interface ReleasePayload {
  version?: string;
  notes?: string;
  artifact?: { filename?: string; size?: number };
}

/** wails:updater:download-progress 的 payload（Progress）。 */
interface ProgressPayload {
  written?: number;
  total?: number;
  rate?: number;
}

/** wails:updater:error 的 payload（ErrorInfo）。 */
interface ErrorPayload {
  stage?: string;
  message?: string;
}

/** 订阅只建立一次：App 根组件挂载时调用。 */
let wired = false;
let hideTimer: ReturnType<typeof setTimeout> | undefined;

const ACTIVE: UpdatePhase[] = ["checking", "downloading", "verifying", "installing", "ready"];

export const useUpdateStore = defineStore("update", () => {
  const phase = ref<UpdatePhase>("idle");
  /** 待安装/正在安装的版本号。 */
  const version = ref("");
  const percent = ref(0);
  const written = ref(0);
  const total = ref(0);
  const rate = ref(0);
  const message = ref("");
  /**
   * 用户主动发起（点按钮、托盘菜单）的流程。
   * 后台静默检查不动界面：启动 10 秒后的例行检查不该在底部闪一下。
   */
  const armed = ref(false);

  const visible = computed(() => phase.value !== "idle");
  const busy = computed(() => ACTIVE.includes(phase.value));
  const progress = computed(() => (percent.value > 0 ? Math.min(100, percent.value) : 0));

  function clearTimer() {
    if (hideTimer) {
      clearTimeout(hideTimer);
      hideTimer = undefined;
    }
  }

  function resetNumbers() {
    percent.value = 0;
    written.value = 0;
    total.value = 0;
    rate.value = 0;
  }

  /** 用户点「更新 / 立即更新 / 重试」：后端会一路跑到自动重启。 */
  function start() {
    if (busy.value) return;
    clearTimer();
    armed.value = true;
    message.value = "";
    resetNumbers();
    phase.value = "checking";
    requestUpdateCheck();
  }

  /** 关闭进度条。进行中不允许关：否则用户会以为下载停了。 */
  function dismiss() {
    if (busy.value) return;
    clearTimer();
    phase.value = "idle";
  }

  function init() {
    if (wired) return;
    wired = true;

    onEvent<void>(EVENTS.updateStarted, () => {
      clearTimer();
      armed.value = true;
      message.value = "";
      version.value = "";
      resetNumbers();
      phase.value = "checking";
    });

    onEvent<ReleasePayload>(EVENTS.updateAvailable, (release) => {
      version.value = release?.version ?? "";
      // 用户点过「更新」时后端紧接着就开始下载（download-started 会覆盖这里）；
      // 后台检查发现的版本则停在这里，等用户点「立即更新」。
      phase.value = "available";
    });

    onEvent<void>(EVENTS.updateNone, () => {
      if (!armed.value) return; // 后台检查的"已是最新"保持静默
      phase.value = "uptodate";
      clearTimer();
      hideTimer = setTimeout(() => {
        if (phase.value === "uptodate") phase.value = "idle";
      }, 4000);
    });

    onEvent<ReleasePayload>(EVENTS.updateDownloadStarted, (release) => {
      if (release?.version) version.value = release.version;
      resetNumbers();
      if (release?.artifact?.size) total.value = release.artifact.size;
      phase.value = "downloading";
    });

    onEvent<ProgressPayload>(EVENTS.updateProgress, (payload) => {
      if (!payload) return;
      written.value = payload.written ?? 0;
      total.value = payload.total ?? 0;
      rate.value = payload.rate ?? 0;
      percent.value = total.value > 0 ? (written.value / total.value) * 100 : 0;
    });

    onEvent<void>(EVENTS.updateDownloadComplete, () => {
      percent.value = 100;
      phase.value = "verifying";
    });

    onEvent<void>(EVENTS.updateVerifying, () => {
      phase.value = "verifying";
    });

    onEvent<void>(EVENTS.updateInstalling, () => {
      phase.value = "installing";
    });

    onEvent<void>(EVENTS.updateReady, () => {
      percent.value = 100;
      phase.value = "ready";
    });

    onEvent<ErrorPayload>(EVENTS.updateError, (info) => {
      armed.value = true;
      phase.value = "error";
      message.value = info?.message?.trim() || "更新失败";
    });

    // 替换二进制失败不会走更新器的错误事件，由后端单独补报。
    onEvent<string>(EVENTS.updateFailed, (reason) => {
      if (phase.value === "error") return; // 已有更具体的错误信息，别覆盖
      phase.value = "error";
      message.value = typeof reason === "string" && reason.trim() ? reason : "更新失败";
    });
  }

  return {
    phase,
    version,
    percent,
    written,
    total,
    rate,
    message,
    visible,
    busy,
    progress,
    init,
    start,
    dismiss,
  };
});
