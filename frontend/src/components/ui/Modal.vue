<script setup lang="ts">
import { onBeforeUnmount, onMounted, watch } from "vue";

const props = withDefaults(
  defineProps<{
    open: boolean;
    title?: string;
    subtitle?: string;
    width?: string;
    closeOnBackdrop?: boolean;
    /** 追加到 .modal__body 的类名，用于去掉默认内边距/滚动（例如设置页的分栏布局）。 */
    bodyClass?: string;
  }>(),
  { title: "", subtitle: "", width: "560px", closeOnBackdrop: true, bodyClass: "" },
);

const emit = defineEmits<{ close: [] }>();

function onKeydown(e: KeyboardEvent) {
  if (e.key === "Escape" && props.open) {
    e.stopPropagation();
    emit("close");
  }
}

function onBackdrop() {
  if (props.closeOnBackdrop) emit("close");
}

watch(
  () => props.open,
  (open) => {
    document.body.style.overflow = open ? "hidden" : "";
  },
);

onMounted(() => window.addEventListener("keydown", onKeydown));
onBeforeUnmount(() => {
  window.removeEventListener("keydown", onKeydown);
  document.body.style.overflow = "";
});
</script>

<template>
  <Teleport to="body">
    <Transition name="modal">
      <div v-if="props.open" class="modal-root" @mousedown.self="onBackdrop">
        <div class="modal" :style="{ width: props.width }" role="dialog" aria-modal="true">
          <header class="modal__head">
            <div class="modal__titles">
              <h2 class="modal__title">{{ props.title }}</h2>
              <p v-if="props.subtitle" class="modal__subtitle">{{ props.subtitle }}</p>
            </div>
            <button class="icon-btn" title="关闭" @click="emit('close')">
              <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round">
                <path d="M6 6l12 12M18 6L6 18" />
              </svg>
            </button>
          </header>
          <div class="modal__body" :class="props.bodyClass">
            <slot />
          </div>
          <footer v-if="$slots.footer" class="modal__foot">
            <slot name="footer" />
          </footer>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.modal-root {
  position: fixed;
  inset: 0;
  z-index: 1000;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 28px;
  background: rgba(11, 15, 20, 0.5);
  backdrop-filter: blur(2px);
}

.modal {
  display: flex;
  flex-direction: column;
  max-width: 100%;
  max-height: calc(100vh - 56px);
  background: var(--panel);
  border: 1px solid var(--border);
  border-radius: var(--radius-lg);
  box-shadow: var(--shadow-lg);
  overflow: hidden;
}

.modal__head {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  padding: 16px 18px 12px;
  border-bottom: 1px solid var(--border);
}

.modal__titles {
  flex: 1;
  min-width: 0;
}

.modal__title {
  margin: 0;
  font-size: 15px;
  font-weight: 600;
}

.modal__subtitle {
  margin: 3px 0 0;
  font-size: 12px;
  color: var(--text-dim);
}

.modal__body {
  padding: 16px 18px;
  overflow: auto;
}

.modal__foot {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 8px;
  padding: 12px 18px 16px;
  border-top: 1px solid var(--border);
  background: var(--panel);
}

.modal-enter-active,
.modal-leave-active {
  transition: opacity 0.16s ease;
}

.modal-enter-active .modal,
.modal-leave-active .modal {
  transition: transform 0.16s ease;
}

.modal-enter-from,
.modal-leave-to {
  opacity: 0;
}

.modal-enter-from .modal,
.modal-leave-to .modal {
  transform: translateY(-8px) scale(0.99);
}
</style>
