<script setup lang="ts">
import { computed, onMounted, ref, watch } from "vue";

import { api, toAppError } from "../api/client";
import type {
  Command,
  CommandInput,
  FavoritesDoc,
  Folder,
  Preferences,
} from "../api/types";
import { confirmAction } from "../stores/confirm";
import { useToastStore } from "../stores/toast";
import { formatDateTime, formatRelative, hasRealTime } from "../utils/format";
import Icon from "./ui/Icon.vue";
import Modal from "./ui/Modal.vue";

const props = defineProps<{
  preferences: Preferences | null;
  hasSession: boolean;
  active: boolean;
  /** 后端同步落地后递增，触发重新读取收藏。 */
  refreshKey?: number;
}>();

const emit = defineEmits<{ send: [command: string, execute: boolean] }>();

const toast = useToastStore();
const doc = ref<FavoritesDoc>({ folders: [], commands: [] });
// "*" 表示全部收藏，"" 表示未分类，其余为目录 ID。
const selected = ref<string>("*");
const keyword = ref("");
const loading = ref(false);

const editorOpen = ref(false);
const editor = ref<CommandInput>(blankCommand());
const folderDialogOpen = ref(false);
const folderName = ref("");
const folderParent = ref("");
const renameOpen = ref(false);
const renameTarget = ref<Folder | null>(null);
const renameName = ref("");

/**
 * 编辑器的空表单。
 *
 * 用 CommandInput 而不是 Command：时间戳与 usage_count 由服务端维护，
 * 前端提交空字符串会被 Wails 的 time.Time 解码器拒绝
 * （"parsing time \"\" as RFC3339"）。
 */
function blankCommand(): CommandInput {
  return {
    id: "",
    name: "",
    command: "",
    description: "",
    folder_id: "",
    host_id: "",
    tags: [],
  };
}

/** 把已保存的收藏裁剪成可提交的形状。 */
function toInput(command: Command): CommandInput {
  return {
    id: command.id,
    name: command.name,
    command: command.command,
    description: command.description,
    folder_id: command.folder_id,
    host_id: command.host_id,
    tags: [...(command.tags ?? [])],
  };
}

async function reload() {
  loading.value = true;
  try {
    doc.value = await api.listFavorites();
  } catch (err) {
    toast.error(toAppError(err).message);
  } finally {
    loading.value = false;
  }
}

onMounted(reload);
watch(() => props.active, (active) => active && reload());
watch(() => props.refreshKey, () => void reload());

/** 构建目录树（两级以上嵌套也能正确渲染）。 */
interface FolderNode extends Folder {
  children: FolderNode[];
  count: number;
}

const tree = computed<FolderNode[]>(() => {
  const nodes = new Map<string, FolderNode>();
  for (const folder of doc.value.folders) {
    nodes.set(folder.id, { ...folder, children: [], count: 0 });
  }
  const roots: FolderNode[] = [];
  for (const node of nodes.values()) {
    const parent = node.parent_id ? nodes.get(node.parent_id) : undefined;
    if (parent) parent.children.push(node);
    else roots.push(node);
  }
  // 统计每个目录下的命令数（含子目录）。
  const countFor = (id: string): number => {
    let n = doc.value.commands.filter((c) => c.folder_id === id).length;
    for (const child of nodes.get(id)?.children ?? []) n += countFor(child.id);
    return n;
  };
  for (const node of nodes.values()) node.count = countFor(node.id);
  const sortNodes = (list: FolderNode[]) => {
    list.sort((a, b) => a.name.localeCompare(b.name, "zh-CN"));
    list.forEach((n) => sortNodes(n.children));
  };
  sortNodes(roots);
  return roots;
});

const uncategorizedCount = computed(
  () => doc.value.commands.filter((c) => !c.folder_id).length,
);

/** 目录树拍平为下拉项；缩进只体现层级，筛选仍按真实 folder_id。 */
const folderOptions = computed(() => {
  const out: { id: string; label: string }[] = [];
  const walk = (nodes: FolderNode[], depth: number) => {
    for (const node of nodes) {
      out.push({
        id: node.id,
        label: `${"　".repeat(depth)}${node.name}（${node.count}）`,
      });
      walk(node.children, depth + 1);
    }
  };
  walk(tree.value, 0);
  return out;
});

const selectedFolder = computed(
  () => doc.value.folders.find((f) => f.id === selected.value) ?? null,
);

const visibleCommands = computed(() => {
  const kw = keyword.value.trim().toLowerCase();
  return doc.value.commands.filter((cmd) => {
    if (selected.value === "") {
      if (cmd.folder_id) return false;
    } else if (selected.value !== "*") {
      if (cmd.folder_id !== selected.value) return false;
    }
    if (!kw) return true;
    return `${cmd.name} ${cmd.command} ${cmd.description ?? ""}`
      .toLowerCase()
      .includes(kw);
  });
});

const selectedFolderName = computed(() => {
  if (selected.value === "*") return "全部收藏";
  if (selected.value === "") return "未分类";
  return doc.value.folders.find((f) => f.id === selected.value)?.name ?? "收藏";
});

function openEditor(command?: Command) {
  editor.value = command ? toInput(command) : blankCommand();
  if (!command) {
    editor.value.folder_id =
      selected.value !== "*" && selected.value !== "" ? selected.value : "";
  }
  editorOpen.value = true;
}

async function saveCommand() {
  try {
    await api.saveCommand({ ...editor.value, tags: editor.value.tags ?? [] });
    editorOpen.value = false;
    await reload();
    toast.success("收藏已保存");
  } catch (err) {
    toast.error(toAppError(err).message);
  }
}

async function removeCommand(cmd: Command) {
  const ok = await confirmAction({
    title: "删除收藏",
    message: `确定删除「${cmd.name}」吗？`,
    danger: true,
    confirmText: "删除",
  });
  if (!ok) return;
  try {
    await api.deleteCommand(cmd.id);
    if (expandedId.value === cmd.id) expandedId.value = null;
    await reload();
  } catch (err) {
    toast.error(toAppError(err).message);
  }
}

async function createFolder() {
  try {
    const folder = await api.createFolder(folderName.value, folderParent.value);
    folderDialogOpen.value = false;
    folderName.value = "";
    folderParent.value = "";
    await reload();
    selected.value = folder.id;
  } catch (err) {
    toast.error(toAppError(err).message);
  }
}

async function removeFolder(folder: Folder) {
  const ok = await confirmAction({
    title: "删除目录",
    message: `确定删除目录「${folder.name}」及其子目录吗？`,
    detail: "目录内的命令不会被删除，会自动移动到「未分类」。",
    danger: true,
    confirmText: "删除",
  });
  if (!ok) return;
  try {
    const res = await api.deleteFolder(folder.id);
    if (res.moved_commands > 0) {
      toast.info(`${res.moved_commands} 条命令已移动到未分类`);
    }
    if (selected.value === folder.id) selected.value = "*";
    await reload();
  } catch (err) {
    toast.error(toAppError(err).message);
  }
}

/** 与主机分组重命名保持一致：用 Modal 而不是浏览器 prompt。 */
function openRenameFolder(folder: Folder) {
  renameTarget.value = folder;
  renameName.value = folder.name;
  renameOpen.value = true;
}

async function submitRenameFolder() {
  const folder = renameTarget.value;
  const next = renameName.value.trim();
  if (!folder || !next || next === folder.name) return;
  try {
    await api.renameFolder(folder.id, next);
    renameOpen.value = false;
    await reload();
    toast.success("目录已重命名");
  } catch (err) {
    toast.error(toAppError(err).message);
  }
}

async function run(cmd: Command, execute: boolean) {
  if (!props.hasSession) {
    toast.warning("请先打开一个终端会话");
    return;
  }
  emit("send", cmd.command, execute);
  void api.touchCommand(cmd.id).catch(() => undefined);
}

/** 展开的条目 ID；点击条目只展开/收起，不再直接向终端发送命令。 */
const expandedId = ref<string | null>(null);

function toggleExpand(cmd: Command) {
  expandedId.value = expandedId.value === cmd.id ? null : cmd.id;
}

function folderNameOf(cmd: Command): string {
  if (!cmd.folder_id) return "未分类";
  return doc.value.folders.find((f) => f.id === cmd.folder_id)?.name ?? "未分类";
}

function openFolderDialog(parentId = "") {
  folderParent.value = parentId;
  folderName.value = "";
  folderDialogOpen.value = true;
}

async function copyCommand(cmd: Command) {
  try {
    await navigator.clipboard.writeText(cmd.command);
    toast.success("命令已复制");
  } catch {
    toast.error("复制失败");
  }
}
</script>

<template>
  <section class="fav">
    <header class="panel-header">
      <Icon name="star" :size="15" class="dim" />
      <span class="panel-title">命令收藏</span>
      <span class="chip">{{ doc.commands.length }}</span>
      <div class="fav__search">
        <Icon name="search" :size="13" />
        <input v-model="keyword" placeholder="搜索命令" spellcheck="false" />
      </div>
      <button
        class="icon-btn"
        title="重新读取收藏目录与命令（不会重载页面）"
        :disabled="loading"
        @click="reload"
      >
        <Icon name="refresh" :size="13" />
      </button>
      <button class="btn btn--primary btn--sm" title="收藏命令" @click="openEditor()">
        <Icon name="plus" :size="13" /> 新建
      </button>
    </header>

    <!-- 目录筛选改为下拉框，默认「全部收藏」；目录管理收成旁边的三个图标按钮。 -->
    <div class="fav__filter">
      <Icon name="folder" :size="13" class="dim" />
      <select v-model="selected" class="fav__folder-select" title="按目录筛选">
        <option value="*">全部收藏（{{ doc.commands.length }}）</option>
        <option value="">未分类（{{ uncategorizedCount }}）</option>
        <option v-for="opt in folderOptions" :key="opt.id" :value="opt.id">{{ opt.label }}</option>
      </select>
      <button
        class="icon-btn"
        :title="selectedFolder ? '在所选目录下新建子目录' : '新建根目录'"
        @click="openFolderDialog(selectedFolder?.id ?? '')"
      >
        <Icon name="folder-plus" :size="13" />
      </button>
      <template v-if="selectedFolder">
        <button class="icon-btn" title="重命名目录" @click="openRenameFolder(selectedFolder)">
          <Icon name="edit" :size="13" />
        </button>
        <button class="icon-btn icon-btn--danger" title="删除目录" @click="removeFolder(selectedFolder)">
          <Icon name="trash" :size="13" />
        </button>
      </template>
    </div>

    <div class="fav__body">
      <div class="fav__list">
        <div class="fav__list-head">
          <span class="dim">{{ selectedFolderName }}</span>
          <span class="faint">{{ visibleCommands.length }} 条</span>
        </div>

        <div v-if="visibleCommands.length === 0" class="empty">
          <Icon name="star" :size="20" />
          <p>这里还没有收藏<br />在终端里选中命令后点击右上角「收藏命令」</p>
        </div>

        <div
          v-for="cmd in visibleCommands"
          :key="cmd.id"
          class="cmd"
          :class="{ 'cmd--expanded': expandedId === cmd.id }"
          @click="toggleExpand(cmd)"
        >
          <div class="cmd__row">
            <div class="cmd__main">
              <div class="cmd__title">
                <Icon
                  :name="expandedId === cmd.id ? 'chevron-down' : 'chevron-right'"
                  :size="12"
                  class="cmd__chevron"
                />
                <strong class="truncate">{{ cmd.name }}</strong>
                <span v-if="cmd.usage_count > 0" class="chip">{{ cmd.usage_count }} 次</span>
              </div>
              <code class="cmd__code truncate">{{ cmd.command }}</code>
              <div
                v-if="cmd.description && expandedId !== cmd.id"
                class="cmd__desc faint truncate"
              >{{ cmd.description }}</div>
            </div>
            <div class="cmd__side">
              <div class="cmd__actions">
                <button class="icon-btn" title="编辑" @click.stop="openEditor(cmd)">
                  <Icon name="edit" :size="15" />
                </button>
                <button class="icon-btn" title="复制" @click.stop="copyCommand(cmd)">
                  <Icon name="copy" :size="15" />
                </button>
                <button class="icon-btn icon-btn--danger" title="删除" @click.stop="removeCommand(cmd)">
                  <Icon name="trash" :size="15" />
                </button>
              </div>
            </div>
          </div>
          <div v-if="expandedId === cmd.id" class="cmd__detail" @click.stop>
            <pre class="cmd__full-code">{{ cmd.command }}</pre>
            <p v-if="cmd.description" class="cmd__full-desc">{{ cmd.description }}</p>
            <div class="cmd__meta">
              <span class="chip">{{ folderNameOf(cmd) }}</span>
              <span v-if="cmd.usage_count > 0" class="faint">使用 {{ cmd.usage_count }} 次</span>
              <span
                v-if="hasRealTime(cmd.last_used_at)"
                class="faint"
                :title="formatDateTime(cmd.last_used_at)"
              >最近使用 {{ formatRelative(cmd.last_used_at) }}</span>
            </div>
            <div v-if="cmd.tags?.length" class="cmd__tags">
              <span v-for="tag in cmd.tags" :key="tag" class="chip">{{ tag }}</span>
            </div>
            <div class="cmd__detail-actions">
              <button class="btn btn--sm" @click="run(cmd, false)">
                <Icon name="arrow-left" :size="13" /> 插入到终端
              </button>
              <button class="btn btn--sm btn--primary" @click="run(cmd, true)">
                <Icon name="play" :size="13" /> 执行
              </button>
            </div>
          </div>
        </div>
      </div>
    </div>

    <Modal
      :open="editorOpen"
      :title="editor.id ? '编辑收藏' : '收藏命令'"
      width="520px"
      @close="editorOpen = false"
    >
      <div class="form">
        <div class="field">
          <label>名称 *</label>
          <input v-model="editor.name" placeholder="例如：查看磁盘占用" spellcheck="false" />
        </div>
        <div class="field">
          <label>命令 *</label>
          <textarea v-model="editor.command" rows="3" class="mono" placeholder="df -h" spellcheck="false" />
        </div>
        <div class="field-row">
          <div class="field">
            <label>目录</label>
            <select v-model="editor.folder_id">
              <option value="">未分类</option>
              <option v-for="f in doc.folders" :key="f.id" :value="f.id">{{ f.name }}</option>
            </select>
          </div>
          <div class="field">
            <label>说明</label>
            <input v-model="editor.description" placeholder="可选" spellcheck="false" />
          </div>
        </div>
      </div>
      <template #footer>
        <button class="btn" @click="editorOpen = false">取消</button>
        <button class="btn btn--primary" @click="saveCommand">保存</button>
      </template>
    </Modal>

    <Modal :open="folderDialogOpen" title="新建目录" width="400px" @close="folderDialogOpen = false">
      <div class="field">
        <label>目录名称 *</label>
        <input v-model="folderName" placeholder="例如：日志排查" spellcheck="false" @keyup.enter="createFolder" />
      </div>
      <template #footer>
        <button class="btn" @click="folderDialogOpen = false">取消</button>
        <button class="btn btn--primary" :disabled="!folderName.trim()" @click="createFolder">创建</button>
      </template>
    </Modal>

    <Modal
      :open="renameOpen"
      title="重命名目录"
      :subtitle="`原名称：${renameTarget?.name ?? ''}`"
      width="400px"
      @close="renameOpen = false"
    >
      <div class="field">
        <label>新名称 *</label>
        <input v-model="renameName" placeholder="例如：日志排查" spellcheck="false" @keyup.enter="submitRenameFolder" />
      </div>
      <template #footer>
        <button class="btn" @click="renameOpen = false">取消</button>
        <button
          class="btn btn--primary"
          :disabled="!renameName.trim() || renameName.trim() === renameTarget?.name"
          @click="submitRenameFolder"
        >
          确定
        </button>
      </template>
    </Modal>
  </section>
</template>

<style scoped>
.fav {
  flex: 1;
  display: flex;
  flex-direction: column;
  min-width: 0;
  /* 与历史面板同理：不限制最小高度会被内容撑高，右栏无法滚动。 */
  min-height: 0;
  background: var(--bg);
}

/* 右栏较窄，头部只留标题、数量、搜索和两个紧凑操作。 */
.fav .panel-header {
  gap: 6px;
  padding: 9px 10px;
}

.fav .panel-header .icon-btn:disabled {
  opacity: 0.4;
  cursor: not-allowed;
}

.fav__search {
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

.fav__search input {
  border: none;
  background: none;
  padding: 0;
  width: 100%;
  min-width: 0;
  font-size: 12px;
}

.fav__search input:focus {
  box-shadow: none;
}

/* 目录筛选行：下拉框占满剩余宽度，右侧三个图标管理当前目录。 */
.fav__filter {
  display: flex;
  align-items: center;
  gap: 5px;
  flex-shrink: 0;
  padding: 7px 10px;
  border-bottom: 1px solid var(--border);
}

.fav__folder-select {
  flex: 1;
  min-width: 0;
  height: 26px;
  padding: 0 6px;
  font-size: 12px;
}

.fav__filter .icon-btn {
  width: 22px;
  height: 22px;
}

.fav__body {
  flex: 1;
  display: flex;
  min-height: 0;
}

.fav__list {
  flex: 1;
  overflow-y: auto;
  padding: 8px 8px 12px;
  min-width: 0;
  min-height: 0;
}

.fav__list-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0 2px 8px;
  font-size: 11.5px;
}

.cmd {
  display: flex;
  flex-direction: column;
  padding: 7px 8px;
  margin-bottom: 6px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--panel);
  cursor: pointer;
  transition: border-color 0.12s ease, box-shadow 0.12s ease;
}

.cmd:hover,
.cmd--expanded {
  border-color: var(--accent);
  box-shadow: var(--shadow-sm);
}

.cmd__row {
  display: flex;
  align-items: center;
  gap: 6px;
}

.cmd__main {
  flex: 1;
  min-width: 0;
}

.cmd__title {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12.5px;
  margin-bottom: 2px;
}

.cmd__chevron {
  flex-shrink: 0;
  color: var(--text-faint);
}

.cmd__code {
  display: block;
  font-family: var(--font-mono);
  font-size: 11.5px;
  color: var(--accent);
  background: var(--accent-soft);
  padding: 2px 6px;
  border-radius: 4px;
  width: fit-content;
  max-width: 100%;
}

.cmd__desc {
  font-size: 11.5px;
  margin-top: 3px;
}

.cmd__side {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-shrink: 0;
}

.cmd__actions {
  display: flex;
  gap: 2px;
  opacity: 0;
  transition: opacity 0.12s ease;
}

.cmd:hover .cmd__actions,
.cmd--expanded .cmd__actions {
  opacity: 1;
}

/* 右侧操作按钮适度放大，便于点击。 */
.cmd__actions .icon-btn {
  width: 26px;
  height: 26px;
}

.cmd__detail {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin-top: 8px;
  padding-top: 8px;
  border-top: 1px dashed var(--border);
  cursor: default;
  /* 全局禁用了文本选择，展开的命令内容需要支持鼠标拖选复制。 */
  user-select: text;
}

.cmd__full-code {
  margin: 0;
  padding: 8px 10px;
  border-radius: var(--radius-sm);
  background: var(--accent-soft);
  color: var(--accent);
  font-family: var(--font-mono);
  font-size: 12px;
  line-height: 1.5;
  white-space: pre-wrap;
  word-break: break-all;
  cursor: text;
  user-select: text;
}

.cmd__full-desc {
  margin: 0;
  font-size: 12px;
  line-height: 1.5;
  color: var(--text-dim);
  white-space: pre-wrap;
  word-break: break-word;
  cursor: text;
  user-select: text;
}

.cmd__meta,
.cmd__tags {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  font-size: 11px;
}

.cmd__detail-actions {
  display: flex;
  gap: 6px;
}

.form {
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.field-row {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 12px;
}
</style>
