import { defineStore } from "pinia";

export type ToastLevel = "info" | "success" | "warning" | "error";

export interface Toast {
  id: number;
  level: ToastLevel;
  message: string;
}

let seq = 0;

export const useToastStore = defineStore("toast", {
  state: () => ({ items: [] as Toast[] }),
  actions: {
    push(level: ToastLevel, message: string, ttl = 3600) {
      const id = ++seq;
      this.items.push({ id, level, message });
      // 同屏最多 4 条，避免连续报错时铺满界面。
      if (this.items.length > 4) this.items.shift();
      window.setTimeout(() => this.dismiss(id), ttl);
      return id;
    },
    info(message: string) {
      this.push("info", message);
    },
    success(message: string) {
      this.push("success", message);
    },
    warning(message: string) {
      this.push("warning", message);
    },
    error(message: string) {
      this.push("error", message, 6000);
    },
    dismiss(id: number) {
      this.items = this.items.filter((t) => t.id !== id);
    },
  },
});
