<script setup lang="ts">
import { Browser, Dialogs } from "@wailsio/runtime";
import { computed, onBeforeUnmount, ref, watch } from "vue";

import { EVENTS, api, onEvent, toAppError } from "../api/client";
import type {
  LoginSession,
  Preferences,
  Settings,
  SyncEvent,
  SyncStatus,
} from "../api/types";
import { confirmAction } from "../stores/confirm";
import { useToastStore } from "../stores/toast";
import { useWorkspaceStore } from "../stores/workspace";
import { formatDateTime, formatRelative } from "../utils/format";
import UpdateProgress from "./UpdateProgress.vue";
import Icon from "./ui/Icon.vue";
import Modal from "./ui/Modal.vue";

const ws = useWorkspaceStore();

const props = defineProps<{
  open: boolean;
  settings: Settings | null;
  /** 从状态栏「更新」或托盘进来时直接落在关于页。 */
  initialTab?: string;
}>();
const emit = defineEmits<{ close: []; saved: [prefs: Preferences] }>();

const toast = useToastStore();
const prefs = ref<Preferences | null>(null);
const saving = ref(false);
const knownHosts = ref<Record<string, string>>({});

type TabId = "appearance" | "terminal" | "transfer" | "security" | "sync" | "about";

const TABS: { id: TabId; label: string; icon: string }[] = [
  { id: "appearance", label: "外观", icon: "palette" },
  { id: "terminal", label: "终端", icon: "terminal" },
  { id: "transfer", label: "传输", icon: "folder" },
  { id: "security", label: "安全", icon: "shield" },
  { id: "sync", label: "同步", icon: "refresh" },
  { id: "about", label: "关于", icon: "info" },
];

/**
 * 每个分组负责的字段。用于逐组计算"改过没有"，
 * 这样用户改完切到别的分组，仍能从 tab 上的圆点看出哪里动过。
 */
const TAB_FIELDS: Record<TabId, (keyof Preferences)[]> = {
  appearance: ["theme", "cursor_style", "font_family", "font_size", "line_height", "scrollback"],
  terminal: ["capture_history", "copy_on_select", "confirm_close", "click_behavior", "history_limit"],
  transfer: ["download_dir", "upload_dir"],
  security: ["host_key_policy"],
  sync: [],
  about: [],
};

const THEME_OPTIONS = [
  { value: "system", label: "跟随系统" },
  { value: "light", label: "浅色" },
  { value: "dark", label: "深色" },
] as const;

const activeTab = ref<TabId>("appearance");
/** 打开设置时的偏好快照（JSON），用于脏检测与"还原"。 */
const baseline = ref("");
const contentEl = ref<HTMLElement | null>(null);

const dirty = computed(() => !!prefs.value && JSON.stringify(prefs.value) !== baseline.value);

const dirtyTabs = computed(() => {
  const out = new Set<TabId>();
  if (!prefs.value || !baseline.value) return out;
  let base: Preferences;
  try {
    base = JSON.parse(baseline.value) as Preferences;
  } catch {
    return out;
  }
  for (const tab of TABS) {
    const fields = TAB_FIELDS[tab.id];
    if (fields.some((key) => JSON.stringify(prefs.value?.[key]) !== JSON.stringify(base[key]))) {
      out.add(tab.id);
    }
  }
  return out;
});

watch(
  () => props.initialTab,
  (tab) => {
    // 设置页已经开着时再点状态栏「更新」，也要切到关于页。
    if (props.open && TABS.some((item) => item.id === tab)) activeTab.value = tab as TabId;
  },
);

watch(activeTab, () => {
  // 分组内容共用同一个滚动容器，切组后停在半截会让人以为内容缺失。
  if (contentEl.value) contentEl.value.scrollTop = 0;
});

function revert() {
  if (!baseline.value) return;
  try {
    prefs.value = JSON.parse(baseline.value) as Preferences;
  } catch {
    /* 快照异常时保持现状 */
  }
}

// ---------- GitHub 同步 ----------
const syncStatus = ref<SyncStatus | null>(null);
const loginSession = ref<LoginSession | null>(null);
const gistId = ref("");
const syncPassword = ref("");
const syncBusy = ref(false);
let loginTimer = 0;
let authSuccessNotified = false;

function notifyLoginSuccess() {
  if (authSuccessNotified) return;
  authSuccessNotified = true;
  toast.success("GitHub 登录成功，同步已在后台启动");
}

const syncStateText = computed(() => {
  const state = syncStatus.value?.state ?? "disabled";
  if (state === "syncing") return "正在同步";
  if (state === "error") return "同步失败，等待重试";
  if (state === "login") return "等待 GitHub 授权";
  if (state === "idle") return "已就绪";
  return "未登录";
});

/** poll=false 用于已经拿到终态后的状态回读，避免嵌套轮询。 */
async function refreshSyncStatus(poll = true) {
  try {
    syncStatus.value = await api.syncStatus();
    gistId.value = syncStatus.value?.gist_id ?? "";
    if (poll && syncStatus.value?.state === "login") {
      // 重开设置页时也要恢复轮询；只轮询一次会在后端节流下永远停在 pending。
      startLoginPolling();
      await pollLogin();
    } else {
      stopLoginPolling();
    }
  } catch {
    syncStatus.value = null;
  }
}

function stopLoginPolling() {
  if (loginTimer) {
    window.clearInterval(loginTimer);
    loginTimer = 0;
  }
}

function startLoginPolling() {
  stopLoginPolling();
  loginTimer = window.setInterval(() => void pollLogin(), 1500);
}

async function pollLogin() {
  try {
    const session = await api.syncLoginPoll();
    loginSession.value = session;
    if (session.status === "success") {
      stopLoginPolling();
      notifyLoginSuccess();
      await refreshSyncStatus(false);
    } else if (session.status === "expired" || session.status === "denied") {
      stopLoginPolling();
      toast.warning(session.status === "denied" ? "已拒绝 GitHub 授权" : "授权已过期，请重试");
      await refreshSyncStatus(false);
    }
  } catch (err) {
    // 完成授权的那次响应可能丢失（对话框关闭 / 调用超时）。后端在无进行中
    // 授权但已有 token 时会幂等返回 success，这里回读状态即可让界面自愈。
    if (toAppError(err).code === "not_found") {
      await refreshSyncStatus(false);
    }
    /* 其余瞬时错误由下一轮轮询继续处理 */
  }
}

async function startLogin() {
  try {
    authSuccessNotified = false;
    loginSession.value = await api.syncLoginStart();
    await refreshSyncStatus();
  } catch (err) {
    toast.error(toAppError(err).message);
  }
}

/** 后端推送的状态变化是界面刷新的最终依据，不依赖某一次轮询响应是否送达。 */
const offSyncState = onEvent<SyncEvent>(EVENTS.syncState, (event) => {
  if (!event) return;
  syncStatus.value = event;
  if (event.logged_in && loginSession.value?.status === "pending") {
    stopLoginPolling();
    loginSession.value = null;
    notifyLoginSuccess();
  }
});

async function cancelLogin() {
  stopLoginPolling();
  loginSession.value = null;
  try {
    await api.syncLoginCancel();
  } catch {
    /* 取消时后端可能已经完成授权，忽略 */
  }
  await refreshSyncStatus();
}

async function openVerifyUrl() {
  const url = loginSession.value?.verification_uri;
  if (!url) return;
  try {
    await Browser.OpenURL(url);
  } catch {
    window.open(url, "_blank");
  }
}

async function copyLoginCode() {
  const code = loginSession.value?.user_code;
  if (!code) return;
  try {
    await navigator.clipboard.writeText(code);
    toast.success("验证码已复制");
  } catch {
    toast.warning("复制失败，请手动输入");
  }
}

async function syncNow() {
  syncBusy.value = true;
  try {
    await api.syncNow();
    await refreshSyncStatus();
  } catch (err) {
    toast.error(toAppError(err).message);
  } finally {
    syncBusy.value = false;
  }
}

async function applyGistId() {
  try {
    await api.syncSetGistId(gistId.value.trim());
    toast.success("已切换同步 Gist");
    await refreshSyncStatus();
  } catch (err) {
    toast.error(toAppError(err).message);
  }
}

async function setSyncPassword() {
  if (!syncPassword.value || syncBusy.value) return;
  syncBusy.value = true;
  try {
    await api.syncSetPassword(syncPassword.value);
    syncPassword.value = "";
    toast.success("同步口令已设置，下次同步会用它加密凭证");
    await refreshSyncStatus();
  } catch (err) {
    toast.error(toAppError(err).message);
  } finally {
    syncBusy.value = false;
  }
}

async function toggleCredentialSync(kind: "password" | "key") {
  const status = syncStatus.value;
  if (!status || syncBusy.value) return;
  const syncPasswords =
    kind === "password" ? !status.sync_passwords : status.sync_passwords;
  const syncKeys = kind === "key" ? !status.sync_keys : status.sync_keys;
  syncBusy.value = true;
  try {
    await api.syncSetOptions(syncPasswords, syncKeys);
    await refreshSyncStatus();
    toast.success("凭证同步设置已更新");
  } catch (err) {
    toast.error(toAppError(err).message);
    await refreshSyncStatus();
  } finally {
    syncBusy.value = false;
  }
}

async function logout() {
  const ok = await confirmAction({
    title: "退出 GitHub 登录",
    message: "确定退出并停止同步吗？",
    detail: "本机保存的 token 会被删除；远端私有 Gist 与已同步的数据不会删除。",
    confirmText: "退出登录",
  });
  if (!ok) return;
  try {
    await api.syncLogout();
    toast.success("已退出登录");
    await refreshSyncStatus();
  } catch (err) {
    toast.error(toAppError(err).message);
  }
}

onBeforeUnmount(() => {
  offSyncState();
  stopLoginPolling();
});

watch(
  () => props.open,
  async (open) => {
    if (!open) {
      stopLoginPolling();
      syncPassword.value = "";
      return;
    }
    const wanted = props.initialTab;
    activeTab.value = TABS.some((tab) => tab.id === wanted) ? (wanted as TabId) : "appearance";
    prefs.value = props.settings ? { ...props.settings.preferences } : null;
    baseline.value = prefs.value ? JSON.stringify(prefs.value) : "";
    try {
      knownHosts.value = await api.knownHosts();
    } catch {
      knownHosts.value = {};
    }
    await refreshSyncStatus();
  },
);

async function save() {
  if (!prefs.value) return;
  saving.value = true;
  try {
    const saved = await api.savePreferences(prefs.value);
    baseline.value = JSON.stringify(saved);
    emit("saved", saved);
    toast.success("设置已保存");
    emit("close");
  } catch (err) {
    toast.error(toAppError(err).message);
  } finally {
    saving.value = false;
  }
}

async function pickDir(field: "download_dir" | "upload_dir") {
  if (!prefs.value) return;
  try {
    const picked = await Dialogs.OpenFile({
      Title: field === "download_dir" ? "选择下载目录" : "选择上传默认目录",
      CanChooseFiles: false,
      CanChooseDirectories: true,
      CanCreateDirectories: true,
      Directory: prefs.value[field] || undefined,
    });
    const dir = Array.isArray(picked) ? picked[0] : picked;
    if (dir) prefs.value[field] = dir;
  } catch {
    /* 用户取消 */
  }
}

/** 打开项目仓库地址（About 区展示），失败时退回系统默认浏览器打开。 */
async function openRepo() {
  const url = ws.info?.repository ?? "https://github.com/xywendz/terminal-fly";
  try {
    await Browser.OpenURL(url);
  } catch {
    window.open(url, "_blank");
  }
}

/** known_hosts 里存的是 "<算法> <base64 公钥>"，只显示算法区分不出主机，补一段前缀。 */
function keySummary(record: string): string {
  const parts = (record ?? "").trim().split(/\s+/);
  if (parts.length < 2) return parts[0] ?? "";
  return `${parts[0]} ${parts[1].slice(0, 10)}…`;
}

async function forgetHost(address: string) {
  const ok = await confirmAction({
    title: "清除主机指纹",
    message: `确定忘记 ${address} 的指纹吗？`,
    detail: "下次连接会重新走首次信任流程。若指纹曾变化，请先确认服务端确实重装过系统。",
    danger: true,
    confirmText: "清除",
  });
  if (!ok) return;
  try {
    await api.forgetHostKey(address);
    const next = { ...knownHosts.value };
    delete next[address];
    knownHosts.value = next;
    toast.success("已清除");
  } catch (err) {
    toast.error(toAppError(err).message);
  }
}
</script>

<template>
  <Modal
    :open="props.open"
    title="设置"
    subtitle="按分组浏览；外观与行为改完点保存生效，同步相关开关即时生效"
    width="820px"
    body-class="settings-body"
    @close="emit('close')"
  >
    <div v-if="prefs" class="settings">
      <nav class="settings__nav">
        <button
          v-for="tab in TABS"
          :key="tab.id"
          class="settings__tab"
          :class="{ 'settings__tab--active': activeTab === tab.id }"
          @click="activeTab = tab.id"
        >
          <Icon :name="tab.icon" :size="14" />
          <span class="settings__tab-label">{{ tab.label }}</span>
          <span
            v-if="tab.id === 'sync' && syncStatus?.last_error"
            class="settings__dot settings__dot--danger"
            title="同步有错误"
          />
          <span v-else-if="dirtyTabs.has(tab.id)" class="settings__dot" title="有未保存的更改" />
        </button>
      </nav>

      <div ref="contentEl" class="settings__content">
        <!-- 外观 -->
        <section v-show="activeTab === 'appearance'" class="pane">
          <header class="pane__head">
            <h3>外观</h3>
            <p>主题、字体与终端渲染。终端区域固定使用深色配色，不随应用主题切换。</p>
          </header>

          <div class="card">
            <div class="field">
              <label>主题</label>
              <div class="seg">
                <button
                  v-for="opt in THEME_OPTIONS"
                  :key="opt.value"
                  class="seg__item"
                  :class="{ 'seg__item--active': prefs.theme === opt.value }"
                  @click="prefs.theme = opt.value"
                >
                  {{ opt.label }}
                </button>
              </div>
            </div>
            <div class="field">
              <label>光标样式</label>
              <select v-model="prefs.cursor_style">
                <option value="block">方块</option>
                <option value="bar">竖线</option>
                <option value="underline">下划线</option>
              </select>
            </div>
          </div>

          <div class="card">
            <div class="field">
              <label>字体</label>
              <input
                v-model="prefs.font_family"
                spellcheck="false"
                placeholder="Cascadia Mono, Consolas, monospace"
              />
              <p class="field-hint">按 CSS font-family 写法，多个字体用逗号分隔。</p>
            </div>
            <div class="field-row">
              <div class="field">
                <label>字号</label>
                <input v-model.number="prefs.font_size" type="number" min="8" max="40" />
              </div>
              <div class="field">
                <label>行高</label>
                <input
                  v-model.number="prefs.line_height"
                  type="number"
                  min="1"
                  max="3"
                  step="0.05"
                />
              </div>
            </div>
            <div class="field">
              <label>回滚行数</label>
              <input
                v-model.number="prefs.scrollback"
                type="number"
                min="200"
                max="200000"
                step="500"
              />
              <p class="field-hint">每个终端保留的历史输出行数；越大越占内存。</p>
            </div>
          </div>
        </section>

        <!-- 终端 -->
        <section v-show="activeTab === 'terminal'" class="pane">
          <header class="pane__head">
            <h3>终端</h3>
            <p>敲命令时的行为：历史记录、剪贴板与关闭确认。</p>
          </header>

          <div class="card">
            <label class="checkbox">
              <input v-model="prefs.capture_history" type="checkbox" />
              自动记录终端命令到历史
            </label>
            <label class="checkbox">
              <input v-model="prefs.copy_on_select" type="checkbox" />
              选中文本后自动复制
            </label>
            <label class="checkbox">
              <input v-model="prefs.confirm_close" type="checkbox" />
              关闭标签页前二次确认
            </label>
          </div>

          <div class="card">
            <div class="field">
              <label>历史条数上限</label>
              <input
                v-model.number="prefs.history_limit"
                type="number"
                min="100"
                max="100000"
                step="100"
              />
              <p class="field-hint">超出上限后按时间淘汰最旧的记录。</p>
            </div>
            <div class="field">
              <label>点击收藏命令时</label>
              <select v-model="prefs.click_behavior">
                <option value="insert">插入到终端（不执行）</option>
                <option value="execute">直接执行</option>
              </select>
              <p class="field-hint">需要改参数的命令建议用"插入"，固定命令可用"直接执行"。</p>
            </div>
          </div>
        </section>

        <!-- 传输 -->
        <section v-show="activeTab === 'transfer'" class="pane">
          <header class="pane__head">
            <h3>文件传输</h3>
            <p>只影响终端内的 lrzsz（<code>rz</code> / <code>sz</code>）；SCP 面板的路径在面板里单独选。</p>
          </header>

          <div class="card">
            <div class="field">
              <label>下载目录（lrzsz / sz 的默认落盘位置）</label>
              <div class="input-row">
                <input
                  v-model="prefs.download_dir"
                  placeholder="留空则每次询问"
                  spellcheck="false"
                />
                <button class="btn btn--sm" @click="pickDir('download_dir')">选择</button>
              </div>
            </div>
            <div class="field">
              <label>上传目录（rz 对话框的默认起始位置）</label>
              <div class="input-row">
                <input
                  v-model="prefs.upload_dir"
                  placeholder="留空则使用系统默认"
                  spellcheck="false"
                />
                <button class="btn btn--sm" @click="pickDir('upload_dir')">选择</button>
              </div>
            </div>
          </div>
        </section>

        <!-- 安全 -->
        <section v-show="activeTab === 'security'" class="pane">
          <header class="pane__head">
            <h3>安全</h3>
            <p>主机指纹校验策略、凭证加密实现与已信任主机清单。</p>
          </header>

          <div class="card">
            <div class="field">
              <label>主机指纹校验</label>
              <select v-model="prefs.host_key_policy">
                <option value="tofu">首次信任（推荐）</option>
                <option value="strict">严格校验</option>
                <option value="insecure">不校验（仅调试）</option>
              </select>
              <p class="field-hint">
                首次信任会在连接时记录服务端指纹；之后指纹变化将直接拒绝连接，防止中间人攻击。
              </p>
              <p v-if="prefs.host_key_policy === 'insecure'" class="field-hint warn">
                当前不校验主机指纹，任何中间人都能冒充服务端。仅限本地调试使用。
              </p>
            </div>
          </div>

          <div class="card">
            <div class="field">
              <label>凭证加密方式</label>
              <div class="kv">
                <span class="mono">{{ props.settings?.cipher_name || "—" }}</span>
                <span class="faint">
                  {{
                    props.settings?.cipher_name === "dpapi"
                      ? "由 Windows DPAPI 保护，绑定当前系统用户"
                      : "AES-256-GCM，密钥来自环境变量或本机派生"
                  }}
                </span>
              </div>
            </div>
          </div>

          <div class="card">
            <div class="card__head">
              <h4>已信任的主机</h4>
              <span class="chip">{{ Object.keys(knownHosts).length }}</span>
            </div>
            <div v-if="Object.keys(knownHosts).length === 0" class="field-hint">暂无记录</div>
            <div v-else class="known">
              <div v-for="(fp, addr) in knownHosts" :key="addr" class="known__row">
                <span class="mono truncate">{{ addr }}</span>
                <span class="mono faint truncate" :title="fp">{{ keySummary(fp) }}</span>
                <button class="icon-btn icon-btn--danger" title="忘记" @click="forgetHost(addr)">
                  <Icon name="x" :size="12" />
                </button>
              </div>
            </div>
          </div>
        </section>

        <!-- 同步 -->
        <section v-show="activeTab === 'sync'" class="pane">
          <header class="pane__head">
            <h3>GitHub 同步</h3>
            <p>主机、分组、收藏与密钥元数据在后台静默同步到私有 Gist；命令历史永不上传。</p>
          </header>

          <div class="card">
            <div class="card__head">
              <h4>账号</h4>
              <span :class="syncStatus?.logged_in ? 'chip chip--success' : 'chip'">
                {{ syncStatus?.logged_in ? "已登录" : "未登录" }}
              </span>
            </div>

            <template v-if="syncStatus?.logged_in">
              <div class="kv">
                <span class="dim">账号</span>
                <span class="mono">{{ syncStatus.login || "已登录" }}</span>
              </div>
              <div class="kv">
                <span class="dim">最后同步成功</span>
                <span :title="formatDateTime(syncStatus.last_success_at)">
                  {{ formatRelative(syncStatus.last_success_at) }}
                </span>
              </div>
              <div class="kv">
                <span class="dim">状态</span>
                <span>{{ syncStateText }}</span>
              </div>
              <p v-if="syncStatus.last_error" class="field-hint sync-error">
                最近错误：{{ syncStatus.last_error }}
              </p>
              <p v-if="syncStatus.rate_limited_until" class="field-hint">
                GitHub API 限流中，预计 {{ formatDateTime(syncStatus.rate_limited_until) }} 恢复；期间不会重复发起请求。
              </p>
              <div class="field">
                <label>同步 Gist ID（换设备时手动指定，留空则自动发现）</label>
                <div class="input-row">
                  <input v-model="gistId" spellcheck="false" placeholder="例如 0123456789abcdef" />
                  <button class="btn btn--sm" :disabled="syncBusy" @click="applyGistId">应用</button>
                </div>
              </div>
              <div class="sync-actions">
                <button class="btn btn--sm" :disabled="syncBusy" @click="syncNow">
                  <Icon name="refresh" :size="13" /> 立即同步
                </button>
                <button class="btn btn--sm" @click="logout">退出登录</button>
              </div>
            </template>
            <template v-else>
              <p v-if="syncStatus?.last_error" class="field-hint sync-error">
                {{ syncStatus.last_error }}
              </p>
              <p class="field-hint">
                登录后在后台静默同步主机、分组、收藏与密钥元数据到私有 Gist。命令历史始终不会上传；
                密码与私钥可在下方开启加密同步。GitHub 的 gist 权限可读写账号下所有 Gist，请知悉。
              </p>
              <div class="sync-actions">
                <button
                  class="btn btn--primary btn--sm"
                  :disabled="!!loginSession"
                  @click="startLogin"
                >
                  使用 GitHub 登录
                </button>
              </div>
            </template>

            <div v-if="loginSession && loginSession.status === 'pending'" class="login-box">
              <p class="login-box__text">在浏览器打开下方地址，输入验证码完成授权：</p>
              <div class="login-box__code">{{ loginSession.user_code }}</div>
              <div class="sync-actions">
                <button class="btn btn--sm" @click="openVerifyUrl">
                  <Icon name="link" :size="13" /> 打开授权页面
                </button>
                <button class="btn btn--sm" @click="copyLoginCode">
                  <Icon name="copy" :size="13" /> 复制验证码
                </button>
                <button class="btn btn--sm" @click="cancelLogin">取消</button>
              </div>
              <p class="field-hint">正在等待授权，完成后会自动关闭；授权码有效期 15 分钟。</p>
            </div>
          </div>

          <div class="card">
            <div class="card__head">
              <h4>凭证同步（端到端加密）</h4>
              <span :class="syncStatus?.has_sync_password ? 'chip chip--accent' : 'chip'">
                {{ syncStatus?.has_sync_password ? "口令已设置" : "口令未设置" }}
              </span>
            </div>
            <p class="field-hint">
              开启后，主机密码或私钥会先用下方口令加密，再随元数据上传到私有 Gist；
              命令历史与已知主机指纹永不上传。其他设备需输入相同口令才能解密，口令本身不会离开本机。
            </p>
            <p v-if="syncStatus?.secrets_locked" class="field-hint sync-error">
              远端包含加密凭证，但本机口令缺失或不正确；请设置正确口令后重试。远端密文不会被覆盖。
            </p>
            <div class="field">
              <label>设置 / 更新同步口令</label>
              <div class="input-row">
                <input
                  v-model="syncPassword"
                  type="password"
                  placeholder="输入新口令"
                  autocomplete="new-password"
                  spellcheck="false"
                  @keyup.enter="setSyncPassword"
                />
                <button
                  class="btn btn--sm"
                  :disabled="syncBusy || !syncPassword"
                  @click="setSyncPassword"
                >
                  {{ syncBusy ? "处理中…" : "应用" }}
                </button>
              </div>
            </div>
            <label class="checkbox">
              <input
                type="checkbox"
                :checked="!!syncStatus?.sync_passwords"
                :disabled="syncBusy"
                @change="toggleCredentialSync('password')"
              />
              同步主机密码（加密上传）
            </label>
            <label class="checkbox">
              <input
                type="checkbox"
                :checked="!!syncStatus?.sync_keys"
                :disabled="syncBusy"
                @change="toggleCredentialSync('key')"
              />
              同步密钥：私钥与 passphrase（加密上传）
            </label>
            <p class="field-hint">
              更新口令后，其他设备会提示重新输入；关闭开关只停止本机上传，不会删除远端已有的加密凭证。
            </p>
          </div>
        </section>

        <!-- 关于 -->
        <section v-show="activeTab === 'about'" class="pane">
          <header class="pane__head">
            <h3>关于</h3>
            <p>版本、运行平台与数据目录。数据目录里的 JSON 可直接备份。</p>
          </header>

          <div class="card">
            <div class="kv">
              <span class="dim">版本</span>
              <span class="mono">{{ props.settings?.version || "dev" }}</span>
            </div>
            <div class="kv">
              <span class="dim">平台</span>
              <span class="mono">{{ props.settings?.platform || "—" }}</span>
            </div>
            <div class="kv">
              <span class="dim">数据目录</span>
              <span class="mono truncate" :title="props.settings?.data_dir">
                {{ props.settings?.data_dir || "—" }}
              </span>
            </div>
            <div class="kv">
              <span class="dim">仓库</span>
              <button class="about__repo mono" title="在浏览器中打开 GitHub 仓库" @click="openRepo">
                <Icon name="link" :size="12" />
                {{ ws.info?.repository || "https://github.com/xywendz/terminal-fly" }}
              </button>
            </div>
          </div>

          <UpdateProgress :current-version="props.settings?.version || ''" />
        </section>
      </div>
    </div>

    <template #footer>
      <span v-if="dirty" class="foot-hint">有未保存的更改</span>
      <button v-if="dirty" class="btn btn--ghost btn--sm foot-revert" @click="revert">还原</button>
      <button class="btn" @click="emit('close')">取消</button>
      <button class="btn btn--primary" :disabled="saving || !dirty" @click="save">
        {{ saving ? "保存中…" : "保存设置" }}
      </button>
    </template>
  </Modal>
</template>

<style scoped>
/* Modal 默认给 body 加了内边距并整体滚动；设置页要"左栏固定 + 右栏滚动"，这里改掉。 */
:global(.modal__body.settings-body) {
  display: flex;
  padding: 0;
  overflow: hidden;
}

.settings {
  display: flex;
  flex: 1;
  min-width: 0;
  height: min(560px, calc(100vh - 240px));
  min-height: 380px;
}

.settings__nav {
  display: flex;
  flex-direction: column;
  gap: 2px;
  width: 168px;
  flex-shrink: 0;
  padding: 10px 8px;
  border-right: 1px solid var(--border);
  background: var(--panel-2);
}

.settings__tab {
  position: relative;
  display: flex;
  align-items: center;
  gap: 8px;
  height: 32px;
  padding: 0 10px;
  border-radius: var(--radius-sm);
  color: var(--text-dim);
  font-size: 12.5px;
  text-align: left;
  transition: background 0.12s ease, color 0.12s ease;
}

.settings__tab:hover {
  background: var(--panel-3);
  color: var(--text);
}

.settings__tab--active,
.settings__tab--active:hover {
  background: var(--accent-soft);
  color: var(--accent);
  font-weight: 600;
}

.settings__tab-label {
  flex: 1;
  min-width: 0;
}

.settings__dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--accent);
  flex-shrink: 0;
}

.settings__dot--danger {
  background: var(--danger);
}

.settings__content {
  flex: 1;
  min-width: 0;
  overflow-y: auto;
  padding: 16px 18px 20px;
}

.pane {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.pane__head h3 {
  margin: 0;
  font-size: 14px;
  font-weight: 600;
}

.pane__head p {
  margin: 4px 0 0;
  font-size: 11.5px;
  line-height: 1.5;
  color: var(--text-faint);
}

.pane__head code {
  padding: 1px 4px;
  border-radius: 4px;
  background: var(--panel-2);
  font-family: var(--font-mono);
  font-size: 11px;
}

.card {
  display: flex;
  flex-direction: column;
  gap: 11px;
  padding: 13px 14px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--panel);
}

.card__head {
  display: flex;
  align-items: center;
  gap: 8px;
}

.card__head h4 {
  margin: 0;
  flex: 1;
  min-width: 0;
  font-size: 12.5px;
  font-weight: 600;
  color: var(--text);
}

.seg {
  display: inline-flex;
  align-self: flex-start;
  padding: 2px;
  border-radius: var(--radius-sm);
  background: var(--panel-2);
  border: 1px solid var(--border);
}

.seg__item {
  padding: 4px 12px;
  border-radius: 4px;
  font-size: 12px;
  color: var(--text-dim);
  transition: background 0.12s ease, color 0.12s ease;
}

.seg__item:hover {
  color: var(--text);
}

.seg__item--active,
.seg__item--active:hover {
  background: var(--panel);
  color: var(--accent);
  font-weight: 600;
  box-shadow: var(--shadow-sm);
}

.input-row {
  display: flex;
  gap: 7px;
}

.input-row > input {
  flex: 1;
  min-width: 0;
}

.kv {
  display: flex;
  align-items: center;
  gap: 10px;
  font-size: 12px;
  min-width: 0;
}

.kv > span:first-child {
  width: 76px;
  flex-shrink: 0;
}

.sync-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 7px;
}

.sync-error {
  color: var(--danger);
}

.warn {
  color: var(--warning);
}

.login-box {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 12px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--panel-2);
}

.login-box__text {
  margin: 0;
  font-size: 12px;
}

.login-box__code {
  align-self: flex-start;
  padding: 6px 12px;
  border-radius: var(--radius-sm, 6px);
  background: var(--panel);
  border: 1px solid var(--border);
  font-family: var(--font-mono);
  font-size: 18px;
  letter-spacing: 0.12em;
}

.known {
  display: flex;
  flex-direction: column;
  gap: 3px;
  max-height: 180px;
  overflow-y: auto;
}

.known__row {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 4px 8px;
  border-radius: var(--radius-sm);
  background: var(--panel-2);
  font-size: 11.5px;
}

.known__row > span:first-child {
  flex: 1;
  min-width: 0;
}

.known__row > span:nth-child(2) {
  max-width: 130px;
}

.about__repo {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  min-width: 0;
  padding: 0;
  color: var(--accent);
  font-size: 11.5px;
  text-align: left;
}

.about__repo:hover {
  text-decoration: underline;
}

.foot-hint {
  margin-right: auto;
  font-size: 11.5px;
  color: var(--warning);
}

.foot-revert {
  margin-right: 2px;
}
</style>
