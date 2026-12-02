<script setup lang="ts">
// 连接日志面板：SSH 建链期间的占位标签页。
// 后端 session:log 事件由 App.vue 转发到 connectLog，本组件按会话 ID 读取。
import { computed, nextTick, ref, watch } from "vue";

import type { SessionInfo } from "../api/types";
import {
  getConnectLog,
  isConnecting,
  isFailed,
} from "../runtime/connectLog";
import Icon from "./ui/Icon.vue";

const props = defineProps<{ session: SessionInfo }>();
const emit = defineEmits<{ retry: [hostId: string]; close: [id: string] }>();

const listEl = ref<HTMLElement | null>(null);
const entries = computed(() => getConnectLog(props.session.id));
const running = computed(() => isConnecting(props.session.id));
const failed = computed(() => isFailed(props.session.id));

watch(
  () => entries.value.length,
  () => {
    nextTick(() => {
      listEl.value?.scrollTo({ top: listEl.value.scrollHeight });
    });
  },
  { immediate: true },
);

function levelLabel(level: string): string {
  switch (level) {
    case "success":
      return "OK";
    case "error":
      return "ERR";
    default:
      return "..";
  }
}
</script>

<template>
  <section class="connlog" :class="{ 'connlog--failed': failed }">
    <div ref="listEl" class="connlog__list mono">
      <div v-if="entries.length === 0 && running" class="connlog__line">
        <span class="connlog__time faint">--:--:--</span>
        <span class="connlog__level connlog__level--info">..</span>
        <span class="faint">正在准备连接…</span>
      </div>
      <div v-for="(entry, index) in entries" :key="index" class="connlog__line">
        <span class="connlog__time faint">{{ entry.time }}</span>
        <span
          class="connlog__level"
          :class="`connlog__level--${entry.level}`"
        >{{ levelLabel(entry.level) }}</span>
        <span :class="{ 'connlog__error-text': entry.level === 'error' }">{{ entry.message }}</span>
      </div>
    </div>

    <div class="connlog__footer">
      <template v-if="running">
        <span class="connlog__spinner" />
        <span class="faint">正在连接 {{ props.session.title }}（{{ props.session.username }}@{{ props.session.address }}）…</span>
      </template>
      <template v-else-if="failed">
        <Icon name="alert" :size="14" class="connlog__fail-icon" />
        <span class="connlog__fail-text truncate">
          连接失败：{{ props.session.exit_reason || "请查看上方日志" }}
        </span>
        <div class="spacer" />
        <button class="btn btn--sm" @click="emit('retry', props.session.host_id)">
          <Icon name="refresh" :size="13" /> 重试
        </button>
        <button class="btn btn--sm btn--danger" @click="emit('close', props.session.id)">
          <Icon name="x" :size="13" /> 关闭
        </button>
      </template>
    </div>
  </section>
</template>

<style scoped>
.connlog {
  position: absolute;
  inset: 0;
  display: flex;
  flex-direction: column;
  background: #0d1117;
}

.connlog__list {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 10px 14px;
  font-size: 12px;
  line-height: 1.7;
}

.connlog__line {
  display: flex;
  align-items: baseline;
  gap: 9px;
  white-space: pre-wrap;
  word-break: break-all;
  color: #b1bac4;
}

.connlog__time {
  flex-shrink: 0;
  font-size: 11px;
}

.connlog__level {
  flex-shrink: 0;
  width: 26px;
  text-align: center;
  font-size: 10.5px;
  border-radius: 3px;
  padding: 0 3px;
}

.connlog__level--info {
  color: #6e7681;
}

.connlog__level--success {
  color: #3fb950;
}

.connlog__level--error {
  color: #ff7b72;
}

.connlog__error-text {
  color: #ff9d96;
}

.connlog__footer {
  flex-shrink: 0;
  display: flex;
  align-items: center;
  gap: 9px;
  padding: 9px 14px;
  border-top: 1px solid #21262d;
  background: rgba(22, 27, 34, 0.9);
  font-size: 12px;
  color: #9aa6b5;
}

.connlog__spinner {
  width: 12px;
  height: 12px;
  flex-shrink: 0;
  border-radius: 50%;
  border: 2px solid rgba(45, 212, 191, 0.25);
  border-top-color: #2dd4bf;
  animation: connlog-spin 0.8s linear infinite;
}

@keyframes connlog-spin {
  to {
    transform: rotate(360deg);
  }
}

.connlog__fail-icon {
  color: #ff7b72;
  flex-shrink: 0;
}

.connlog__fail-text {
  color: #ff9d96;
}

.spacer {
  flex: 1;
}
</style>
