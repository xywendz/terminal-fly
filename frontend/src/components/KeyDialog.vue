<script setup lang="ts">
import { ref, watch } from "vue";

import { api, toAppError } from "../api/client";
import type { KeyMeta, KeyType } from "../api/types";
import { confirmAction } from "../stores/confirm";
import { useToastStore } from "../stores/toast";
import { formatRelative } from "../utils/format";
import Icon from "./ui/Icon.vue";
import Modal from "./ui/Modal.vue";

const props = defineProps<{ open: boolean; keys: KeyMeta[] }>();
const emit = defineEmits<{ close: []; changed: [] }>();

const toast = useToastStore();
const mode = ref<"list" | "generate" | "import">("list");
const busy = ref(false);
const error = ref("");

const name = ref("");
const type = ref<KeyType>("ed25519");
const comment = ref("");
const passphrase = ref("");
const privateKey = ref("");
const fileInput = ref<HTMLInputElement | null>(null);
const revealKey = ref<{ id: string; text: string } | null>(null);
const renameOpen = ref(false);
const renameTarget = ref<KeyMeta | null>(null);
const renameName = ref("");
const renameBusy = ref(false);

watch(
  () => props.open,
  (open) => {
    if (!open) return;
    mode.value = "list";
    error.value = "";
    renameOpen.value = false;
    revealKey.value = null;
    resetForm();
  },
);

function resetForm() {
  name.value = "";
  type.value = "ed25519";
  comment.value = "";
  passphrase.value = "";
  privateKey.value = "";
}

async function generate() {
  error.value = "";
  busy.value = true;
  try {
    await api.generateKey({
      name: name.value.trim(),
      type: type.value,
      comment: comment.value.trim(),
      passphrase: passphrase.value,
      private_key: "",
    });
    toast.success("密钥已生成");
    resetForm();
    mode.value = "list";
    emit("changed");
  } catch (err) {
    error.value = toAppError(err).message;
  } finally {
    busy.value = false;
  }
}

async function importKey() {
  error.value = "";
  busy.value = true;
  try {
    await api.importKey({
      name: name.value.trim(),
      type: type.value,
      comment: comment.value.trim(),
      passphrase: passphrase.value,
      private_key: privateKey.value,
    });
    toast.success("密钥已导入");
    resetForm();
    mode.value = "list";
    emit("changed");
  } catch (err) {
    error.value = toAppError(err).message;
  } finally {
    busy.value = false;
  }
}

function pickFile() {
  fileInput.value?.click();
}

async function onFilePicked(event: Event) {
  const input = event.target as HTMLInputElement;
  const file = input.files?.[0];
  if (!file) return;
  try {
    privateKey.value = await file.text();
    if (!name.value) name.value = file.name.replace(/\.[^.]+$/, "");
    error.value = "";
  } catch (err) {
    error.value = `读取文件失败：${String(err)}`;
  } finally {
    input.value = "";
  }
}

async function copyPublic(key: KeyMeta) {
  try {
    await navigator.clipboard.writeText(key.public_key);
    toast.success("公钥已复制到剪贴板");
  } catch {
    toast.error("复制失败，请手动选择文本");
  }
}

async function showPrivate(key: KeyMeta) {
  const ok = await confirmAction({
    title: "显示私钥明文",
    message: "私钥将完整显示在屏幕上，请确认当前环境安全。",
    confirmText: "显示",
    danger: true,
  });
  if (!ok) return;
  try {
    const material = await api.exportKey(key.id, true);
    revealKey.value = { id: key.id, text: material.private_key ?? "" };
  } catch (err) {
    toast.error(toAppError(err).message);
  }
}

/** 与目录/分组重命名保持一致：用 Modal 而不是浏览器 prompt。 */
function openRename(key: KeyMeta) {
  renameTarget.value = key;
  renameName.value = key.name;
  renameOpen.value = true;
}

async function submitRename() {
  const key = renameTarget.value;
  const next = renameName.value.trim();
  if (!key || !next || next === key.name || renameBusy.value) return;
  renameBusy.value = true;
  try {
    await api.renameKey(key.id, next);
    renameOpen.value = false;
    toast.success("密钥已重命名");
    emit("changed");
  } catch (err) {
    toast.error(toAppError(err).message);
  } finally {
    renameBusy.value = false;
  }
}

async function remove(key: KeyMeta) {
  let hosts: string[] = [];
  try {
    hosts = await api.keyHosts(key.id);
  } catch {
    /* 查询失败时按普通删除走，后端仍会拦截被引用的密钥 */
  }
  const forced = hosts.length > 0;
  const ok = await confirmAction({
    title: forced ? "强制删除密钥" : "删除密钥",
    message: forced
      ? `密钥「${key.name}」仍被 ${hosts.length} 台主机引用：${hosts.join("、")}`
      : `确定删除密钥「${key.name}」吗？`,
    detail: forced
      ? "强制删除会清除这些主机的密钥引用，之后需重新配置认证方式；私钥与 passphrase 会一并清除，不可恢复。"
      : "私钥与 passphrase 会一并从本地凭证库清除，此操作不可恢复。",
    confirmText: forced ? "强制删除" : "删除",
    danger: true,
  });
  if (!ok) return;
  try {
    await api.deleteKey(key.id, forced);
    toast.success(
      forced ? `密钥已删除，${hosts.length} 台主机的引用已清除` : "密钥已删除",
    );
    emit("changed");
  } catch (err) {
    toast.error(toAppError(err).message);
  }
}
</script>

<template>
  <Modal :open="props.open" title="密钥管理" subtitle="私钥加密保存在本地凭证库，配置文件只记录元数据" width="640px" @close="emit('close')">
    <div class="keymgr">
      <div v-if="mode === 'list'" class="keymgr__toolbar">
        <button class="btn btn--primary btn--sm" @click="mode = 'generate'">
          <Icon name="plus" :size="13" /> 生成密钥
        </button>
        <button class="btn btn--sm" @click="mode = 'import'">
          <Icon name="upload" :size="13" /> 导入私钥
        </button>
        <div class="spacer" />
        <span class="faint">{{ props.keys.length }} 个密钥</span>
      </div>

      <div v-else class="keymgr__form">
        <div class="field-row">
          <div class="field">
            <label>名称 *</label>
            <input v-model="name" placeholder="例如：work-laptop" spellcheck="false" />
          </div>
          <div class="field">
            <label>类型</label>
            <select v-model="type">
              <option value="ed25519">ED25519（推荐）</option>
              <option value="rsa-2048">RSA 2048</option>
              <option value="rsa-4096">RSA 4096</option>
              <option value="ecdsa-p256">ECDSA P-256</option>
            </select>
          </div>
        </div>

        <div class="field">
          <label>注释</label>
          <input v-model="comment" placeholder="写入公钥末尾的备注，例如 user@host" spellcheck="false" />
        </div>

        <div class="field">
          <label>Passphrase</label>
          <input v-model="passphrase" type="password" placeholder="可选，用于加密私钥" autocomplete="new-password" />
        </div>

        <div v-if="mode === 'import'" class="field">
          <label>私钥内容 *</label>
          <textarea
            v-model="privateKey"
            rows="6"
            placeholder="粘贴 OpenSSH / PEM 格式私钥，或从文件读取"
            spellcheck="false"
            class="mono"
          />
          <div class="keymgr__file">
            <button class="btn btn--sm" type="button" @click="pickFile">
              <Icon name="file" :size="13" /> 从文件读取
            </button>
            <input ref="fileInput" type="file" hidden accept=".pem,.key,.txt,*" @change="onFilePicked" />
          </div>
        </div>

        <p v-if="error" class="keymgr__error">{{ error }}</p>

        <div class="keymgr__form-actions">
          <button class="btn btn--sm" @click="mode = 'list'">返回</button>
          <div class="spacer" />
          <button
            v-if="mode === 'generate'"
            class="btn btn--primary btn--sm"
            :disabled="busy || !name.trim()"
            @click="generate"
          >
            {{ busy ? "生成中…" : "生成" }}
          </button>
          <button
            v-else
            class="btn btn--primary btn--sm"
            :disabled="busy || !name.trim() || !privateKey.trim()"
            @click="importKey"
          >
            {{ busy ? "导入中…" : "导入" }}
          </button>
        </div>
      </div>

      <div v-if="mode === 'list'" class="keymgr__list">
        <div v-if="props.keys.length === 0" class="empty">
          <Icon name="key" :size="22" />
          <p>还没有密钥<br />生成一个新密钥，或导入已有的私钥</p>
        </div>

        <div v-for="key in props.keys" :key="key.id" class="keyrow">
          <div class="keyrow__icon">
            <Icon name="key" :size="15" />
          </div>
          <div class="keyrow__main">
            <div class="keyrow__title">
              <strong>{{ key.name }}</strong>
              <span class="chip">{{ key.type }}</span>
              <span v-if="key.has_passphrase" class="chip chip--accent">已加密</span>
              <span v-if="key.source === 'imported'" class="chip">导入</span>
            </div>
            <div class="keyrow__fp mono truncate">{{ key.fingerprint }}</div>
            <div class="keyrow__meta faint">{{ formatRelative(key.created_at) }}</div>
          </div>
          <div class="keyrow__actions">
            <button class="icon-btn" title="复制公钥" @click="copyPublic(key)">
              <Icon name="copy" :size="14" />
            </button>
            <button class="icon-btn" title="显示私钥" @click="showPrivate(key)">
              <Icon name="file" :size="14" />
            </button>
            <button class="icon-btn" title="重命名" @click="openRename(key)">
              <Icon name="edit" :size="14" />
            </button>
            <button class="icon-btn icon-btn--danger" title="删除" @click="remove(key)">
              <Icon name="trash" :size="14" />
            </button>
          </div>
        </div>
      </div>

      <div v-if="revealKey" class="keymgr__reveal">
        <div class="keymgr__reveal-head">
          <span>私钥明文</span>
          <button class="icon-btn" title="关闭" @click="revealKey = null">
            <Icon name="x" :size="13" />
          </button>
        </div>
        <pre class="mono">{{ revealKey.text }}</pre>
      </div>
    </div>
  </Modal>

  <Modal
    :open="renameOpen"
    title="重命名密钥"
    :subtitle="`原名称：${renameTarget?.name ?? ''}`"
    width="400px"
    @close="renameOpen = false"
  >
    <div class="field">
      <label>新名称 *</label>
      <input
        v-model="renameName"
        placeholder="例如：work-laptop"
        spellcheck="false"
        @keyup.enter="submitRename"
      />
    </div>
    <template #footer>
      <button class="btn" @click="renameOpen = false">取消</button>
      <button
        class="btn btn--primary"
        :disabled="renameBusy || !renameName.trim() || renameName.trim() === renameTarget?.name"
        @click="submitRename"
      >
        {{ renameBusy ? "保存中…" : "确定" }}
      </button>
    </template>
  </Modal>
</template>

<style scoped>
.keymgr {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.keymgr__toolbar {
  display: flex;
  align-items: center;
  gap: 8px;
}

.spacer {
  flex: 1;
}

.keymgr__form {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 14px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--panel-2);
}

.keymgr__form-actions {
  display: flex;
  align-items: center;
  gap: 8px;
}

.keymgr__file {
  display: flex;
  gap: 8px;
}

.keymgr__error {
  margin: 0;
  padding: 8px 10px;
  border-radius: var(--radius-sm);
  background: var(--danger-soft);
  color: var(--danger);
  font-size: 12px;
}

.keymgr__list {
  display: flex;
  flex-direction: column;
  gap: 6px;
  max-height: 340px;
  overflow-y: auto;
}

.keyrow {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 9px 11px;
  border-radius: var(--radius-sm);
  border: 1px solid var(--border);
  background: var(--panel);
}

.keyrow__icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  border-radius: 7px;
  background: var(--accent-soft);
  color: var(--accent);
  flex-shrink: 0;
}

.keyrow__main {
  flex: 1;
  min-width: 0;
}

.keyrow__title {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12.5px;
}

.keyrow__fp {
  font-size: 11px;
  color: var(--text-faint);
}

.keyrow__meta {
  font-size: 11px;
}

.keyrow__actions {
  display: flex;
  gap: 1px;
}

.keyrow__actions .icon-btn {
  width: 24px;
  height: 24px;
}

.keymgr__reveal {
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  overflow: hidden;
}

.keymgr__reveal-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 7px 10px;
  background: var(--panel-2);
  font-size: 12px;
  font-weight: 500;
}

.keymgr__reveal pre {
  margin: 0;
  padding: 10px;
  max-height: 220px;
  overflow: auto;
  font-size: 11px;
  line-height: 1.5;
  user-select: text;
  white-space: pre-wrap;
  word-break: break-all;
}
</style>
