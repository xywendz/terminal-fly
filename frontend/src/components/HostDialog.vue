<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";

import { api, toAppError } from "../api/client";
import type { AuthMethod, Host, HostDraft, HostKind, KeyMeta, TestHostResult, WSLDistro, WSLStatus } from "../api/types";
import { useToastStore } from "../stores/toast";
import { chainText, resolveJumpChain } from "../utils/jumpChain";
import Icon from "./ui/Icon.vue";
import Modal from "./ui/Modal.vue";

const props = defineProps<{
  open: boolean;
  host: Host | null;
  keys: KeyMeta[];
  groups: string[];
  /** 全部主机，用于选择跳板机与预览链路。 */
  hosts: Host[];
  /** 从分组右键菜单进入时，预填新建主机的分组。 */
  defaultGroup?: string;
  /** 运行平台（windows/amd64 等），非 Windows 隐藏 WSL 选项。 */
  platform?: string;
}>();

const emit = defineEmits<{
  close: [];
  saved: [host: Host];
  deleted: [host: Host];
  manageKeys: [];
  groupCreated: [groups: string[]];
}>();

const toast = useToastStore();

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

// ---------- 本地 WSL ----------
const wslStatus = ref<WSLStatus | null>(null);
const wslLoading = ref(false);
const isWindows = computed(() => (props.platform ?? "").startsWith("windows"));
const isWSL = computed(() => form.value.kind === "wsl");
const distroOptions = computed<WSLDistro[]>(() => {
  const list = wslStatus.value?.distros ?? [];
  const current = form.value.wsl_distro.trim();
  if (current && !list.some((d) => d.name === current)) {
    return [{ name: current, version: 0, is_default: false, unavailable: true }, ...list];
  }
  return list;
});

async function refreshWSL() {
  wslLoading.value = true;
  try {
    wslStatus.value = await api.wslStatus();
  } catch (err) {
    wslStatus.value = { available: false, reason: toAppError(err).message, distros: [] };
  } finally {
    wslLoading.value = false;
  }
}

function switchKind(kind: HostKind) {
  form.value.kind = kind;
  error.value = "";
  testResult.value = null;
  if (kind === "wsl") {
    // WSL 不使用 SSH 凭证、跳板与 ProxyCommand；切换时同步清掉，避免提交残留字段。
    form.value.jump_host_id = "";
    form.value.proxy_command = "";
    password.value = "";
    passphrase.value = "";
    passwordDirty.value = false;
    passphraseDirty.value = false;
    hasSavedPassword.value = false;
    keyHasPassphrase.value = false;
    if (!wslStatus.value) void refreshWSL();
  }
}

function onDistroChange() {
  if (isNew.value && form.value.wsl_distro.trim() && !form.value.name.trim()) {
    form.value.name = form.value.wsl_distro.trim();
  }
}

function validateWSLForm(): boolean {
  if (!isWSL.value) return true;
  const distro = form.value.wsl_distro.trim();
  const user = form.value.wsl_user.trim();
  const dir = form.value.wsl_dir.trim();
  if (!distro) {
    error.value = "请选择 WSL 发行版";
    return false;
  }
  if (user && !/^[A-Za-z_][A-Za-z0-9._-]{0,31}$/.test(user)) {
    error.value = "用户名格式不正确";
    return false;
  }
  if (dir && !/^(\/|~\/?)/.test(dir)) {
    error.value = "起始目录须以 / 或 ~ 开头";
    return false;
  }
  return true;
}

// ---------- 分组选择器 ----------
// 原生 datalist 在 WebView2 里样式不可控，也不提供"新建分组"。
// 这里用 Teleport 的浮层，避免被 Modal 的 overflow:auto 裁切。
const GROUP_NONE = "__none__";
const groupSelectOpen = ref(false);
const groupQuery = ref("");
const groupSelectRoot = ref<HTMLElement | null>(null);
const groupMenuPos = ref({ left: 0, top: 0, width: 240 });

function groupLabel(value: string): string {
  return value === GROUP_NONE ? "未分组" : value;
}

function groupValue(value: string): string {
  return value === GROUP_NONE ? "" : value;
}

const groupOptions = computed(() => [GROUP_NONE, ...props.groups]);
const filteredGroups = computed(() => {
  const kw = groupQuery.value.trim().toLowerCase();
  return kw
    ? groupOptions.value.filter((g) => groupLabel(g).toLowerCase().includes(kw))
    : groupOptions.value;
});

const canCreateGroup = computed(() => {
  const name = groupQuery.value.trim();
  if (!name || name === "未分组") return false;
  return !props.groups.some((g) => g.toLowerCase() === name.toLowerCase());
});

function toggleGroupSelect() {
  if (groupSelectOpen.value) {
    groupSelectOpen.value = false;
    return;
  }
  const trigger = groupSelectRoot.value?.querySelector(".group-select__trigger") as HTMLElement | null;
  const rect = trigger?.getBoundingClientRect();
  if (rect) {
    groupMenuPos.value = {
      left: rect.left,
      top: Math.min(rect.bottom + 4, window.innerHeight - 232),
      width: rect.width,
    };
  }
  groupQuery.value = "";
  groupSelectOpen.value = true;
}

function chooseGroup(value: string) {
  form.value.group = groupValue(value);
  groupSelectOpen.value = false;
  groupQuery.value = "";
}

async function createGroupFromSelect() {
  const name = groupQuery.value.trim();
  if (!canCreateGroup.value) return;
  try {
    const groups = await api.createGroup(name);
    emit("groupCreated", groups);
    form.value.group = name;
    groupSelectOpen.value = false;
    groupQuery.value = "";
    toast.success(`已创建分组「${name}」`);
  } catch (err) {
    toast.error(toAppError(err).message);
  }
}

function onGroupSelectEnter() {
  const kw = groupQuery.value.trim().toLowerCase();
  if (!kw) return;
  const exact = groupOptions.value.find((g) => groupLabel(g).toLowerCase() === kw);
  if (exact) chooseGroup(exact);
  else void createGroupFromSelect();
}

function onGroupPointerDown(event: PointerEvent) {
  if (!groupSelectOpen.value) return;
  const target = event.target as Element | null;
  if (!target?.closest?.(".group-select") && !target?.closest?.(".group-select__menu")) {
    groupSelectOpen.value = false;
  }
}

function onGroupKeydown(event: KeyboardEvent) {
  if (!groupSelectOpen.value) return;
  if (event.key === "Escape") {
    // 先关下拉，不要让 Modal 把它当成关闭整个对话框的 Esc。
    event.stopPropagation();
    groupSelectOpen.value = false;
  }
}

onMounted(() => {
  document.addEventListener("pointerdown", onGroupPointerDown, true);
  window.addEventListener("keydown", onGroupKeydown, true);
});
onBeforeUnmount(() => {
  document.removeEventListener("pointerdown", onGroupPointerDown, true);
  window.removeEventListener("keydown", onGroupKeydown, true);
});

const isNew = computed(() => !props.host);
const dialogTitle = computed(() => (isNew.value ? "新建主机" : `编辑主机 · ${props.host?.name ?? ""}`));
const needKey = computed(() => form.value.auth_method === "key");
const needPassword = computed(
  () => form.value.auth_method === "password" || form.value.auth_method === "keyboard-interactive",
);

// ---------- 跳板机 ----------
// 候选排除自己：指向自身一定是非法链路，没必要让用户先选再报错。
const jumpCandidates = computed(() =>
  props.hosts.filter(
    (h) => h.kind !== "wsl" && h.id !== form.value.id && h.id !== props.host?.id,
  ),
);

/**
 * 把表单草稿代入主机列表后再解析链路：用户改下拉的瞬间就能看到完整路径，
 * 新建主机（尚无 ID）也能预览，不必先保存。
 */
const jumpPreview = computed(() => {
  const draftId = form.value.id || "__draft__";
  const self = {
    id: draftId,
    name: form.value.name.trim() || "该主机",
    jump_host_id: form.value.jump_host_id,
  };
  const nodes = [...props.hosts.filter((h) => h.id !== form.value.id), self];
  const chain = resolveJumpChain(nodes, self);
  return {
    error: chain.error,
    text: chainText(chain.hops, self.name),
    hops: chain.hops.length,
  };
});

/** 跳板链与 ProxyCommand 语义冲突，保存会被后端拒绝，这里提前提示。 */
const jumpProxyConflict = computed(
  () => Boolean(form.value.jump_host_id) && Boolean(form.value.proxy_command.trim()),
);

function blankDraft(): HostDraft {
  return {
    id: "",
    name: "",
    group: "",
    kind: "ssh",
    address: "",
    port: 22,
    username: "",
    auth_method: "password",
    key_id: "",
    terminal_type: "xterm-256color",
    charset: "UTF-8",
    proxy_command: "",
    jump_host_id: "",
    wsl_distro: "",
    wsl_user: "",
    wsl_dir: "",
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
    kind: host.kind ?? "ssh",
    address: host.address,
    port: host.port,
    username: host.username,
    auth_method: host.auth_method,
    key_id: host.key_id,
    terminal_type: host.terminal_type,
    charset: host.charset,
    proxy_command: host.proxy_command,
    jump_host_id: host.jump_host_id ?? "",
    wsl_distro: host.wsl_distro ?? "",
    wsl_user: host.wsl_user ?? "",
    wsl_dir: host.wsl_dir ?? "",
    tags: host.tags ?? [],
    color: host.color,
    notes: host.notes,
  };
}

watch(
  () => [props.open, props.host, props.defaultGroup],
  () => {
    if (!props.open) return;
    form.value = props.host ? toDraft(props.host) : blankDraft();
    if (!props.host && props.defaultGroup && props.defaultGroup !== "未分组") {
      form.value.group = props.defaultGroup;
    }
    hasSavedPassword.value = props.host?.has_password ?? false;
    keyHasPassphrase.value = props.host?.key_has_passphrase ?? false;
    password.value = "";
    passphrase.value = "";
    passwordDirty.value = false;
    passphraseDirty.value = false;
    testResult.value = null;
    error.value = "";
    if (props.open && isWindows.value) void refreshWSL();
  },
  { immediate: true },
);

function buildInput() {
  return {
    host: { ...form.value, tags: parseTags(form.value.tags) },
    password: isWSL.value ? null : passwordDirty.value ? password.value : null,
    passphrase: isWSL.value ? null : passphraseDirty.value ? passphrase.value : null,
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
  if (!validateWSLForm()) return;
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
  if (!validateWSLForm()) return;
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
          <div ref="groupSelectRoot" class="group-select">
            <button
              type="button"
              class="group-select__trigger"
              :class="{ 'group-select__trigger--open': groupSelectOpen }"
              @click="toggleGroupSelect"
            >
              <Icon name="folder" :size="13" />
              <span class="truncate">{{ form.group || "未分组" }}</span>
              <Icon name="chevron-down" :size="12" class="group-select__chevron" />
            </button>
          </div>
        </div>
      </div>

      <div v-if="isWindows" class="field">
        <label>连接类型</label>
        <div class="segmented">
          <button
            type="button"
            class="segmented__item"
            :class="{ 'segmented__item--active': !isWSL }"
            @click="switchKind('ssh')"
          >
            SSH 主机
          </button>
          <button
            type="button"
            class="segmented__item"
            :class="{ 'segmented__item--active': isWSL }"
            :disabled="!wslStatus?.available && !isWSL"
            @click="switchKind('wsl')"
          >
            本地 WSL
          </button>
        </div>
        <p v-if="!wslStatus?.available && !isWSL" class="field-hint">
          {{ wslLoading ? "正在检测本机 WSL…" : wslStatus?.reason ?? "未检测到本机 WSL" }}
        </p>
      </div>

      <template v-if="!isWSL">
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
        <label>
          跳板机
          <span v-if="jumpProxyConflict" class="chip chip--danger">与 ProxyCommand 冲突</span>
        </label>
        <select v-model="form.jump_host_id">
          <option value="">直连（不使用跳板机）</option>
          <option v-for="h in jumpCandidates" :key="h.id" :value="h.id">
            {{ h.group ? `${h.group} / ${h.name}` : h.name }}
          </option>
        </select>
        <p v-if="jumpPreview.error" class="field-hint" style="color: var(--danger)">
          {{ jumpPreview.error }}
        </p>
        <p v-else-if="jumpPreview.hops > 0" class="field-hint">
          链路：{{ jumpPreview.text }}
        </p>
        <p v-else class="field-hint">
          跳板机需先保存为一台主机；多级跳可在跳板机上继续设置跳板机。
        </p>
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

      </template>

      <template v-else>
        <div class="field">
          <label>WSL 发行版 *</label>
          <div class="input-row">
            <select v-model="form.wsl_distro" @change="onDistroChange">
              <option value="">请选择发行版</option>
              <option v-for="d in distroOptions" :key="d.name" :value="d.name">
                {{ d.name }}{{ d.is_default ? "（默认）" : "" }}{{
                  d.version ? ` · WSL ${d.version}` : ""
                }}{{ d.unavailable ? "（未检测到）" : "" }}
              </option>
            </select>
            <button class="btn btn--sm" type="button" :disabled="wslLoading" @click="refreshWSL">
              {{ wslLoading ? "检测中…" : "刷新" }}
            </button>
          </div>
          <p v-if="wslStatus && !wslStatus.available" class="field-hint" style="color: var(--danger)">
            {{ wslStatus.reason }}
          </p>
          <p v-else-if="(wslStatus?.distros.length ?? 0) === 0" class="field-hint">
            未检测到已安装的发行版，请先执行 wsl --install
          </p>
          <p v-else class="field-hint">
            本机 WSL 无需密码或密钥，直接使用发行版中的 Linux 用户身份。
          </p>
        </div>
        <div class="field-row">
          <div class="field field--grow">
            <label>WSL 用户</label>
            <input
              v-model="form.wsl_user"
              placeholder="留空使用发行版默认用户"
              spellcheck="false"
            />
          </div>
          <div class="field field--grow">
            <label>起始目录</label>
            <input v-model="form.wsl_dir" placeholder="~（默认家目录）" spellcheck="false" />
          </div>
        </div>
      </template>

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
          <div v-if="!isWSL" class="field">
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

  <Teleport to="body">
    <div
      v-if="groupSelectOpen"
      class="group-select__menu"
      :style="{ left: `${groupMenuPos.left}px`, top: `${groupMenuPos.top}px`, width: `${groupMenuPos.width}px` }"
      @pointerdown.stop
      @contextmenu.prevent
    >
      <div class="group-select__search">
        <Icon name="search" :size="12" />
        <input
          v-model="groupQuery"
          placeholder="搜索或新建分组"
          spellcheck="false"
          @keyup.enter="onGroupSelectEnter"
        />
      </div>
      <div class="group-select__list">
        <button
          v-for="option in filteredGroups"
          :key="option"
          type="button"
          class="group-select__option"
          :class="{ 'group-select__option--active': form.group === groupValue(option) }"
          @click="chooseGroup(option)"
        >
          <Icon :name="option === GROUP_NONE ? 'file' : 'folder'" :size="13" />
          <span class="truncate">{{ groupLabel(option) }}</span>
          <Icon v-if="form.group === groupValue(option)" name="check" :size="12" class="group-select__check" />
        </button>
        <div v-if="filteredGroups.length === 0" class="group-select__empty">没有匹配的分组</div>
      </div>
      <div v-if="canCreateGroup" class="group-select__foot">
        <button type="button" @click="createGroupFromSelect">
          <Icon name="plus" :size="12" /> 新建「{{ groupQuery.trim() }}」
        </button>
      </div>
    </div>
  </Teleport>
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

/* ---------- 分组选择器 ---------- */
.group-select {
  position: relative;
}

.group-select__trigger {
  display: flex;
  align-items: center;
  gap: 7px;
  width: 100%;
  height: 34px;
  padding: 0 9px;
  border: 1px solid var(--border);
  border-radius: var(--radius-sm);
  background: var(--panel-2);
  color: var(--text);
  font-size: 12.5px;
  text-align: left;
  transition: border-color 0.12s ease, box-shadow 0.12s ease;
}

.group-select__trigger:hover {
  border-color: var(--border-strong);
}

.group-select__trigger--open {
  border-color: var(--accent);
  box-shadow: 0 0 0 3px var(--accent-soft);
}

.group-select__trigger > svg:first-child {
  color: var(--text-faint);
  flex-shrink: 0;
}

.group-select__trigger .truncate {
  flex: 1;
  min-width: 0;
}

.group-select__chevron {
  color: var(--text-faint);
  flex-shrink: 0;
  transition: transform 0.12s ease;
}

.group-select__trigger--open .group-select__chevron {
  transform: rotate(180deg);
}

.group-select__menu {
  position: fixed;
  z-index: 1100;
  display: flex;
  flex-direction: column;
  max-height: 224px;
  padding: 4px;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--bg-elevated);
  box-shadow: var(--shadow-md);
}

.group-select__search {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 0 7px;
  height: 30px;
  border-bottom: 1px solid var(--border);
  color: var(--text-faint);
}

.group-select__search input {
  width: 100%;
  padding: 0;
  border: none;
  background: none;
  font-size: 12px;
  box-shadow: none;
}

.group-select__search input:focus {
  box-shadow: none;
}

.group-select__list {
  flex: 1;
  overflow-y: auto;
  padding: 4px 0;
}

.group-select__option {
  display: flex;
  align-items: center;
  gap: 7px;
  width: 100%;
  padding: 5px 7px;
  border-radius: var(--radius-sm);
  color: var(--text-dim);
  font-size: 12.5px;
  text-align: left;
}

.group-select__option:hover {
  background: var(--panel-2);
  color: var(--text);
}

.group-select__option--active {
  background: var(--accent-soft);
  color: var(--accent);
}

.group-select__option .truncate {
  flex: 1;
  min-width: 0;
}

.group-select__check {
  flex-shrink: 0;
}

.group-select__empty {
  padding: 10px 7px;
  font-size: 11.5px;
  color: var(--text-faint);
  text-align: center;
}

.group-select__foot {
  border-top: 1px solid var(--border);
  padding-top: 4px;
}

.group-select__foot button {
  display: flex;
  align-items: center;
  gap: 6px;
  width: 100%;
  padding: 6px 7px;
  border-radius: var(--radius-sm);
  color: var(--accent);
  font-size: 12px;
  text-align: left;
}

.group-select__foot button:hover {
  background: var(--accent-soft);
}

.group-select__foot .truncate {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
</style>
