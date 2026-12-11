<script setup lang="ts">
/**
 * 设置页「关于」里的更新进度面板。
 *
 * 进度只在这里显示：主窗口不放全局进度条。更新本身由后端 goroutine 推进，
 * 所以关掉设置页、把窗口收进托盘都不会暂停——重新打开设置页仍能接着看。
 */
import { computed } from "vue";

import { useUpdateStore } from "../stores/update";
import { formatBytes, formatSpeed } from "../utils/format";
import Icon from "./ui/Icon.vue";

const props = withDefaults(defineProps<{ currentVersion?: string }>(), { currentVersion: "" });

const update = useUpdateStore();

const icon = computed(() => {
  switch (update.phase) {
    case "checking":
      return "refresh";
    case "available":
    case "downloading":
      return "download";
    case "verifying":
    case "installing":
      return "shield";
    case "ready":
    case "uptodate":
      return "check";
    case "error":
      return "alert";
    default:
      return "info";
  }
});

const tone = computed(() => {
  if (update.phase === "error") return "var(--danger)";
  if (update.phase === "ready" || update.phase === "uptodate") return "var(--success)";
  return "var(--accent)";
});

const showTrack = computed(() =>
  ["downloading", "verifying", "installing", "ready"].includes(update.phase),
);

const showDismiss = computed(() => update.visible && !update.busy);

const canStart = computed(() => update.phase === "idle" || update.phase === "available" || update.phase === "error");

const startLabel = computed(() => {
  if (update.phase === "idle") return "检查更新";
  if (update.phase === "available") return "立即更新";
  return "重试";
});

const percentText = computed(() => `${Math.floor(update.percent)}%`);
</script>

<template>
  <div class="update-panel" :class="[`update-panel--${update.phase}`]" :style="{ '--tone': tone }" role="status" aria-live="polite">
    <div class="update-panel__row">
      <span class="update-panel__icon">
        <Icon :name="icon" :size="14" :stroke="2" />
      </span>

      <span class="update-panel__text" :title="update.phase === 'error' ? update.message : undefined">
        <template v-if="update.phase === 'idle'">
          检查更新 · 下载完成后自动替换并重启
        </template>
        <template v-else-if="update.phase === 'checking'">
          正在检查更新…
        </template>
        <template v-else-if="update.phase === 'available'">
          发现新版本 <strong>v{{ update.version || "—" }}</strong>
        </template>
        <template v-else-if="update.phase === 'downloading'">
          正在下载 <strong>v{{ update.version || "—" }}</strong>
          <template v-if="update.percent > 0"> · {{ percentText }}</template>
          <span v-if="update.rate > 0" class="faint"> · {{ formatSpeed(update.rate) }}</span>
        </template>
        <template v-else-if="update.phase === 'verifying'">
          正在校验安装包…
        </template>
        <template v-else-if="update.phase === 'installing'">
          正在准备安装…
        </template>
        <template v-else-if="update.phase === 'ready'">
          更新已就绪，应用即将自动重启…
        </template>
        <template v-else-if="update.phase === 'uptodate'">
          已是最新版本<template v-if="props.currentVersion"> <span class="faint">v{{ props.currentVersion }}</span></template>
        </template>
        <template v-else-if="update.phase === 'error'">
          更新失败：<span class="update-panel__error">{{ update.message }}</span>
        </template>
      </span>

      <button v-if="canStart" class="btn btn--sm" :class="{ 'btn--primary': update.phase !== 'error' }" :disabled="update.busy" @click="update.start()">
        {{ startLabel }}
      </button>
      <button v-if="showDismiss" class="icon-btn update-panel__close" title="隐藏" @click="update.dismiss()">
        <Icon name="x" :size="12" />
      </button>
    </div>

    <div v-if="showTrack" class="update-panel__track" aria-hidden="true">
      <span class="update-panel__fill" :style="{ width: `${update.progress}%` }" />
    </div>

    <div v-if="update.phase === 'downloading'" class="update-panel__foot faint">
      <span v-if="update.total > 0">
        {{ formatBytes(update.written) }} / {{ formatBytes(update.total) }}
      </span>
      <span class="update-panel__hint">关闭设置页不会暂停更新</span>
    </div>
  </div>
</template>

<style scoped>
.update-panel {
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  background: var(--panel-2);
  padding: 9px 10px;
  font-size: 12px;
  color: var(--text-dim);
}

.update-panel__row {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.update-panel__icon {
  display: inline-flex;
  color: var(--tone);
  flex-shrink: 0;
}

.update-panel--checking .update-panel__icon {
  animation: update-pulse 1.4s ease-in-out infinite;
}

@keyframes update-pulse {
  0%,
  100% {
    opacity: 0.45;
  }
  50% {
    opacity: 1;
  }
}

.update-panel__text {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}

.update-panel__text strong {
  color: var(--text);
  font-weight: 600;
}

.update-panel__error {
  color: var(--danger);
}

.update-panel__close {
  width: 22px;
  height: 22px;
  flex-shrink: 0;
}

.update-panel__track {
  height: 5px;
  margin-top: 9px;
  border-radius: 999px;
  background: var(--accent-soft);
  overflow: hidden;
}

.update-panel__fill {
  display: block;
  height: 100%;
  border-radius: 999px;
  background: var(--tone);
  transition: width 0.2s linear;
}

.update-panel__foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-top: 6px;
  font-family: var(--font-mono);
  font-size: 10.5px;
}

.update-panel__hint {
  font-family: var(--font-ui);
}
</style>
