<script setup lang="ts">
// 侧边栏里的一行连接。
//
// 分组内的连接和顶层连接只差缩进/悬浮底色，其余（色点、地址、连接数、
// 悬浮操作）完全一致，所以抽成组件，避免 Sidebar 里复制两份标记。
import { computed } from "vue";
import type { Host } from "../../api/types";
import { formatRelative, hasRealTime } from "../../utils/format";
import Icon from "./Icon.vue";

const props = defineProps<{
  host: Host;
  /** 该主机当前活跃的会话数；大于 0 时显示徽标。 */
  connected: number;
  selected: boolean;
  /** 位于分组卡片内：缩进、引导线由父级负责，这里只换悬浮底色。 */
  inGroup?: boolean;
  /** 跳板链路提示（如「经 bastion」）；空串表示直连。 */
  jump?: string;
}>();

const emit = defineEmits<{
  connect: [host: Host];
  edit: [host: Host];
  remove: [host: Host];
  select: [host: Host];
  dragstart: [event: DragEvent, host: Host];
  dragend: [];
}>();

const isWSL = computed(() => props.host.kind === "wsl");

/** WSL 主机副标题：<user>@<distro> 或 <distro>；SSH 保持 user@address。 */
const subtitle = computed(() => {
  if (isWSL.value) {
    const user = props.host.wsl_user?.trim() ?? "";
    return user ? `${user}@${props.host.wsl_distro}` : props.host.wsl_distro ?? "wsl";
  }
  return `${props.host.username}@${props.host.address}`;
});

const tooltip = computed(() => {
  if (isWSL.value) {
    const user = props.host.wsl_user?.trim() || "默认";
    const dir = props.host.wsl_dir?.trim() || "~";
    return `WSL · ${props.host.wsl_distro} · 用户 ${user} · 目录 ${dir} · 拖拽可移入分组，拖到空白处移到最外层`;
  }
  return `${props.host.username}@${props.host.address}:${props.host.port}${
    props.jump ? ` · ${props.jump}` : ""
  } · 拖拽可移入分组，拖到空白处移到最外层`;
});
</script>

<template>
  <div
    class="host"
    :class="{ 'host--selected': props.selected, 'host--in-group': props.inGroup }"
    :title="tooltip"
    draggable="true"
    @click="emit('select', props.host)"
    @dblclick="emit('connect', props.host)"
    @dragstart="emit('dragstart', $event, props.host)"
    @dragend="emit('dragend')"
  >
    <span class="host__dot" :style="{ background: props.host.color || 'var(--text-faint)' }" />
    <div class="host__main">
      <div class="host__name">
        <span class="truncate">{{ props.host.name }}</span>
        <span v-if="isWSL" class="host__tag">WSL</span>
        <Icon v-else-if="props.jump" name="link" :size="11" class="host__jump" />
      </div>
      <div class="host__addr truncate">
        {{ subtitle }}
        <span v-if="hasRealTime(props.host.last_used_at)" class="faint">· {{ formatRelative(props.host.last_used_at) }}</span>
      </div>
    </div>
    <span v-if="props.connected > 0" class="host__badge">{{ props.connected }}</span>
    <div class="host__actions">
      <button class="icon-btn" title="连接" @click.stop="emit('connect', props.host)">
        <Icon name="play" :size="13" />
      </button>
      <button class="icon-btn" title="编辑" @click.stop="emit('edit', props.host)">
        <Icon name="edit" :size="13" />
      </button>
      <button
        class="icon-btn icon-btn--danger"
        title="删除"
        @click.stop="emit('remove', props.host)"
      >
        <Icon name="trash" :size="13" />
      </button>
    </div>
  </div>
</template>

<style scoped>
.host {
  /* 悬浮底色由父级决定：分组卡片内用 panel-3，根层级用 panel-2。 */
  --row-hover: var(--panel-2);
  position: relative;
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 5px 8px;
  border-radius: var(--radius-sm);
  cursor: grab;
  user-select: none;
  transition: background 0.1s ease;
}

.host:active {
  cursor: grabbing;
}

.host--in-group {
  --row-hover: var(--panel-3);
  /* 缩进让出分组卡片里的树形引导线。 */
  padding-left: 20px;
}

.host:hover {
  background: var(--row-hover);
}

.host--selected {
  background: var(--accent-soft);
}

.host__dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  flex-shrink: 0;
}

.host__main {
  flex: 1;
  min-width: 0;
  line-height: 1.3;
}

.host__name {
  font-size: 12.5px;
  font-weight: 500;
  display: flex;
  align-items: center;
  gap: 4px;
  min-width: 0;
}

/* 跳板标记：只用颜色区分不够，图标本身已表达"经跳板"，颜色只是弱化。 */
.host__jump {
  color: var(--text-faint);
  flex: none;
}

/* WSL 徽标与跳板图标位置互斥，统一放在名称右侧。 */
.host__tag {
  flex: none;
  padding: 0 4px;
  border-radius: 4px;
  background: var(--panel-3);
  color: var(--text-dim);
  font-size: 9px;
  font-weight: 600;
  line-height: 14px;
  letter-spacing: 0.02em;
}

.host__addr {
  font-size: 10.5px;
  color: var(--text-faint);
  font-family: var(--font-mono);
}

/* 连接数用 success 而非主题色：它是“正在运行”的状态，不是品牌强调。 */
.host__badge {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 16px;
  height: 16px;
  padding: 0 4px;
  border-radius: 999px;
  background: var(--success-soft);
  color: var(--success);
  font-size: 10px;
  font-weight: 700;
}

.host__actions {
  display: none;
  align-items: center;
  gap: 1px;
  position: absolute;
  right: 4px;
  padding-left: 12px;
  background: linear-gradient(to right, transparent, var(--row-hover) 30%);
  border-radius: var(--radius-sm);
}

.host:hover .host__actions {
  display: flex;
}

.host:hover .host__badge {
  display: none;
}

.host__actions .icon-btn {
  width: 22px;
  height: 22px;
}
</style>
