<script setup lang="ts">
import Modal from "./Modal.vue";
import { confirmState, settleConfirm } from "../../stores/confirm";
</script>

<template>
  <Modal
    :open="confirmState.open"
    :title="confirmState.title"
    width="440px"
    @close="settleConfirm(false)"
  >
    <p v-if="confirmState.message" class="confirm__message">{{ confirmState.message }}</p>
    <p v-if="confirmState.detail" class="confirm__detail">{{ confirmState.detail }}</p>
    <template #footer>
      <button class="btn" @click="settleConfirm(false)">{{ confirmState.cancelText }}</button>
      <button
        class="btn"
        :class="confirmState.danger ? 'btn--danger' : 'btn--primary'"
        @click="settleConfirm(true)"
      >
        {{ confirmState.confirmText }}
      </button>
    </template>
  </Modal>
</template>

<style scoped>
.confirm__message {
  margin: 0;
  font-size: 13px;
  line-height: 1.6;
}

.confirm__detail {
  margin: 10px 0 0;
  padding: 9px 11px;
  border-radius: var(--radius-sm);
  background: var(--panel-2);
  font-size: 12px;
  color: var(--text-dim);
  line-height: 1.55;
  white-space: pre-wrap;
  word-break: break-word;
  user-select: text;
}
</style>
