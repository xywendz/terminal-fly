<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";

import { api, toAppError } from "../api/client";
import type { HistoryEntry, HistoryStats } from "../api/types";
import { confirmAction } from "../stores/confirm";
import { useToastStore } from "../stores/toast";
import { formatClock, formatDateTime } from "../utils/format";
import Icon from "./ui/Icon.vue";

const props = defineProps<{ hasSession: boolean; active: boolean }>();
const emit = defineEmits<{ send: [command: string, execute: boolean] }>();

const toast = useToastStore();

/** 每页条数。历史动辄上千条，一次性全拉会让首屏明显卡顿。 */
const PAGE_SIZE = 100;

const items = ref<HistoryEntry[]>([]);
const stats = ref<HistoryStats>({ total: 0, today: 0, hosts: 0 });
const keyword = ref("");
const loading = ref(false);
const loadingMore = ref(false);
const hasMore = ref(false);
/** 匹配关键字后的全量条数，用于"已加载 x / y"提示。 */
const matchTotal = ref(0);

const bodyEl = ref<HTMLElement | null>(null);
const sentinelEl = ref<HTMLElement | null>(null);

/**
 * 用于丢弃过期响应。
 *
 * 快速连打关键字时，先发的请求可能后到，把新结果覆盖成旧数据。
 * 每次重置加载都递增该值，回调里比对不上就直接丢弃。
 */
let generation = 0;

async function reload() {
  const gen = ++generation;
  loading.value = true;
  try {
    const [page, s] = await Promise.all([
      api.listHistoryPage(keyword.value.trim(), 0, PAGE_SIZE),
      api.historyStats(),
    ]);
    if (gen !== generation) return;
    items.value = page.items;
    hasMore.value = page.has_more;
    matchTotal.value = page.total;
    stats.value = s;
  } catch (err) {
    if (gen !== generation) return;
    toast.error(toAppError(err).message);
  } finally {
    if (gen === generation) {
      loading.value = false;
      scheduleAutoFill();
    }
  }
}

async function loadMore() {
  if (loading.value || loadingMore.value || !hasMore.value) return;
  const gen = generation;
  loadingMore.value = true;
  try {
    const page = await api.listHistoryPage(
      keyword.value.trim(),
      items.value.length,
      PAGE_SIZE,
    );
    if (gen !== generation) return;
    // 后端按 offset 切片，理论上不会重复；仍按 id 去重，
    // 防止加载途中有人删改历史导致的错位。
    const seen = new Set(items.value.map((i: HistoryEntry) => i.id));
    items.value = items.value.concat(
      (page.items as HistoryEntry[]).filter((i: HistoryEntry) => !seen.has(i.id)),
    );
    hasMore.value = page.has_more;
    matchTotal.value = page.total;
  } catch (err) {
    if (gen !== generation) return;
    toast.error(toAppError(err).message);
  } finally {
    if (gen === generation) {
      loadingMore.value = false;
      scheduleAutoFill();
    }
  }
}

/** 内容不足一屏时继续加载，直到撑满或没有更多。 */
function scheduleAutoFill() {
  requestAnimationFrame(() => {
    const el = bodyEl.value;
    if (!el || !hasMore.value) return;
    // 只有当内容已经超出容器高度时才继续加载，否则等待用户滚动。
    // +80 是底部提示文案的高度，避免误判。
    if (el.scrollHeight > el.clientHeight + 80) return;
    void loadMore();
  });
}

/** 滚动加载：哨兵进入视口（提前 200px）时取下一页。 */
let observer: IntersectionObserver | null = null;

function bindObserver() {
  const el = bodyEl.value;
  const target = sentinelEl.value;
  observer?.disconnect();
  observer = null;
  if (!el || !target) return;
  observer = new IntersectionObserver(
    (entries) => {
      if (entries.some((e) => e.isIntersecting)) void loadMore();
    },
    { root: el, rootMargin: "0px 0px 200px 0px", threshold: 0 },
  );
  observer.observe(target);
}

// 模板里 ref 的赋值时机受 v-for / v-if 影响：首次挂载时哨兵可能还没渲染出来，
// 只依赖 onMounted 绑定会静默失败（表现为"滚到底没反应"）。
// 因此改为 watch 两个 ref，任何一个到位就（重新）绑定。
watch([bodyEl, sentinelEl], bindObserver, { flush: "post" });

onMounted(() => {
  void reload();
  // 兜底：若 ref 在第一帧就已就绪，watch 可能因 flush:post 提前丢过一次，
  // 这里再绑一次，代价可忽略。
  bindObserver();
});
onBeforeUnmount(() => {
  generation++;
  observer?.disconnect();
  observer = null;
  window.clearTimeout(searchTimer);
});

watch(
  () => props.active,
  (active) => {
    if (active) void reload();
  },
);

let searchTimer = 0;
watch(keyword, () => {
  window.clearTimeout(searchTimer);
  searchTimer = window.setTimeout(() => {
    bodyEl.value?.scrollTo({ top: 0 });
    void reload();
  }, 180);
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
    matchTotal.value = Math.max(0, matchTotal.value - 1);
    // 删掉一条后已加载数量少一条，下一页的 offset 自动前移，无需特殊处理；
    // 但如果因此空出新的一屏，补一页进去避免留白。
    scheduleAutoFill();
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
    // 清空后让进行中的请求失效，避免刚清完又被旧响应填回数据。
    generation++;
    items.value = [];
    hasMore.value = false;
    matchTotal.value = 0;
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
      <span class="chip" :title="`今日 ${stats.today} 条`">{{ stats.total }}</span>
      <div class="hist__search">
        <Icon name="search" :size="13" />
        <input v-model="keyword" placeholder="搜索命令或主机" spellcheck="false" />
      </div>
      <button class="icon-btn" title="刷新历史" :disabled="loading" @click="reload">
        <Icon name="refresh" :size="13" />
      </button>
      <button class="icon-btn icon-btn--danger" title="清空历史" :disabled="stats.total === 0" @click="clearAll">
        <Icon name="trash" :size="13" />
      </button>
    </header>

    <div ref="bodyEl" class="hist__body">
      <div v-if="items.length === 0 && !loading" class="empty">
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

      <!-- 滚动加载哨兵：进入视口即取下一页。 -->
      <div ref="sentinelEl" class="hist__sentinel" aria-hidden="true"></div>

      <div v-if="loadingMore" class="hist__more">
        <span class="hist__spinner" />
        正在加载更多…
      </div>
      <div v-else-if="hasMore" class="hist__more">向下滚动加载更多</div>
      <div v-else-if="items.length > 0" class="hist__more">
        已经到底了 · 共 {{ matchTotal }} 条
      </div>
    </div>
  </section>
</template>

<style scoped>
.hist {
  flex: 1;
  display: flex;
  flex-direction: column;
  min-width: 0;
  /* 默认的 min-height:auto 会让面板被历史内容撑高，主区域随之溢出，
     内部的 overflow-y:auto 就永远没有滚动条。 */
  min-height: 0;
  background: var(--bg);
}

/* 面板现在常驻在较窄的右栏，头部收紧，次要统计收进 title。 */
.hist .panel-header {
  gap: 6px;
  padding: 9px 10px;
}

.hist .panel-header .icon-btn:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}

.hist__search {
  display: flex;
  align-items: center;
  gap: 6px;
  flex: 1;
  min-width: 60px;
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
  width: 100%;
  min-width: 0;
  font-size: 12px;
}

.hist__search input:focus {
  box-shadow: none;
}

.hist__body {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 6px 8px 12px;
}

/* 哨兵本身不占视觉空间，只用来触发 IntersectionObserver。 */
.hist__sentinel {
  height: 1px;
}

.hist__more {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 7px;
  padding: 16px 0 6px;
  font-size: 11px;
  color: var(--text-faint);
}

.hist__spinner {
  width: 12px;
  height: 12px;
  border: 1.5px solid var(--border-strong, var(--border));
  border-top-color: var(--accent);
  border-radius: 50%;
  animation: hist-spin 0.7s linear infinite;
}

@keyframes hist-spin {
  to {
    transform: rotate(360deg);
  }
}

@media (prefers-reduced-motion: reduce) {
  .hist__spinner {
    animation-duration: 2.4s;
  }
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
  gap: 6px;
  padding: 5px 6px;
  border-radius: var(--radius-sm);
  font-size: 12.5px;
}

.hrow:hover {
  background: var(--panel);
  box-shadow: var(--shadow-sm);
}

.hrow__time {
  width: 62px;
  flex-shrink: 0;
  font-size: 10.5px;
  color: var(--text-faint);
}

.hrow__host {
  max-width: 70px;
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
  width: 20px;
  height: 20px;
}
</style>
