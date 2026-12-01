import { defineStore } from "pinia";

import { api, toAppError } from "../api/client";
import type {
  AppInfo,
  Host,
  Preferences,
  SessionInfo,
  Settings,
} from "../api/types";
import { useToastStore } from "./toast";

export type MainView = "terminal" | "favorites" | "history" | "transfer";

interface WorkspaceState {
  ready: boolean;
  info: AppInfo | null;
  settings: Settings | null;
  hosts: Host[];
  groups: string[];
  sessions: SessionInfo[];
  activeSessionId: string;
  view: MainView;
  hostFilter: string;
}

export const useWorkspaceStore = defineStore("workspace", {
  state: (): WorkspaceState => ({
    ready: false,
    info: null,
    settings: null,
    hosts: [],
    groups: [],
    sessions: [],
    activeSessionId: "",
    view: "terminal",
    hostFilter: "",
  }),

  getters: {
    preferences(state): Preferences | null {
      return state.settings?.preferences ?? null;
    },
    activeSession(state): SessionInfo | undefined {
      return state.sessions.find((s) => s.id === state.activeSessionId);
    },
    /**
     * 按分组聚合主机。
     *
     * 分组名清单来自后端（groups.json）：它包含还没有主机的空分组；
     * 主机上出现但清单里没有的名字也会被合并进来，兼容老数据。
     * 搜索时只显示有命中主机的分组，避免空分组干扰结果。
     */
    groupedHosts(state): { group: string; hosts: Host[] }[] {
      const keyword = state.hostFilter.trim().toLowerCase();
      const map = new Map<string, Host[]>();
      const names = new Set<string>(keyword ? [] : state.groups);

      for (const host of state.hosts) {
        if (keyword) {
          const haystack = `${host.name} ${host.address} ${host.username} ${host.group} ${
            host.tags?.join(" ") ?? ""
          }`.toLowerCase();
          if (!haystack.includes(keyword)) continue;
        }
        const key = host.group?.trim() || "未分组";
        names.add(key);
        const list = map.get(key) ?? [];
        list.push(host);
        map.set(key, list);
      }

      return Array.from(names)
        .map((group) => ({ group, hosts: map.get(group) ?? [] }))
        .sort((a, b) => {
          if (a.group === "未分组") return 1;
          if (b.group === "未分组") return -1;
          return a.group.localeCompare(b.group, "zh-CN");
        });
    },
  },

  actions: {
    async bootstrap() {
      const toast = useToastStore();
      try {
        const [info, settings] = await Promise.all([api.info(), api.getSettings()]);
        this.info = info;
        this.settings = settings;
        this.applyTheme(settings.preferences.theme);
        await this.refreshHosts();
        this.ready = true;
      } catch (err) {
        toast.error(`初始化失败：${toAppError(err).message}`);
      }
    },

    async refreshHosts() {
      try {
        const [hosts, groups] = await Promise.all([api.listHosts(), api.groups()]);
        this.hosts = hosts;
        this.groups = groups;
      } catch (err) {
        useToastStore().error(`读取主机失败：${toAppError(err).message}`);
      }
    },

    async createGroup(name: string): Promise<boolean> {
      try {
        this.groups = await api.createGroup(name);
        useToastStore().success(`已创建分组「${name.trim()}」`);
        return true;
      } catch (err) {
        useToastStore().error(toAppError(err).message);
        return false;
      }
    },

    async renameGroup(oldName: string, nextName: string): Promise<boolean> {
      try {
        await api.renameGroup(oldName, nextName);
        await this.refreshHosts();
        useToastStore().success("分组已重命名");
        return true;
      } catch (err) {
        useToastStore().error(toAppError(err).message);
        return false;
      }
    },

    async deleteGroup(name: string, moveTo: string): Promise<boolean> {
      try {
        await api.deleteGroup(name, moveTo);
        await this.refreshHosts();
        useToastStore().success("分组已删除");
        return true;
      } catch (err) {
        useToastStore().error(toAppError(err).message);
        return false;
      }
    },

    async openSession(host: Host, cols = 120, rows = 32) {
      const toast = useToastStore();
      try {
        const info = await api.openSession({
          host_id: host.id,
          cols,
          rows,
          title: host.name,
        });
        this.sessions.push(info);
        this.activeSessionId = info.id;
        this.view = "terminal";
        void this.refreshHosts();
        return info;
      } catch (err) {
        toast.error(`连接 ${host.name} 失败：${toAppError(err).message}`);
        return null;
      }
    },

    async closeSession(id: string) {
      try {
        await api.closeSession(id);
      } catch (err) {
        useToastStore().error(toAppError(err).message);
      }
      this.removeSession(id);
    },

    removeSession(id: string) {
      const idx = this.sessions.findIndex((s) => s.id === id);
      if (idx < 0) return;
      this.sessions.splice(idx, 1);
      if (this.activeSessionId === id) {
        const next = this.sessions[Math.min(idx, this.sessions.length - 1)];
        this.activeSessionId = next?.id ?? "";
      }
    },

    updateSession(info: SessionInfo) {
      const idx = this.sessions.findIndex((s) => s.id === info.id);
      if (idx < 0) return;
      this.sessions[idx] = { ...this.sessions[idx], ...info };
      if (info.status === "closed") {
        // 会话结束后保留标签页内容，但标记为已断开，由用户手动关闭。
        this.sessions[idx].status = "closed";
      }
    },

    activate(id: string) {
      this.activeSessionId = id;
      this.view = "terminal";
    },

    async savePreferences(prefs: Preferences) {
      const toast = useToastStore();
      try {
        const saved = await api.savePreferences(prefs);
        if (this.settings) this.settings.preferences = saved;
        this.applyTheme(saved.theme);
        toast.success("设置已保存");
      } catch (err) {
        toast.error(`保存设置失败：${toAppError(err).message}`);
      }
    },

    applyTheme(theme: string) {
      const root = document.documentElement;
      if (theme === "light" || theme === "dark") {
        root.dataset.theme = theme;
      } else {
        delete root.dataset.theme;
      }
    },
  },
});
