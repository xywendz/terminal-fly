/**
 * 可拖拽调宽的侧边栏。
 *
 * 宽度与折叠状态是**纯 UI 状态**，存在 localStorage 而不是写回
 * preferences.json：它们不影响后端行为，也不该跟着数据目录走
 * （同一份配置在两台机器上可能用不同窗口尺寸）。
 */

export const SIDEBAR_MIN_WIDTH = 200;
export const SIDEBAR_MAX_WIDTH = 520;
export const SIDEBAR_DEFAULT_WIDTH = 262;
/** 折叠后只留图标条。 */
export const SIDEBAR_RAIL_WIDTH = 52;

const WIDTH_KEY = "tf.sidebar.width";
const COLLAPSED_KEY = "tf.sidebar.collapsed";

/**
 * 上限还要受窗口宽度约束，否则用户把窗口拉窄后侧边栏会吃掉整个终端。
 * 留至少 420px 给主区域。
 */
export function clampSidebarWidth(width: number, viewportWidth: number): number {
  const dynamicMax = Math.max(SIDEBAR_MIN_WIDTH, viewportWidth - 420);
  const max = Math.min(SIDEBAR_MAX_WIDTH, dynamicMax);
  return Math.round(Math.min(max, Math.max(SIDEBAR_MIN_WIDTH, width)));
}

export function readStoredWidth(): number {
  const raw = localStorage.getItem(WIDTH_KEY);
  const parsed = raw ? Number.parseInt(raw, 10) : NaN;
  if (!Number.isFinite(parsed)) return SIDEBAR_DEFAULT_WIDTH;
  return clampSidebarWidth(parsed, window.innerWidth);
}

export function storeWidth(width: number): void {
  localStorage.setItem(WIDTH_KEY, String(Math.round(width)));
}

export function readStoredCollapsed(): boolean {
  return localStorage.getItem(COLLAPSED_KEY) === "1";
}

export function storeCollapsed(collapsed: boolean): void {
  localStorage.setItem(COLLAPSED_KEY, collapsed ? "1" : "0");
}
