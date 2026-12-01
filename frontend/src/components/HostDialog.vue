<script setup lang="ts">
import { computed, ref, watch } from "vue";

import { api, toAppError } from "../api/client";
import type { AuthMethod, Host, HostDraft, KeyMeta, TestHostResult } from "../api/types";
import Icon from "./ui/Icon.vue";
import Modal from "./ui/Modal.vue";

const props = defineProps<{
  open: boolean;
  host: Host | null;
  keys: KeyMeta[];
  groups: string[];
}>();

const emit = defineEmits<{
  close: [];
  saved: [host: Host];
  deleted: [host: Host];
  manageKeys: [];
}>();

/**
 * 删除按钮只回传已保存的原始记录。
 *
 * form 现在是 HostDraft，缺少服务端维护的 has_password / created_at 等字段，
 * 直接 emit 会破坏父组件的 Host 类型契约。
 */
function requestDelete() {
  if (props.host) emit("deleted", props.host);
}

const COLORS = ["#2dd4bf", "#60a5fa", "#a78bfa", "#f472b6", "#fbbf24", "#4ade80", "#94a3b8"];

const form = ref<HostDraft>(blankDraft());
// 凭证状态只读展示，来自已保存的主机配置，不随表单提交。
const hasSavedPassword = ref(false);
const keyHasPassphrase = ref(false);
const password = ref("");
const passphrase = ref("");
const passwordDirty = ref(false);
const passphraseDirty = ref(false);
const saving = ref(false);
const testing = ref(false);
const testResult = ref<TestHostResult | null>(null);
const error = ref("");

const isNew = computed(() => !props.host);
const dialogTitle = computed(() => (isNew.value ? "新建主机" : `编辑主机 · ${props.host?.name ?? ""}`));
const needKey = computed(() => form.value.auth_method === "key");
const needPassword = computed(
  () => form.value.auth_method === "password" || form.value.auth_method === "keyboard-interactive",
);

function blankDraft(): HostDraft {
  return {
    id: "",
    name: "",
    group: "",
    address: "",
    port: 22,
    username: "",
    auth_method: "password",
    key_id: "",
    terminal_type: "xterm-256color",
    charset: "UTF-8",
    proxy_command: "",
    tags: [],
    color: COLORS[0],
    notes: "",
  };
}

/** 把已保存的主机（含时间戳等只读字段）转成可提交的草稿。 */
function toDraft(host: Host): HostDraft {
  return {
    id: host.id,
    name: host.name,
    group: host.group,
    address: host.address,
    port: host.port,
    username: host.username,
    auth_method: host.auth_method,
    key_id: host.key_id,
    terminal_type: host.terminal_type,
    charset: host.charset,
    proxy_command: host.proxy_command,
    tags: host.tags ?? [],
    color: host.color,
    notes: host.notes,
  };
}

watch(
  () => [props.open, props.host],
  () => {
    if (!props.open) return;
    form.value = props.host ? toDraft(props.host) : blankDraft();
    hasSavedPassword.value = props.host?.has_password ?? false;
    keyHasPassphrase.value = props.host?.key_has_passphrase ?? false;
    password.value = "";
    passphrase.value = "";
    passwordDirty.value = false;
    passphraseDirty.value = false;
    testResult.value = null;
    error.value = "";
  },
  { immediate: true },
);

function buildInput() {
  return {
    host: { ...form.value, tags: parseTags(form.value.tags) },
    password: passwordDirty.value ? password.value : null,
    passphrase: passphraseDirty.value ? passphrase.value : null,
  };
}

function parseTags(tags: string[] | null): string[] {
  return (tags ?? [])
    .flatMap((t) => String(t).split(/[,，\s]+/))
    .map((t) => t.trim())
    .filter(Boolean);
}

function onPasswordInput(value: string) {
  password.value = value;
  passwordDirty.value = true;
}

function clearSavedPassword() {
  password.value = "";
  passwordDirty.value = true;
}

function onPassphraseInput(value: string) {
  passphrase.value = value;
  passphraseDirty.value = true;
}

async function runTest() {
  error.value = "";
  testResult.value = null;
  testing.value = true;
  try {
    testResult.value = await api.testHost(buildInput());
  } catch (err) {
    error.value = toAppError(err).message;
  } finally {
    testing.value = false;
  }
}

async function save() {
  error.value = "";
  saving.value = true;
  try {
    const saved = await api.saveHost(buildInput());
    emit("saved", saved);
    emit("close");
  } catch (err) {
    error.value = toAppError(err).message;
  } finally {
    saving.value = false;
  }
}
</script>

<template>
  <Modal :open="props.open" :title="dialogTitle" width="620px" @close="emit('close')">
    <div class="form">
      <div class="field-row">
        <div class="field">
          <label>主机名称 *</label>
          <input v-model="form.name" placeholder="例如：生产 Web 01" spellcheck="false" />
        </div>
        <div class="field">
          <label>分组</label>
          <input
            v-model="form.group"
            placeholder="例如：生产环境"
            spellcheck="false"
            list="host-groups"
          />
          <datalist id="host-groups">
            <option v-for="g in props.groups" :key="g" :value="g" />
          </datalist>
        </div>
      </div>

      <div class="field-row">
        <div class="field field--grow">
          <label>地址 *</label>
          <input v-model="form.address" placeholder="192.168.1.10 或 example.com" spellcheck="false" />
        </div>
        <div class="field field--port">
          <label>端口</label>
          <input v-model.number="form.port" type="number" min="1" max="65535" />
        </div>
      </div>

      <div class="field">
        <label>用户名 *</label>
        <input v-model="form.username" placeholder="root" spellcheck="false" />
      </div>

      <div class="field">
        <label>认证方式</label>
        <div class="segmented">
          <button
            v-for="item in [
              { value: 'password', label: '密码' },
              { value: 'key', label: '密钥' },
              { value: 'keyboard-interactive', label: '交互式' },
              { value: 'agent', label: 'SSH Agent' },
            ]"
            :key="item.value"
            class="segmented__item"
            :class="{ 'segmented__item--active': form.auth_method === item.value }"
            @click="form.auth_method = item.value as AuthMethod"
          >
            {{ item.label }}
          </button>
        </div>
      </div>

      <div v-if="needPassword" class="field">
        <label>
          密码
          <span v-if="hasSavedPassword && !passwordDirty" class="chip chip--success">已保存</span>
        </label>
        <div class="input-row">
          <input
            :value="password"
            type="password"
            :placeholder="hasSavedPassword ? '已保存密码，留空表示不修改' : '输入登录密码'"
            autocomplete="new-password"
            spellcheck="false"
            @input="onPasswordInput(($event.target as HTMLInputElement).value)"
          />
          <button
            v-if="hasSavedPassword && !passwordDirty"
            class="btn btn--sm"
            type="button"
            @click="clearSavedPassword"
          >
            清除
          </button>
        </div>
        <p class="field-hint">密码经系统凭据加密后保存在本地，不会写入主机配置文件。</p>
      </div>

      <div v-if="needKey" class="field">
        <label>私钥</label>
        <div class="input-row">
          <select v-model="form.key_id">
            <option value="">请选择密钥</option>
            <option v-for="key in props.keys" :key="key.id" :value="key.id">
              {{ key.name }} · {{ key.type }}
            </option>
          </select>
          <button class="btn btn--sm" type="button" @click="emit('manageKeys')">管理密钥</button>
        </div>
        <div v-if="props.keys.length === 0" class="field-hint">
          还没有可用密钥，点击"管理密钥"生成或导入。
        </div>
      </div>

      <div v-if="needKey" class="field">
        <label>私钥 passphrase</label>
        <input
          :value="passphrase"
          type="password"
          :placeholder="keyHasPassphrase ? '已保存，留空表示不修改' : '私钥未加密可留空'"
          autocomplete="new-password"
          spellcheck="false"
          @input="onPassphraseInput(($event.target as HTMLInputElement).value)"
        />
      </div>

      <details class="advanced">
        <summary>高级选项</summary>
        <div class="advanced__body">
          <div class="field-row">
            <div class="field">
              <label>终端类型</label>
              <input v-model="form.terminal_type" placeholder="xterm-256color" spellcheck="false" />
            </div>
            <div class="field">
              <label>标签</label>
              <input
                :value="(form.tags ?? []).join(' ')"
                placeholder="用空格分隔"
                spellcheck="false"
                @input="form.tags = ($event.target as HTMLInputElement).value.split(/\s+/)"
              />
            </div>
          </div>
          <div class="field">
            <label>ProxyCommand</label>
            <input
              v-model="form.proxy_command"
              placeholder="例如：nc -X 5 -x 127.0.0.1:1080 %h %p"
              spellcheck="false"
            />
            <p class="field-hint">%h 与 %p 会被替换为目标地址与端口，可用于跳板机或代理。</p>
          </div>
          <div class="field">
            <label>备注</label>
            <textarea v-model="form.notes" rows="2" placeholder="可选" spellcheck="false" />
          </div>
          <div class="field">
            <label>标识色</label>
            <div class="swatches">
              <button
                v-for="color in COLORS"
                :key="color"
                class="swatch"
                :class="{ 'swatch--active': form.color === color }"
                :style="{ background: color }"
                type="button"
                @click="form.color = color"
              />
            </div>
          </div>
        </div>
      </details>

      <div v-if="testResult" class="test-result" :class="testResult.ok ? 'test-result--ok' : 'test-result--fail'">
        <Icon :name="testResult.ok ? 'check' : 'alert'" :size="14" />
        <span>{{ testResult.message }}</span>
        <span v-if="testResult.server_version" class="mono faint">{{ testResult.server_version }}</span>
        <span class="faint">{{ testResult.duration_ms }} ms</span>
      </div>

      <p v-if="error" class="form-error">{{ error }}</p>
    </div>

    <template #footer>
      <button
        v-if="!isNew"
        class="btn btn--danger"
        type="button"
        @click="requestDelete"
      >
        删除
      </button>
      <div class="spacer" />
      <button class="btn" type="button" :disabled="testing" @click="runTest">
        {{ testing ? "测试中…" : "测试连接" }}
      </button>
      <button class="btn" type="button" @click="emit('close')">取消</button>
      <button class="btn btn--primary" type="button" :disabled="saving" @click="save">
        {{ saving ? "保存中…" : "保存" }}
      </button>
    </template>
  </Modal>
</template>

<style scoped>
.form {
  display: flex;
  flex-direction: column;
  gap: 13px;
}

.field--grow {
  flex: 1;
}

.field--port {
  width: 96px;
  flex-shrink: 0;
}

.field label {
  display: flex;
  align-items: center;
  gap: 6px;
}

.input-row {
  display: flex;
  gap: 7px;
}

.input-row > input,
.input-row > select {
  flex: 1;
  min-width: 0;
}

.segmented {
  display: inline-flex;
  padding: 2px;
  gap: 2px;
  border-radius: var(--radius-sm);
  background: var(--panel-2);
  border: 1px solid var(--border);
  width: fit-content;
}

.segmented__item {
  padding: 5px 11px;
  border-radius: 4px;
  font-size: 12px;
  color: var(--text-dim);
  transition: background 0.12s ease, color 0.12s ease;
}

.segmented__item--active {
  background: var(--panel);
  color: var(--text);
  font-weight: 500;
  box-shadow: var(--shadow-sm);
}

.advanced {
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  padding: 0 12px;
  background: var(--panel-2);
}

.advanced summary {
  padding: 9px 0;
  font-size: 12px;
  font-weight: 500;
  color: var(--text-dim);
  cursor: pointer;
  list-style: none;
}

.advanced summary::-webkit-details-marker {
  display: none;
}

.advanced__body {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 4px 0 12px;
}

.swatches {
  display: flex;
  gap: 7px;
}

.swatch {
  width: 20px;
  height: 20px;
  border-radius: 50%;
  border: 2px solid transparent;
  box-shadow: 0 0 0 1px var(--border) inset;
}

.swatch--active {
  border-color: var(--text);
}

.test-result {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 8px 11px;
  border-radius: var(--radius-sm);
  font-size: 12px;
}

.test-result--ok {
  background: var(--success-soft);
  color: var(--success);
}

.test-result--fail {
  background: var(--danger-soft);
  color: var(--danger);
}

.form-error {
  margin: 0;
  padding: 8px 11px;
  border-radius: var(--radius-sm);
  background: var(--danger-soft);
  color: var(--danger);
  font-size: 12px;
}

.spacer {
  flex: 1;
}
</style>
