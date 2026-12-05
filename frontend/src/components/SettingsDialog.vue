<script setup lang="ts">
import { Browser, Dialogs } from "@wailsio/runtime";
import { ref, watch } from "vue";

import { api, requestUpdateCheck, toAppError } from "../api/client";
import type { HostKeyPolicy, Preferences, Settings } from "../api/types";
import { confirmAction } from "../stores/confirm";
import { useToastStore } from "../stores/toast";
import { useWorkspaceStore } from "../stores/workspace";
import Icon from "./ui/Icon.vue";
import Modal from "./ui/Modal.vue";

const ws = useWorkspaceStore();

const props = defineProps<{ open: boolean; settings: Settings | null }>();
const emit = defineEmits<{ close: []; saved: [prefs: Preferences] }>();

const toast = useToastStore();
const prefs = ref<Preferences | null>(null);
const saving = ref(false);
const knownHosts = ref<Record<string, string>>({});

watch(
  () => props.open,
  async (open) => {
    if (!open) return;
    prefs.value = props.settings ? { ...props.settings.preferences } : null;
    try {
      knownHosts.value = await api.knownHosts();
    } catch {
      knownHosts.value = {};
    }
  },
);

async function save() {
  if (!prefs.value) return;
  saving.value = true;
  try {
    const saved = await api.savePreferences(prefs.value);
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
  <Modal :open="props.open" title="设置" width="640px" @close="emit('close')">
    <div v-if="prefs" class="settings">
      <section class="sect">
        <h3>外观</h3>
        <div class="field-row">
          <div class="field">
            <label>主题</label>
            <select v-model="prefs.theme">
              <option value="system">跟随系统</option>
              <option value="light">浅色</option>
              <option value="dark">深色</option>
            </select>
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
        <div class="field">
          <label>字体</label>
          <input v-model="prefs.font_family" spellcheck="false" />
        </div>
        <div class="field-row">
          <div class="field">
            <label>字号</label>
            <input v-model.number="prefs.font_size" type="number" min="8" max="40" />
          </div>
          <div class="field">
            <label>行高</label>
            <input v-model.number="prefs.line_height" type="number" min="1" max="3" step="0.05" />
          </div>
        </div>
        <div class="field-row">
          <div class="field">
            <label>回滚行数</label>
            <input v-model.number="prefs.scrollback" type="number" min="200" max="200000" step="500" />
          </div>
          <div class="field">
            <label>历史条数上限</label>
            <input v-model.number="prefs.history_limit" type="number" min="100" max="100000" step="100" />
          </div>
        </div>
      </section>

      <section class="sect">
        <h3>行为</h3>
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
        <div class="field">
          <label>点击收藏命令时</label>
          <select v-model="prefs.click_behavior">
            <option value="insert">插入到终端（不执行）</option>
            <option value="execute">直接执行</option>
          </select>
        </div>
      </section>

      <section class="sect">
        <h3>文件传输</h3>
        <div class="field">
          <label>下载目录（lrzsz / sz 的默认落盘位置）</label>
          <div class="input-row">
            <input v-model="prefs.download_dir" placeholder="留空则每次询问" spellcheck="false" />
            <button class="btn btn--sm" @click="pickDir('download_dir')">选择</button>
          </div>
        </div>
        <div class="field">
          <label>上传目录（rz 对话框的默认起始位置）</label>
          <div class="input-row">
            <input v-model="prefs.upload_dir" placeholder="留空则使用系统默认" spellcheck="false" />
            <button class="btn btn--sm" @click="pickDir('upload_dir')">选择</button>
          </div>
        </div>
      </section>

      <section class="sect">
        <h3>安全</h3>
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
        </div>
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
        <div class="field">
          <label>已信任的主机（{{ Object.keys(knownHosts).length }}）</label>
          <div v-if="Object.keys(knownHosts).length === 0" class="field-hint">暂无记录</div>
          <div v-else class="known">
            <div v-for="(fp, addr) in knownHosts" :key="addr" class="known__row">
              <span class="mono truncate">{{ addr }}</span>
              <span class="mono faint truncate">{{ fp.split(' ')[0] }}</span>
              <button class="icon-btn icon-btn--danger" title="忘记" @click="forgetHost(addr)">
                <Icon name="x" :size="12" />
              </button>
            </div>
          </div>
        </div>
      </section>

      <section class="sect">
        <h3>关于</h3>
        <div class="about">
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
            <span class="mono truncate">{{ props.settings?.data_dir || "—" }}</span>
          </div>
          <div class="kv">
            <span class="dim">仓库</span>
            <button class="about__repo mono" title="在浏览器中打开 GitHub 仓库" @click="openRepo">
              <Icon name="link" :size="12" />
              {{ ws.info?.repository || "https://github.com/xywendz/terminal-fly" }}
            </button>
          </div>
          <button class="btn btn--sm" @click="requestUpdateCheck">
            <Icon name="refresh" :size="13" /> 检查更新
          </button>
        </div>
      </section>
    </div>

    <template #footer>
      <button class="btn" @click="emit('close')">取消</button>
      <button class="btn btn--primary" :disabled="saving" @click="save">
        {{ saving ? "保存中…" : "保存设置" }}
      </button>
    </template>
  </Modal>
</template>

<style scoped>
.settings {
  display: flex;
  flex-direction: column;
  gap: 18px;
}

.sect {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.sect h3 {
  margin: 0;
  font-size: 12px;
  font-weight: 600;
  letter-spacing: 0.04em;
  text-transform: uppercase;
  color: var(--text-faint);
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
}

.known {
  display: flex;
  flex-direction: column;
  gap: 3px;
  max-height: 150px;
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

.about {
  display: flex;
  flex-direction: column;
  gap: 7px;
  align-items: flex-start;
}

.about .kv {
  width: 100%;
}

.about .kv span:first-child {
  width: 68px;
  flex-shrink: 0;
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
</style>
