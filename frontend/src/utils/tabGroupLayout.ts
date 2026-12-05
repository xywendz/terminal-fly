/**
 * 标签分组的持久化。
 *
 * 分组定义（名称/颜色）和收起状态是纯 UI 状态，存 localStorage；
 * 会话归属不持久化——SSH 会话本身在重启后也不存在。
 */

export interface TabGroup {
  id: string;
  name: string;
  color: string;
}

export const TAB_GROUP_COLORS = [
  "#2dd4bf",
  "#60a5fa",
  "#f59e0b",
  "#a78bfa",
  "#f472b6",
  "#4ade80",
  "#fb7185",
  "#38bdf8",
] as const;

const STORAGE_KEY = "tf.tabGroups.v1";

function isGroup(value: unknown): value is TabGroup {
  if (!value || typeof value !== "object") return false;
  const item = value as Record<string, unknown>;
  return (
    typeof item.id === "string" &&
    item.id.length > 0 &&
    typeof item.name === "string" &&
    item.name.trim().length > 0 &&
    typeof item.color === "string"
  );
}

export function readStoredTabGroups(): { groups: TabGroup[]; hidden: string[] } {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (!raw) return { groups: [], hidden: [] };
    const parsed = JSON.parse(raw) as { groups?: unknown; hidden?: unknown };
    const groups = Array.isArray(parsed.groups)
      ? parsed.groups.filter(isGroup).map((g) => ({
          id: g.id,
          name: g.name.trim(),
          color: g.color,
        }))
      : [];
    const ids = new Set(groups.map((g) => g.id));
    const hidden = Array.isArray(parsed.hidden)
      ? parsed.hidden.filter(
          (id): id is string => typeof id === "string" && ids.has(id),
        )
      : [];
    return { groups, hidden };
  } catch {
    return { groups: [], hidden: [] };
  }
}

export function storeTabGroups(groups: TabGroup[], hidden: string[]): void {
  localStorage.setItem(STORAGE_KEY, JSON.stringify({ groups, hidden }));
}
