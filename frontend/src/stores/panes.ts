/**
 * 终端分屏布局。
 *
 * 采用"编辑器分组"模型：整块终端区被切成若干**区域**，每个区域有自己的
 * 标签栏、自己的活动标签。切分时当前标签**连同会话一起**搬进新区域，
 * 不会出现"会话在分屏里、标签还挂在别处"的错位。
 *
 * 区域是一棵二叉分割树：叶子 = 一块区域，内部节点 = 一次切分。
 * 布局在渲染时算成百分比矩形，因此不需要测量 DOM 就能给每块区域定位；
 * 布局变化只改槽位的 left/top/width/height，TerminalPane 实例不动
 * （滚动位置与历史输出都靠这一条保住）。
 *
 * 布局与标签归属只存内存：SSH 会话重启即消失，恢复一份指向已死会话的
 * 布局没有意义。
 */
import { defineStore } from "pinia";
import { computed, ref } from "vue";

import { useToastStore } from "./toast";

export type SplitDir = "row" | "col";

export interface PaneLeaf {
  kind: "leaf";
  id: string;
  /** 本区域内的标签（会话 ID），数组顺序就是标签栏顺序。 */
  tabs: string[];
  /** 本区域当前激活的标签；空串表示这块区域还没有会话。 */
  activeId: string;
}

export interface PaneSplit {
  kind: "split";
  id: string;
  /** row = 左右分（竖直分隔条）；col = 上下分（水平分隔条）。 */
  dir: SplitDir;
  ratio: number;
  a: PaneNode;
  b: PaneNode;
}

export type PaneNode = PaneLeaf | PaneSplit;

/** 百分比矩形（相对分屏容器）。 */
export interface PaneRect {
  x: number;
  y: number;
  w: number;
  h: number;
}

export interface LeafSlot {
  leaf: PaneLeaf;
  rect: PaneRect;
}

export interface DividerSlot {
  /** 所属 split 节点 id。 */
  id: string;
  dir: SplitDir;
  /** 分隔条自身的位置（宽或高为 0）。 */
  rect: PaneRect;
  /** 所属节点的矩形，拖拽时用来把像素换算成比例。 */
  node: PaneRect;
  ratio: number;
}

export const MAX_PANES = 4;
export const MIN_RATIO = 0.15;
export const MAX_RATIO = 0.85;

let seq = 0;

function nextId(prefix: string): string {
  seq += 1;
  return `${prefix}_${seq.toString(36)}${Math.random().toString(36).slice(2, 5)}`;
}

export function makeLeaf(sessionIds: string[] = []): PaneLeaf {
  const tabs = [...sessionIds];
  return { kind: "leaf", id: nextId("pane"), tabs, activeId: tabs[0] ?? "" };
}

export function clampRatio(value: number): number {
  if (!Number.isFinite(value)) return 0.5;
  return Math.min(MAX_RATIO, Math.max(MIN_RATIO, value));
}

/**
 * 把分割树摊平成"区域矩形 + 分隔条位置"。
 * override 用于拖拽期间用临时比例渲染，避免每一帧都写回 store。
 */
export function computeLayout(
  root: PaneNode,
  override?: { id: string; ratio: number } | null,
): { leaves: LeafSlot[]; dividers: DividerSlot[] } {
  const leaves: LeafSlot[] = [];
  const dividers: DividerSlot[] = [];

  const walk = (node: PaneNode, rect: PaneRect) => {
    if (node.kind === "leaf") {
      leaves.push({ leaf: node, rect });
      return;
    }
    const ratio = override && override.id === node.id ? override.ratio : node.ratio;
    if (node.dir === "row") {
      const w = rect.w * ratio;
      walk(node.a, { x: rect.x, y: rect.y, w, h: rect.h });
      walk(node.b, { x: rect.x + w, y: rect.y, w: rect.w - w, h: rect.h });
      dividers.push({
        id: node.id,
        dir: "row",
        rect: { x: rect.x + w, y: rect.y, w: 0, h: rect.h },
        node: rect,
        ratio,
      });
    } else {
      const h = rect.h * ratio;
      walk(node.a, { x: rect.x, y: rect.y, w: rect.w, h });
      walk(node.b, { x: rect.x, y: rect.y + h, w: rect.w, h: rect.h - h });
      dividers.push({
        id: node.id,
        dir: "col",
        rect: { x: rect.x, y: rect.y + h, w: rect.w, h: 0 },
        node: rect,
        ratio,
      });
    }
  };

  walk(root, { x: 0, y: 0, w: 100, h: 100 });
  return { leaves, dividers };
}

/** 在树里找到目标节点并用 replacement 顶替它（返回新树，不改原对象）。 */
function substitute(node: PaneNode, targetId: string, replacement: PaneNode): PaneNode {
  if (node.id === targetId) return replacement;
  if (node.kind === "leaf") return node;
  return {
    ...node,
    a: substitute(node.a, targetId, replacement),
    b: substitute(node.b, targetId, replacement),
  };
}

/** 摘掉目标叶子；返回 null 表示"这一支空了"，由调用方用兄弟顶替。 */
function prune(node: PaneNode, targetId: string): PaneNode | null {
  if (node.kind === "leaf") return node.id === targetId ? null : node;
  const a = prune(node.a, targetId);
  const b = prune(node.b, targetId);
  if (!a) return b;
  if (!b) return a;
  return { ...node, a, b };
}

export const usePanesStore = defineStore("panes", () => {
  const root = ref<PaneNode>(makeLeaf());
  const focusedLeafId = ref((root.value as PaneLeaf).id);

  const layout = computed(() => computeLayout(root.value));
  const leaves = computed(() => layout.value.leaves.map((slot) => slot.leaf));
  const leafCount = computed(() => leaves.value.length);
  const multi = computed(() => leaves.value.length > 1);
  const focusedLeaf = computed<PaneLeaf | null>(
    () => leaves.value.find((leaf) => leaf.id === focusedLeafId.value) ?? leaves.value[0] ?? null,
  );

  function findLeaf(leafId: string): PaneLeaf | null {
    return leaves.value.find((leaf) => leaf.id === leafId) ?? null;
  }

  /** 会话在哪块区域；不在任何区域时返回 null。 */
  function leafOf(sessionId: string): PaneLeaf | null {
    if (!sessionId) return null;
    return leaves.value.find((leaf) => leaf.tabs.includes(sessionId)) ?? null;
  }

  function regionOf(sessionId: string): string {
    return leafOf(sessionId)?.id ?? "";
  }

  function tabsOf(leafId: string): string[] {
    return findLeaf(leafId)?.tabs ?? [];
  }

  function activeOf(leafId: string): string {
    return findLeaf(leafId)?.activeId ?? "";
  }

  function rectOf(leafId: string): PaneRect | null {
    return layout.value.leaves.find((slot) => slot.leaf.id === leafId)?.rect ?? null;
  }

  function focus(leafId: string): void {
    if (findLeaf(leafId)) focusedLeafId.value = leafId;
  }

  /** 点某块区域的标签：该区域切到这张标签，同时把焦点移过去。 */
  function activateIn(leafId: string, sessionId: string): void {
    const leaf = findLeaf(leafId);
    if (!leaf || !leaf.tabs.includes(sessionId)) return;
    leaf.activeId = sessionId;
    focusedLeafId.value = leafId;
  }

  /**
   * 让布局跟随当前会话：
   * - 会话已在某块区域里 → 该区域切到它并聚焦；
   * - 会话还没有归属（新连接）→ 放进当前焦点区域。
   */
  function followActive(sessionId: string): void {
    if (!sessionId) return;
    const existing = leafOf(sessionId);
    if (existing) {
      existing.activeId = sessionId;
      focusedLeafId.value = existing.id;
      return;
    }
    const target = focusedLeaf.value ?? leaves.value[0];
    if (!target) return;
    target.tabs.push(sessionId);
    target.activeId = sessionId;
    focusedLeafId.value = target.id;
  }

  /**
   * 移动标签：同区域即排序，跨区域即"把这个会话搬到另一块区域"。
   * beforeId 为空表示追加到末尾。
   */
  function moveTab(sessionId: string, toLeafId: string, beforeId = ""): void {
    if (!sessionId || beforeId === sessionId) return;
    const from = leafOf(sessionId);
    const to = findLeaf(toLeafId);
    if (!from || !to) return;

    const fromIndex = from.tabs.indexOf(sessionId);
    if (fromIndex < 0) return;
    from.tabs.splice(fromIndex, 1);
    // 被搬走的正好是原区域的活动标签：退到邻居，避免活动标签指向空气。
    if (from.activeId === sessionId) {
      from.activeId = from.tabs[Math.min(fromIndex, from.tabs.length - 1)] ?? "";
    }

    let at = beforeId ? to.tabs.indexOf(beforeId) : -1;
    if (at < 0) at = to.tabs.length;
    to.tabs.splice(at, 0, sessionId);

    // 同一区域内的排序不该顺带把标签激活；跨区域搬运才切过去。
    if (from.id !== to.id) {
      to.activeId = sessionId;
      focusedLeafId.value = to.id;
    }
  }

  /**
   * 在焦点区域再切一刀。
   *
   * 源区域还有别的标签时，把当前标签**连同会话**搬进新区域——这正是
   * "分屏 = 会话和标签一起移动"的字面含义。只剩一张标签时搬走会把源区域
   * 掏空、反而丢掉用户已有的画面，所以此时新区域留空，交给"选择连接"。
   */
  function split(dir: SplitDir): PaneLeaf | null {
    const toast = useToastStore();
    if (leaves.value.length >= MAX_PANES) {
      toast.warning(`最多同时分屏 ${MAX_PANES} 个`);
      return null;
    }
    const source = focusedLeaf.value;
    if (!source) return null;

    const moving = source.tabs.length > 1 ? source.activeId : "";
    const created = makeLeaf(moving ? [moving] : []);
    if (moving) {
      const idx = source.tabs.indexOf(moving);
      source.tabs.splice(idx, 1);
      source.activeId = source.tabs[Math.min(idx, source.tabs.length - 1)] ?? "";
    }

    const node: PaneSplit = {
      kind: "split",
      id: nextId("split"),
      dir,
      ratio: 0.5,
      a: source,
      b: created,
    };
    root.value = substitute(root.value, source.id, node);
    focusedLeafId.value = created.id;
    return created;
  }

  /**
   * 关掉一块区域。区域里的标签并入相邻区域，会话本身不关——
   * 关区域是布局操作，不是关连接。
   */
  function closeLeaf(leafId: string): void {
    if (leaves.value.length <= 1) return;
    const closing = findLeaf(leafId);
    if (!closing) return;
    const orphans = [...closing.tabs];

    const next = prune(root.value, leafId);
    if (!next) return;
    root.value = next;

    const survivor = leaves.value.find((leaf) => leaf.id === focusedLeafId.value) ?? leaves.value[0];
    if (!survivor) return;
    if (orphans.length > 0) {
      for (const id of orphans) {
        if (!survivor.tabs.includes(id)) survivor.tabs.push(id);
      }
      survivor.activeId = orphans[orphans.length - 1];
    }
    focusedLeafId.value = survivor.id;
  }

  /** 会话被关闭：从它所在区域摘掉标签，区域本身留着（空了就显示空面板）。 */
  function detach(sessionId: string): void {
    const leaf = leafOf(sessionId);
    if (!leaf) return;
    const idx = leaf.tabs.indexOf(sessionId);
    if (idx < 0) return;
    leaf.tabs.splice(idx, 1);
    if (leaf.activeId === sessionId) {
      leaf.activeId = leaf.tabs[Math.min(idx, leaf.tabs.length - 1)] ?? "";
    }
  }

  /** 会话 ID 迁移（连接占位页 → 真实会话）。 */
  function rebindSession(fromId: string, toId: string): void {
    const leaf = leafOf(fromId);
    if (!leaf) return;
    const idx = leaf.tabs.indexOf(fromId);
    if (idx < 0) return;
    leaf.tabs[idx] = toId;
    if (leaf.activeId === fromId) leaf.activeId = toId;
  }

  function setRatio(splitId: string, ratio: number): void {
    const next = clampRatio(ratio);
    const apply = (node: PaneNode): boolean => {
      if (node.kind === "leaf") return false;
      if (node.id === splitId) {
        node.ratio = next;
        return true;
      }
      return apply(node.a) || apply(node.b);
    };
    apply(root.value);
  }

  function reset(): void {
    root.value = makeLeaf();
    focusedLeafId.value = (root.value as PaneLeaf).id;
  }

  return {
    root,
    focusedLeafId,
    layout,
    leaves,
    leafCount,
    multi,
    focusedLeaf,
    findLeaf,
    leafOf,
    regionOf,
    tabsOf,
    activeOf,
    rectOf,
    focus,
    activateIn,
    followActive,
    moveTab,
    split,
    closeLeaf,
    detach,
    rebindSession,
    setRatio,
    reset,
  };
});
