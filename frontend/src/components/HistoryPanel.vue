<script setup lang="ts">
import { computed, onMounted, ref, watch } from "vue";

import { api, toAppError } from "../api/client";
import type { HistoryEntry, HistoryStats } from "../api/types";
import { confirmAction } from "../stores/confirm";
import { useToastStore } from "../stores/toast";
import { formatClock, formatDateTime } from "../utils/format";
import Icon from "./ui/Icon.vue";

const props = defineProps<{ hasSession: boolean; active: boolean }>();
const emit = defineEmits<{ send: [command: string, execute: boolean] }>();

const toast = useToastStore();
const items = ref<HistoryEntry[]>([]);
const stats = ref<HistoryStats>({ total: 0, today: 0, hosts: 0 });
const keyword = ref("");
const loading = ref(false);

async function reload() {
  loading.value = true;
  try {
    const [list, s] = await Promise.all([
      api.listHistory(keyword.value.trim(), 500),
      api.historyStats(),
    ]);
    items.value = list;
    stats.value = s;
  } catch (err) {
    toast.error(toAppError(err).message);
  } finally {
    loading.value = false;
  }
}

onMounted(reload);
watch(() => props.active, (active) => active && reload());

let searchTimer = 0;
watch(keyword, () => {
  window.clearTimeout(searchTimer);
  searchTimer = window.setTimeout(reload, 180);
});

/** 按日期分组，便于快速定位"今天做了什么"。 */
const grouped = computed(() => {
  const map = new Map<string, HistoryEntry[]>();
  for (const item of items.value) {
    const date = new Date(item.at);
    const key = Number.isNaN(date.getTime())
      ? "未知时间"
      : `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
    const list = map.get(key) ?? [];
    list.push(item);
    map.set(key, list);
  }
  return Array.from(map.entries());
});

function pad(n: number): string {
  return n < 10 ? `0${n}` : String(n);
}

function dayLabel(key: string): string {
  const today = new Date();
  const todayKey = `${today.getFullYear()}-${pad(today.getMonth() + 1)}-${pad(today.getDate())}`;
  const yesterday = new Date(today.getTime() - 86_400_000);
  const yesterdayKey = `${yesterday.getFullYear()}-${pad(yesterday.getMonth() + 1)}-${pad(yesterday.getDate())}`;
  if (key === todayKey) return "今天";
  if (key === yesterdayKey) return "昨天";
  return key;
}

function send(command: string, execute: boolean) {
  if (!props.hasSession) {
    toast.warning("请先打开一个终端会话");
    return;
  }
  emit("send", command, execute);
}

async function copy(command: string) {
  try {
    await navigator.clipboard.writeText(command);
    toast.success("已复制");
  } catch {
    toast.error("复制失败");
  }
}

async function favorite(entry: HistoryEntry) {
  try {
    await api.saveCommand({
      id: "",
      name: entry.command.length > 28 ? `${entry.command.slice(0, 28)}…` : entry.command,
      command: entry.command,
      description: entry.host_name ? `来自 ${entry.host_name}` : "",
      folder_id: "",
      host_id: "",
      tags: [],
    });
    toast.success("已加入收藏");
  } catch (err) {
    toast.error(toAppError(err).message);
  }
}

async function remove(entry: HistoryEntry) {
  try {
    await api.deleteHistory(entry.id);
    items.value = items.value.filter((i) => i.id !== entry.id);
    stats.value.total = Math.max(0, stats.value.total - 1);
  } catch (err) {
    toast.error(toAppError(err).message);
  }
}

async function clearAll() {
  const ok = await confirmAction({
    title: "清空命令历史",
    message: "确定删除全部命令历史吗？",
    detail: "收藏的命令不受影响。",
    danger: true,
    confirmText: "清空",
  });
  if (!ok) return;
  try {
    await api.clearHistory();
    items.value = [];
    stats.value = { total: 0, today: 0, hosts: 0 };
    toast.success("历史已清空");
  } catch (err) {
    toast.error(toAppError(err).message);
  }
}
</script>

<template>
  <section class="hist">
    <header class="panel-header">
      <Icon name="history" :size="15" class="dim" />
      <span class="panel-title">命令历史</span>
      <span class="chip">{{ stats.total }}</span>
      <span class="chip">今日 {{ stats.today }}</span>
      <div class="spacer" />
      <div class="hist__search">
        <Icon name="search" :size="13" />
        <input v-model="keyword" placeholder="搜索命令或主机" spellcheck="false" />
      </div>
      <button class="btn btn--sm" :disabled="loading" @click="reload">
        <Icon name="refresh" :size="13" /> 刷新
      </button>
      <button class="btn btn--sm btn--danger" :disabled="stats.total === 0" @click="clearAll">
        <Icon name="trash" :size="13" /> 清空
      </button>
    </header>

    <div class="hist__body">
      <div v-if="items.length === 0" class="empty">
        <Icon name="history" :size="20" />
        <p v-if="keyword">没有匹配「{{ keyword }}」的历史</p>
        <p v-else>还没有命令历史<br />在终端里执行的命令会自动记录</p>
      </div>

      <template v-for="[day, entries] in grouped" :key="day">
        <div class="hist__day">
          <span>{{ dayLabel(day) }}</span>
          <span class="faint">{{ entries.length }} 条</span>
        </div>
        <div
          v-for="entry in entries"
          :key="entry.id"
          class="hrow"
          @dblclick="send(entry.command, false)"
        >
          <span class="hrow__time mono" :title="formatDateTime(entry.at)">{{ formatClock(entry.at) }}</span>
          <span v-if="entry.host_name" class="chip hrow__host">{{ entry.host_name }}</span>
          <code class="hrow__cmd truncate">{{ entry.command }}</code>
          <div class="hrow__actions">
            <button class="icon-btn" title="插入到终端" @click="send(entry.command, false)">
              <Icon name="arrow-left" :size="13" />
            </button>
            <button class="icon-btn" title="执行" @click="send(entry.command, true)">
              <Icon name="play" :size="13" />
            </button>
            <button class="icon-btn" title="收藏" @click="favorite(entry)">
              <Icon name="star" :size="13" />
            </button>
            <button class="icon-btn" title="复制" @click="copy(entry.command)">
              <Icon name="copy" :size="13" />
            </button>
            <button class="icon-btn icon-btn--danger" title="删除" @click="remove(entry)">
              <Icon name="trash" :size="13" />
            </button>
          </div>
        </div>
      </template>
    </div>
  </section>
</template>

<style scoped>
.hist {
  flex: 1;
  display: flex;
  flex-direction: column;
  min-width: 0;
  background: var(--bg);
}

.spacer {
  flex: 1;
}

.hist__search {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 0 8px;
  height: 28px;
  border-radius: var(--radius-sm);
  background: var(--panel-2);
  border: 1px solid var(--border);
  color: var(--text-faint);
}

.hist__search input {
  border: none;
  background: none;
  padding: 0;
  width: 190px;
  font-size: 12px;
}

.hist__search input:focus {
  box-shadow: none;
}

.hist__body {
  flex: 1;
  overflow-y: auto;
  padding: 10px 14px 20px;
}

.hist__day {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 12px 4px 6px;
  font-size: 11px;
  font-weight: 600;
  letter-spacing: 0.04em;
  color: var(--text-faint);
  text-transform: uppercase;
}

.hrow {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 6px 10px;
  border-radius: var(--radius-sm);
  font-size: 12.5px;
}

.hrow:hover {
  background: var(--panel);
  box-shadow: var(--shadow-sm);
}

.hrow__time {
  width: 78px;
  flex-shrink: 0;
  font-size: 11px;
  color: var(--text-faint);
}

.hrow__host {
  max-width: 110px;
  overflow: hidden;
  text-overflow: ellipsis;
}

.hrow__cmd {
  flex: 1;
  min-width: 0;
  font-family: var(--font-mono);
  font-size: 12px;
  color: var(--text);
}

.hrow__actions {
  display: flex;
  gap: 1px;
  opacity: 0;
  transition: opacity 0.1s ease;
}

.hrow:hover .hrow__actions {
  opacity: 1;
}

.hrow__actions .icon-btn {
  width: 23px;
  height: 23px;
}
</style>
