import { defineStore } from "pinia";

import { api, toAppError } from "../api/client";
import type {
  AppInfo,
  Host,
  HostDraft,
  Preferences,
  SessionInfo,
  Settings,
} from "../api/types";
import {
  beginConnect,
  completeConnect,
  failConnect,
} from "../runtime/connectLog";
import { useToastStore } from "./toast";
import {
  readStoredTabGroups,
  storeTabGroups,
  TAB_GROUP_COLORS,
  type TabGroup,
} from "../utils/tabGroupLayout";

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
  /** 标签分组定义；与主机分组（groups）互不相关。 */
  tabGroups: TabGroup[];
  /** sessionId -> 标签分组 id；不存在即“未分组”。会话归属不持久化。 */
  sessionGroup: Record<string, string>;
  /** 已收起的标签分组 id。 */
  hiddenGroups: string[];
}

export const useWorkspaceStore = defineStore("workspace", {
  state: (): WorkspaceState => {
    const stored = readStoredTabGroups();
    return {
      ready: false,
      info: null,
      settings: null,
      hosts: [],
      groups: [],
      sessions: [],
      activeSessionId: "",
      view: "terminal",
      hostFilter: "",
      tabGroups: stored.groups,
      sessionGroup: {},
      hiddenGroups: stored.hidden,
    };
  },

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
        // 无分组的连接不在这里生成伪分组，而是由 ungroupedHosts 直接铺在根层级。
        const group = host.group?.trim() ?? "";
        if (!group) continue;
        names.add(group);
        const list = map.get(group) ?? [];
        list.push(host);
        map.set(group, list);
      }

      return Array.from(names)
        .map((group) => ({ group, hosts: map.get(group) ?? [] }))
        .sort((a, b) => a.group.localeCompare(b.group, "zh-CN"));
    },

    /** 顶层连接：不属于任何分组，直接显示在侧边栏根层级。 */
    ungroupedHosts(state): Host[] {
      const keyword = state.hostFilter.trim().toLowerCase();
      return state.hosts.filter((host) => {
        if (host.group?.trim()) return false;
        if (!keyword) return true;
        const haystack = `${host.name} ${host.address} ${host.username} ${host.tags?.join(" ") ?? ""}`.toLowerCase();
        return haystack.includes(keyword);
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

    /**
     * 把主机移入/移出分组。group 为空表示移到顶层，不作为任何分组。
     * 只改分组字段，密码/passphrase 传 null 交给后端原样保留。
     */
    async moveHostToGroup(host: Host, group: string): Promise<boolean> {
      const next = group.trim();
      if ((host.group ?? "") === next) return true;
      const draft: HostDraft = {
        id: host.id,
        name: host.name,
        group: next,
        address: host.address,
        port: host.port,
        username: host.username,
        auth_method: host.auth_method,
        key_id: host.key_id,
        terminal_type: host.terminal_type,
        charset: host.charset,
        proxy_command: host.proxy_command,
        tags: host.tags,
        color: host.color,
        notes: host.notes,
      };
      try {
        await api.saveHost({ host: draft, password: null, passphrase: null });
        await this.refreshHosts();
        useToastStore().success(
          next ? `已将「${host.name}」移入分组「${next}」` : `已将「${host.name}」移到最外层`,
        );
        return true;
      } catch (err) {
        useToastStore().error(toAppError(err).message);
        return false;
      }
    },

    // ---------- 标签分组 ----------
    createTabGroup(name: string, color = ""): TabGroup | null {
      const clean = name.trim();
      const toast = useToastStore();
      if (!clean) {
        toast.warning("分组名称不能为空");
        return null;
      }
      if (clean.length > 24) {
        toast.warning("分组名称最多 24 个字符");
        return null;
      }
      if (this.tabGroups.some((g) => g.name.toLowerCase() === clean.toLowerCase())) {
        toast.warning("分组名称已存在");
        return null;
      }
      const group: TabGroup = {
        id: `tg_${Math.random().toString(36).slice(2, 10)}`,
        name: clean,
        color: color || TAB_GROUP_COLORS[this.tabGroups.length % TAB_GROUP_COLORS.length],
      };
      this.tabGroups.push(group);
      storeTabGroups(this.tabGroups, this.hiddenGroups);
      toast.success(`已创建分组「${clean}」`);
      return group;
    },

    renameTabGroup(id: string, name: string, color: string): boolean {
      const group = this.tabGroups.find((g) => g.id === id);
      if (!group) return false;
      const clean = name.trim();
      const toast = useToastStore();
      if (!clean) {
        toast.warning("分组名称不能为空");
        return false;
      }
      if (clean.length > 24) {
        toast.warning("分组名称最多 24 个字符");
        return false;
      }
      if (
        this.tabGroups.some(
          (g) => g.id !== id && g.name.toLowerCase() === clean.toLowerCase(),
        )
      ) {
        toast.warning("分组名称已存在");
        return false;
      }
      group.name = clean;
      group.color = color || group.color;
      storeTabGroups(this.tabGroups, this.hiddenGroups);
      toast.success("分组已更新");
      return true;
    },

    deleteTabGroup(id: string): boolean {
      const idx = this.tabGroups.findIndex((g) => g.id === id);
      if (idx < 0) return false;
      let moved = 0;
      for (const sessionId of Object.keys(this.sessionGroup)) {
        if (this.sessionGroup[sessionId] === id) {
          delete this.sessionGroup[sessionId];
          moved += 1;
        }
      }
      this.tabGroups.splice(idx, 1);
      this.hiddenGroups = this.hiddenGroups.filter((item) => item !== id);
      storeTabGroups(this.tabGroups, this.hiddenGroups);
      useToastStore().success(
        moved > 0 ? `分组已删除，${moved} 个标签已移回未分组` : "分组已删除",
      );
      return true;
    },

    toggleGroupHidden(id: string): void {
      const group = this.tabGroups.find((g) => g.id === id);
      if (!group) return;
      const hiding = !this.hiddenGroups.includes(id);
      const toast = useToastStore();
      if (hiding) {
        this.hiddenGroups.push(id);
        if (this.sessionGroup[this.activeSessionId] === id) {
          const next = this.sessions.find(
            (s) => !this.hiddenGroups.includes(this.sessionGroup[s.id] ?? ""),
          );
          this.activeSessionId = next?.id ?? "";
          toast.info(
            `已隐藏「${group.name}」${next ? `，已切换到「${next.title}」` : ""}`,
          );
        } else {
          toast.info(`已隐藏「${group.name}」`);
        }
      } else {
        this.hiddenGroups = this.hiddenGroups.filter((item) => item !== id);
      }
      storeTabGroups(this.tabGroups, this.hiddenGroups);
    },

    /**
     * 移动标签到分组；groupId 传空串表示移回未分组。
     * beforeId 指定插入到哪个标签之前，不传则追加到目标分组末尾。
     */
    moveSessionToGroup(sessionId: string, groupId: string, beforeId = ""): void {
      const from = this.sessions.findIndex((s) => s.id === sessionId);
      if (from < 0) return;
      if (groupId && !this.tabGroups.some((g) => g.id === groupId)) return;

      const groupOf = (id: string) => this.sessionGroup[id] ?? "";
      if (groupId) this.sessionGroup[sessionId] = groupId;
      else delete this.sessionGroup[sessionId];

      const [session] = this.sessions.splice(from, 1);
      let insertAt = beforeId ? this.sessions.findIndex((s) => s.id === beforeId) : -1;
      if (insertAt < 0) {
        let last = -1;
        this.sessions.forEach((s, i) => {
          if (groupOf(s.id) === groupId) last = i;
        });
        insertAt = last + 1;
      }
      this.sessions.splice(insertAt, 0, session);

      // 拖入收起态分组时自动展开，让用户看到结果。
      if (groupId && this.hiddenGroups.includes(groupId)) {
        this.hiddenGroups = this.hiddenGroups.filter((item) => item !== groupId);
        storeTabGroups(this.tabGroups, this.hiddenGroups);
        useToastStore().info("已移入分组并展开");
      }
    },

    /**
     * 打开连接：先创建"连接日志"占位标签页，让用户立刻有反馈；
     * SSH 建链完成后再替换为真实终端会话，失败则保留日志并标记错误。
     */
    async openSession(host: Host, cols = 120, rows = 32) {
      const toast = useToastStore();
      const logId = `log_${Math.random().toString(36).slice(2, 10)}`;
      const placeholder: SessionInfo = {
        id: logId,
        host_id: host.id,
        host_name: host.name,
        address: host.address,
        username: host.username,
        title: host.name,
        status: "connecting",
        cols: 0,
        rows: 0,
        started_at: new Date().toISOString(),
        exit_reason: "",
        transferring: false,
      };
      beginConnect(logId);
      this.sessions.push(placeholder);
      this.activeSessionId = logId;
      this.view = "terminal";
      void this.refreshHosts();

      try {
        const info = await api.openSession({
          host_id: host.id,
          cols,
          rows,
          title: host.name,
          log_id: logId,
        });
        // 占位标签的分组归属要跟着迁移到真实会话 ID，否则连接完成后会丢分组。
        const groupId = this.sessionGroup[logId];
        if (groupId) {
          this.sessionGroup[info.id] = groupId;
          delete this.sessionGroup[logId];
        }
        const idx = this.sessions.findIndex((s) => s.id === logId);
        if (idx >= 0) this.sessions[idx] = info;
        else this.sessions.push(info);
        this.activeSessionId = info.id;
        completeConnect(logId, info.id);
        return info;
      } catch (err) {
        const message = `连接 ${host.name} 失败：${toAppError(err).message}`;
        failConnect(logId, message);
        const idx = this.sessions.findIndex((s) => s.id === logId);
        if (idx >= 0) {
          this.sessions[idx] = {
            ...placeholder,
            status: "error",
            exit_reason: toAppError(err).message,
          };
        }
        toast.error(message);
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
      delete this.sessionGroup[id];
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
