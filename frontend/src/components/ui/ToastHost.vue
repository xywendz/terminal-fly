<script setup lang="ts">
import { useToastStore } from "../../stores/toast";

const toast = useToastStore();

const icons: Record<string, string> = {
  info: "M12 4a8 8 0 100 16 8 8 0 000-16zM12 11v5M12 7.8h.01",
  success: "M12 4a8 8 0 100 16 8 8 0 000-16zM8.5 12.2l2.4 2.4 4.6-4.8",
  warning: "M12 4l8.5 15H3.5zM12 9.5v4M12 16.5h.01",
  error: "M12 4a8 8 0 100 16 8 8 0 000-16zM9 9l6 6M15 9l-6 6",
};
</script>

<template>
  <div class="toast-host">
    <TransitionGroup name="toast">
      <div v-for="item in toast.items" :key="item.id" class="toast" :class="`toast--${item.level}`">
        <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round">
          <path :d="icons[item.level] ?? icons.info" />
        </svg>
        <span class="toast__text">{{ item.message }}</span>
        <button class="toast__close" title="关闭" @click="toast.dismiss(item.id)">
          <svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round">
            <path d="M6 6l12 12M18 6L6 18" />
          </svg>
        </button>
      </div>
    </TransitionGroup>
  </div>
</template>

<style scoped>
.toast-host {
  position: fixed;
  right: 18px;
  bottom: 44px;
  z-index: 2000;
  display: flex;
  flex-direction: column;
  gap: 8px;
  pointer-events: none;
}

.toast {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  min-width: 240px;
  max-width: 380px;
  padding: 10px 12px;
  border-radius: var(--radius);
  background: var(--panel);
  border: 1px solid var(--border);
  box-shadow: var(--shadow-md);
  font-size: 12.5px;
  line-height: 1.5;
  pointer-events: auto;
}

.toast__text {
  flex: 1;
  word-break: break-word;
  user-select: text;
}

.toast__close {
  color: var(--text-faint);
  display: inline-flex;
  padding: 1px;
}

.toast__close:hover {
  color: var(--text);
}

.toast--info {
  border-left: 3px solid var(--accent);
  color: var(--text);
}

.toast--info svg {
  color: var(--accent);
}

.toast--success {
  border-left: 3px solid var(--success);
}

.toast--success svg {
  color: var(--success);
}

.toast--warning {
  border-left: 3px solid var(--warning);
}

.toast--warning svg {
  color: var(--warning);
}

.toast--error {
  border-left: 3px solid var(--danger);
}

.toast--error svg {
  color: var(--danger);
}

.toast-enter-active,
.toast-leave-active {
  transition: all 0.18s ease;
}

.toast-enter-from,
.toast-leave-to {
  opacity: 0;
  transform: translateX(16px);
}
</style>
