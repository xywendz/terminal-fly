/**
 * 终端下方传输分栏的布局状态。
 *
 * 高度是纯 UI 状态，存 localStorage 而不是 preferences.json：
 * 它取决于窗口尺寸，不应该跟着用户配置在设备间同步。
 */

export const TRANSFER_PANEL_MIN_HEIGHT = 180;
export const TRANSFER_PANEL_DEFAULT_HEIGHT = 300;

const HEIGHT_KEY = "tf.transfer.bottomHeight";

/** 至少给上方终端留 220px，否则拖动到极限会把终端压没。 */
export function clampTransferHeight(height: number, viewportHeight: number): number {
  const max = Math.max(TRANSFER_PANEL_MIN_HEIGHT, viewportHeight - 220);
  return Math.round(Math.min(max, Math.max(TRANSFER_PANEL_MIN_HEIGHT, height)));
}

export function readStoredTransferHeight(): number {
  const raw = localStorage.getItem(HEIGHT_KEY);
  const parsed = raw ? Number.parseInt(raw, 10) : NaN;
  if (!Number.isFinite(parsed)) return TRANSFER_PANEL_DEFAULT_HEIGHT;
  return clampTransferHeight(parsed, window.innerHeight);
}

export function storeTransferHeight(height: number): void {
  localStorage.setItem(HEIGHT_KEY, String(Math.round(height)));
}
