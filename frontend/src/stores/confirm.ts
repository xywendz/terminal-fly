import { reactive } from "vue";

/** 全局确认对话框状态：用 Promise 形式的 API，调用处可以 await。 */
interface ConfirmState {
  open: boolean;
  title: string;
  message: string;
  detail: string;
  confirmText: string;
  cancelText: string;
  danger: boolean;
  resolve: ((value: boolean) => void) | null;
}

export const confirmState = reactive<ConfirmState>({
  open: false,
  title: "",
  message: "",
  detail: "",
  confirmText: "确定",
  cancelText: "取消",
  danger: false,
  resolve: null,
});

export interface ConfirmOptions {
  title: string;
  message?: string;
  detail?: string;
  confirmText?: string;
  cancelText?: string;
  danger?: boolean;
}

export function confirmAction(options: ConfirmOptions): Promise<boolean> {
  // 若已有未决的确认框，先按取消处理，避免 Promise 悬挂。
  confirmState.resolve?.(false);
  Object.assign(confirmState, {
    open: true,
    title: options.title,
    message: options.message ?? "",
    detail: options.detail ?? "",
    confirmText: options.confirmText ?? "确定",
    cancelText: options.cancelText ?? "取消",
    danger: options.danger ?? false,
    resolve: null,
  });
  return new Promise<boolean>((resolve) => {
    confirmState.resolve = resolve;
  });
}

export function settleConfirm(value: boolean) {
  const resolve = confirmState.resolve;
  confirmState.open = false;
  confirmState.resolve = null;
  resolve?.(value);
}
