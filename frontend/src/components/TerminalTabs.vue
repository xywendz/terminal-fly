<script setup lang="ts">
import { computed, ref } from "vue";

import type { Preferences, SessionInfo } from "../api/types";
import ConnectLogPane from "./ConnectLogPane.vue";
import TerminalPane from "./TerminalPane.vue";
import Icon from "./ui/Icon.vue";
import { isConnecting, isFailed } from "../runtime/connectLog";

const props = defineProps<{
  sessions: SessionInfo[];
  activeId: string;
  preferences: Preferences | null;
}>();

const emit = defineEmits<{
  activate: [id: string];
  close: [id: string];
  create: [];
  retry: [hostId: string];
}>();

const panes = ref<Record<string, InstanceType<typeof TerminalPane>>>({});

const activeSession = computed(
  () => props.sessions.find((s) => s.id === props.activeId) ?? null,
);

function setPane(id: string, el: unknown) {
  if (el) panes.value[id] = el as InstanceType<typeof TerminalPane>;
}

/** 向当前活动终端写入命令（收藏面板/历史面板调用）。 */
function sendCommand(command: string, execute: boolean) {
  const pane = panes.value[props.activeId];
  pane?.sendCommand(command, execute);
}

/** 面板切换回终端时重新适配尺寸（display:none 期间无法测量容器）。 */
function fitActive() {
  panes.value[props.activeId]?.fit();
}

/**
 * 让所有已挂载的终端重新适配尺寸。
 *
 * 侧边栏调宽/折叠后，隐藏标签页的容器尺寸也变了；只 fit 当前活动页的话，
 * 切回去时那一页仍停留在旧列数上。
 */
function fitAll() {
  for (const pane of Object.values(panes.value)) pane?.fit();
}

defineExpose({ sendCommand, fitActive, fitAll });
</script>

<template>
  <section class="term-area">
    <div class="tabbar">
      <div class="tabbar__tabs">
        <button
          v-for="session in props.sessions"
          :key="session.id"
          class="tab"
          :class="{ 'tab--active': session.id === props.activeId }"
          :title="`${session.username}@${session.address}`"
          @click="emit('activate', session.id)"
          @mousedown.middle.prevent="emit('close', session.id)"
        >
          <span
            class="tab__dot"
            :class="{
              'tab__dot--live': session.status === 'active',
              'tab__dot--dead': session.status === 'closed' || session.status === 'error',
              'tab__dot--connecting': session.status === 'connecting',
            }"
          />
          <span class="tab__title truncate">{{ session.title }}</span>
          <span class="tab__close" @click.stop="emit('close', session.id)">
            <Icon name="x" :size="12" :stroke="2.2" />
          </span>
        </button>
        <button class="tab tab--add" title="新建连接" @click="emit('create')">
          <Icon name="plus" :size="14" />
        </button>
      </div>

      <div v-if="activeSession" class="tabbar__meta">
        <span class="mono truncate">{{ activeSession.username }}@{{ activeSession.address }}</span>
        <span v-if="activeSession.transferring" class="chip chip--accent">
          <Icon name="upload" :size="11" />
          传输中
        </span>
      </div>
    </div>

    <div class="term-area__body">
      <template v-for="session in props.sessions" :key="session.id">
        <!-- 连接中 / 连接失败：显示连接日志占位面板，成功后切换为终端。 -->
        <ConnectLogPane
          v-if="isConnecting(session.id) || isFailed(session.id)"
          v-show="session.id === props.activeId"
          :session="session"
          @retry="(hostId) => emit('retry', hostId)"
          @close="(id) => emit('close', id)"
        />
        <TerminalPane
          v-else
          :ref="(el) => setPane(session.id, el)"
          :session="session"
          :active="session.id === props.activeId"
          :preferences="props.preferences"
        />
      </template>
      <div v-if="props.sessions.length === 0" class="term-area__empty">
        <div class="term-area__empty-inner">
          <div class="term-area__logo">
            <Icon name="terminal" :size="30" :stroke="1.5" />
          </div>
          <h2>还没有打开的终端</h2>
          <p>从左侧双击主机开始连接，或用 <kbd>Ctrl</kbd> + <kbd>K</kbd> 快速搜索。</p>
        </div>
      </div>
    </div>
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

.tabbar {
  display: flex;
  align-items: center;
  gap: 8px;
  height: 38px;
  padding: 0 8px;
  background: var(--bg-elevated);
  border-bottom: 1px solid var(--border);
  flex-shrink: 0;
}

.tabbar__tabs {
  display: flex;
  align-items: center;
  gap: 3px;
  overflow-x: auto;
  scrollbar-width: none;
  flex: 1;
  min-width: 0;
}

.tabbar__tabs::-webkit-scrollbar {
  display: none;
}

.tab {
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
  transition: background 0.12s ease, color 0.12s ease;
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

.tab--add {
  padding: 0 8px;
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

.tabbar__meta {
  display: flex;
  align-items: center;
  gap: 8px;
  max-width: 320px;
  font-size: 11.5px;
  color: var(--text-faint);
  flex-shrink: 0;
}

.term-area__body {
  position: relative;
  flex: 1;
  min-height: 0;
}

.term-area__empty {
  position: absolute;
  inset: 0;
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
