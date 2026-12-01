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
}>();

const emit = defineEmits<{ send: [command: string, execute: boolean] }>();

const toast = useToastStore();
const doc = ref<FavoritesDoc>({ folders: [], commands: [] });
const selected = ref<string>("*");
const keyword = ref("");
const expanded = ref<Set<string>>(new Set());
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

function toggle(id: string) {
  const next = new Set(expanded.value);
  if (next.has(id)) next.delete(id);
  else next.add(id);
  expanded.value = next;
}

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
    expanded.value.add(folder.parent_id || folder.id);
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

function onCommandClick(cmd: Command) {
  const execute = props.preferences?.click_behavior === "execute";
  void run(cmd, execute);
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
      <div class="spacer" />
      <div class="fav__search">
        <Icon name="search" :size="13" />
        <input v-model="keyword" placeholder="搜索命令" spellcheck="false" />
      </div>
      <button
        class="btn btn--sm"
        title="重新读取收藏目录与命令（不会重载页面）"
        :disabled="loading"
        @click="reload"
      >
        <Icon name="refresh" :size="13" /> 刷新
      </button>
      <button class="btn btn--primary btn--sm" @click="openEditor()">
        <Icon name="plus" :size="13" /> 收藏命令
      </button>
    </header>

    <div class="fav__body">
      <aside class="fav__tree">
        <div class="fav__tree-head">
          <span>分类</span>
          <div class="spacer" />
          <button class="icon-btn" title="新建目录" @click="openFolderDialog()">
            <Icon name="folder-plus" :size="13" />
          </button>
        </div>

        <button class="tree-item" :class="{ 'tree-item--active': selected === '*' }" @click="selected = '*'">
          <Icon name="star" :size="13" />
          <span class="truncate">全部收藏</span>
          <span class="tree-item__count">{{ doc.commands.length }}</span>
        </button>
        <button class="tree-item" :class="{ 'tree-item--active': selected === '' }" @click="selected = ''">
          <Icon name="file" :size="13" />
          <span class="truncate">未分类</span>
          <span class="tree-item__count">{{ uncategorizedCount }}</span>
        </button>

        <div class="tree-sep" />

        <template v-for="node in tree" :key="node.id">
          <div class="tree-row">
            <button
              class="tree-toggle"
              :class="{ 'tree-toggle--open': expanded.has(node.id) }"
              @click="toggle(node.id)"
            >
              <Icon name="chevron-right" :size="11" />
            </button>
            <button
              class="tree-item tree-item--folder"
              :class="{ 'tree-item--active': selected === node.id }"
              @click="selected = node.id"
              @dblclick="toggle(node.id)"
            >
              <Icon name="folder" :size="13" />
              <span class="truncate">{{ node.name }}</span>
              <span class="tree-item__count">{{ node.count }}</span>
            </button>
            <div class="tree-actions">
              <button class="icon-btn" title="新建子目录" @click.stop="openFolderDialog(node.id)">
                <Icon name="plus" :size="11" />
              </button>
              <button class="icon-btn" title="重命名" @click.stop="openRenameFolder(node)">
                <Icon name="edit" :size="11" />
              </button>
              <button class="icon-btn icon-btn--danger" title="删除" @click.stop="removeFolder(node)">
                <Icon name="trash" :size="11" />
              </button>
            </div>
          </div>

          <template v-if="expanded.has(node.id)">
            <div v-for="child in node.children" :key="child.id" class="tree-row tree-row--child">
              <button
                class="tree-item tree-item--folder"
                :class="{ 'tree-item--active': selected === child.id }"
                @click="selected = child.id"
              >
                <Icon name="folder" :size="13" />
                <span class="truncate">{{ child.name }}</span>
                <span class="tree-item__count">{{ child.count }}</span>
              </button>
              <div class="tree-actions">
                <button class="icon-btn" title="新建子目录" @click.stop="openFolderDialog(child.id)">
                  <Icon name="plus" :size="11" />
                </button>
                <button class="icon-btn" title="重命名" @click.stop="openRenameFolder(child)">
                  <Icon name="edit" :size="11" />
                </button>
                <button class="icon-btn icon-btn--danger" title="删除" @click.stop="removeFolder(child)">
                  <Icon name="trash" :size="11" />
                </button>
              </div>
            </div>
          </template>
        </template>
      </aside>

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
          @click="onCommandClick(cmd)"
          @dblclick="run(cmd, true)"
        >
          <div class="cmd__main">
            <div class="cmd__title">
              <strong class="truncate">{{ cmd.name }}</strong>
              <span v-if="cmd.usage_count > 0" class="chip">{{ cmd.usage_count }} 次</span>
            </div>
            <code class="cmd__code truncate">{{ cmd.command }}</code>
            <div v-if="cmd.description" class="cmd__desc faint truncate">{{ cmd.description }}</div>
          </div>
          <div class="cmd__side">
            <span
              v-if="hasRealTime(cmd.last_used_at)"
              class="faint cmd__time"
              :title="formatDateTime(cmd.last_used_at)"
            >{{ formatRelative(cmd.last_used_at) }}</span>
            <div class="cmd__actions">
              <button class="icon-btn" title="插入到终端" @click.stop="run(cmd, false)">
                <Icon name="arrow-left" :size="13" />
              </button>
              <button class="icon-btn" title="执行" @click.stop="run(cmd, true)">
                <Icon name="play" :size="13" />
              </button>
              <button class="icon-btn" title="复制" @click.stop="copyCommand(cmd)">
                <Icon name="copy" :size="13" />
              </button>
              <button class="icon-btn" title="编辑" @click.stop="openEditor(cmd)">
                <Icon name="edit" :size="13" />
              </button>
              <button class="icon-btn icon-btn--danger" title="删除" @click.stop="removeCommand(cmd)">
                <Icon name="trash" :size="13" />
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
  background: var(--bg);
}

.spacer {
  flex: 1;
}

.fav__search {
  display: flex;
  align-items: center;
  gap: 6px;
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
  width: 150px;
  font-size: 12px;
}

.fav__search input:focus {
  box-shadow: none;
}

.fav__body {
  flex: 1;
  display: flex;
  min-height: 0;
}

.fav__tree {
  width: 208px;
  flex-shrink: 0;
  padding: 8px 6px;
  overflow-y: auto;
  border-right: 1px solid var(--border);
  background: var(--bg-elevated);
}

.fav__tree-head {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 0 6px 5px;
  font-size: 10.5px;
  font-weight: 600;
  letter-spacing: 0.04em;
  color: var(--text-faint);
}

.fav__tree-head .icon-btn {
  width: 22px;
  height: 22px;
  margin-right: -2px;
}

.fav__tree .spacer {
  flex: 1;
}

.tree-row {
  display: flex;
  align-items: center;
  gap: 1px;
}

.tree-row--child {
  padding-left: 18px;
}

.tree-toggle {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 16px;
  height: 22px;
  color: var(--text-faint);
  transition: transform 0.12s ease;
}

.tree-toggle--open {
  transform: rotate(90deg);
}

.tree-item {
  display: flex;
  align-items: center;
  gap: 6px;
  flex: 1;
  min-width: 0;
  padding: 5px 7px;
  border-radius: var(--radius-sm);
  font-size: 12.5px;
  color: var(--text-dim);
  text-align: left;
}

.tree-item:hover {
  background: var(--panel-2);
  color: var(--text);
}

.tree-item--active {
  background: var(--accent-soft);
  color: var(--accent);
  font-weight: 500;
}

.tree-item__count {
  margin-left: auto;
  font-size: 10.5px;
  color: var(--text-faint);
}

.tree-actions {
  display: none;
  gap: 0;
}

.tree-row:hover .tree-actions {
  display: flex;
}

.tree-actions .icon-btn {
  width: 18px;
  height: 18px;
}

.tree-sep {
  height: 1px;
  margin: 6px 8px;
  background: var(--border);
}

.fav__list {
  flex: 1;
  overflow-y: auto;
  padding: 10px 14px 16px;
  min-width: 0;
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
  align-items: center;
  gap: 12px;
  padding: 9px 12px;
  margin-bottom: 6px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--panel);
  cursor: pointer;
  transition: border-color 0.12s ease, box-shadow 0.12s ease;
}

.cmd:hover {
  border-color: var(--accent);
  box-shadow: var(--shadow-sm);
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

.cmd__time {
  font-size: 11px;
}

.cmd__actions {
  display: flex;
  gap: 1px;
  opacity: 0;
  transition: opacity 0.12s ease;
}

.cmd:hover .cmd__actions {
  opacity: 1;
}

.cmd__actions .icon-btn {
  width: 24px;
  height: 24px;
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
