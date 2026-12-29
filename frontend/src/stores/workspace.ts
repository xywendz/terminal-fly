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
import { usePanesStore } from "./panes";
import { useToastStore } from "./toast";
import { nextGroupName, TAB_GROUP_COLORS, type TabGroup } from "../utils/tabGroups";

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
  /** 标签分组定义；与主机分组（groups）互不相关，只存内存。 */
  tabGroups: TabGroup[];
  /** sessionId -> 标签分组 id；不存在即“未分组”。 */
  sessionGroup: Record<string, string>;
  /** 已收起的标签分组 id（纯展示状态，同样只存内存）。 */
  hiddenGroups: string[];
}

/**
 * 搜索用的跳板机名称串：让"搜 bastion"能找出所有经它跳转的主机。
 * 只回溯一层即可满足搜索需要，完整链路校验由后端负责。
 */
function jumpNamesOf(hosts: Host[], host: Host): string {
  if (!host.jump_host_id) return "";
  const names: string[] = [];
  const visited = new Set<string>([host.id]);
  let next = host.jump_host_id;
  while (next && !visited.has(next)) {
    visited.add(next);
    const hop = hosts.find((h) => h.id === next);
    if (!hop) break;
    names.push(hop.name);
    next = hop.jump_host_id ?? "";
  }
  return names.join(" ");
}

/** 搜索索引：WSL 主机也能按发行版名 / 用户名命中。 */
function searchHaystack(hosts: Host[], host: Host, includeGroup: boolean): string {
  return [
    host.name,
    host.address,
    host.username,
    includeGroup ? host.group : "",
    host.wsl_distro ?? "",
    host.wsl_user ?? "",
    host.tags?.join(" ") ?? "",
    jumpNamesOf(hosts, host),
    host.kind === "wsl" ? "wsl" : "",
  ]
    .join(" ")
    .toLowerCase();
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
    tabGroups: [],
    sessionGroup: {},
    hiddenGroups: [],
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
        if (keyword && !searchHaystack(state.hosts, host, true).includes(keyword)) continue;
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
        return searchHaystack(state.hosts, host, false).includes(keyword);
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
        // 必须完整复制 WSL 字段，否则移动分组会把 WSL 主机打回 SSH。
        kind: host.kind ?? "ssh",
        address: host.address,
        port: host.port,
        username: host.username,
        auth_method: host.auth_method,
        key_id: host.key_id,
        terminal_type: host.terminal_type,
        charset: host.charset,
        proxy_command: host.proxy_command,
        jump_host_id: host.jump_host_id ?? "",
        wsl_distro: host.wsl_distro ?? "",
        wsl_user: host.wsl_user ?? "",
        wsl_dir: host.wsl_dir ?? "",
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
    /**
     * 新建标签分组。silent=true 用于"拖标签到标签上自动建组"，
     * 那条路径由 groupTabs 自己给一条更具体的提示。
     */
    createTabGroup(name: string, color = "", silent = false): TabGroup | null {
      const clean = name.trim();
      const toast = useToastStore();
      if (!clean) {
        if (!silent) toast.warning("分组名称不能为空");
        return null;
      }
      if (clean.length > 24) {
        if (!silent) toast.warning("分组名称最多 24 个字符");
        return null;
      }
      if (this.tabGroups.some((g) => g.name.toLowerCase() === clean.toLowerCase())) {
        if (!silent) toast.warning("分组名称已存在");
        return null;
      }
      const group: TabGroup = {
        id: `tg_${Math.random().toString(36).slice(2, 10)}`,
        name: clean,
        color: color || TAB_GROUP_COLORS[this.tabGroups.length % TAB_GROUP_COLORS.length],
      };
      this.tabGroups.push(group);
      if (!silent) toast.success(`已创建分组「${clean}」`);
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
      useToastStore().success(
        moved > 0 ? `分组已删除，${moved} 个标签已移回未分组` : "分组已删除",
      );
      return true;
    },

    /**
     * 收起 / 展开标签分组。
     *
     * 收起只是**不渲染**组内标签，会话仍留在原区域里——这样展开时布局、
     * 标签顺序、分屏位置全都原样回来，不需要重新安排。
     */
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
          usePanesStore().followActive(this.activeSessionId);
          toast.info(
            `已收起「${group.name}」${next ? `，已切换到「${next.title}」` : ""}`,
          );
        } else {
          toast.info(`已收起「${group.name}」`);
        }
      } else {
        this.hiddenGroups = this.hiddenGroups.filter((item) => item !== id);
      }
    },

    /**
     * 移动标签到分组；groupId 传空串表示移回未分组。
     * beforeId 指定插到哪个标签之前，不传则追加到目标分组末尾。
     *
     * 标签顺序由分屏 store 持有（每个区域一份），这里只负责"归属"，
     * 排序交给 panes.moveTab。
     */
    moveSessionToGroup(sessionId: string, groupId: string, beforeId = ""): void {
      if (!this.sessions.some((s) => s.id === sessionId)) return;
      if (groupId && !this.tabGroups.some((g) => g.id === groupId)) return;

      if (groupId) this.sessionGroup[sessionId] = groupId;
      else delete this.sessionGroup[sessionId];

      const panes = usePanesStore();
      const leafId = panes.regionOf(sessionId) || panes.focusedLeaf?.id || "";
      if (leafId) {
        if (beforeId) {
          panes.moveTab(sessionId, leafId, beforeId);
        } else {
          // 追加到分组末尾：插到组内最后一个标签之后（组后面若是未分组标签，
          // 插在它前面即可，效果一样且不会跨组）。
          const siblings = panes
            .tabsOf(leafId)
            .filter((id) => id !== sessionId && (this.sessionGroup[id] ?? "") === groupId);
          const last = siblings[siblings.length - 1] ?? "";
          const all = panes.tabsOf(leafId);
          const at = last ? all.indexOf(last) : -1;
          panes.moveTab(sessionId, leafId, at >= 0 ? (all[at + 1] ?? "") : "");
        }
      }

      // 拖入收起态分组时自动展开，让用户看到结果。
      if (groupId && this.hiddenGroups.includes(groupId)) {
        this.hiddenGroups = this.hiddenGroups.filter((item) => item !== groupId);
        useToastStore().info("已移入分组并展开");
      }
    },

    /**
     * 把标签拖到另一个标签"身上"：并入目标所在分组。
     * 目标还没分组就现场建一个，把两者一起放进去——这就是
     * "拖标签到标签上自动成组"。
     */
    groupTabs(sessionId: string, targetId: string): boolean {
      if (!sessionId || !targetId || sessionId === targetId) return false;
      const panes = usePanesStore();
      const targetLeaf = panes.regionOf(targetId);
      if (!targetLeaf) return false;

      let groupId = this.sessionGroup[targetId] ?? "";
      let created = false;
      if (!groupId) {
        const group = this.createTabGroup(
          nextGroupName(this.tabGroups.map((g) => g.name)),
          "",
          true,
        );
        if (!group) return false;
        groupId = group.id;
        this.sessionGroup[targetId] = groupId;
        created = true;
      }

      const already = this.sessionGroup[sessionId] === groupId;
      this.sessionGroup[sessionId] = groupId;
      // 排在目标标签前面，两者挨着，分组看起来才成立。
      panes.moveTab(sessionId, targetLeaf, targetId);

      const group = this.tabGroups.find((g) => g.id === groupId);
      if (created) {
        useToastStore().success(
          `已创建分组「${group?.name ?? ""}」，双击组名可重命名`,
        );
      } else if (!already) {
        useToastStore().info(`已移入「${group?.name ?? "分组"}」`);
      }
      return true;
    },

    /**
     * 打开连接：先创建"连接日志"占位标签页，让用户立刻有反馈；
     * SSH 建链完成后再替换为真实终端会话，失败则保留日志并标记错误。
     *
     * replaceId 不为空表示重连：新占位直接顶替原标签，保留它在分屏中的位置
     * 与标签分组归属，而不是在旁边新开一个标签。
     */
    async openSession(host: Host, cols = 120, rows = 32, replaceId = "") {
      const toast = useToastStore();
      const logId = `log_${Math.random().toString(36).slice(2, 10)}`;
      const isWSL = host.kind === "wsl";
      const placeholder: SessionInfo = {
        id: logId,
        host_id: host.id,
        host_name: host.name,
        kind: host.kind ?? "ssh",
        address: isWSL ? `wsl://${host.wsl_distro ?? ""}` : host.address,
        username: isWSL ? (host.wsl_user ?? "") : host.username,
        title: host.name,
        status: "connecting",
        cols: 0,
        rows: 0,
        started_at: new Date().toISOString(),
        exit_reason: "",
        transferring: false,
      };
      beginConnect(logId);
      if (replaceId) {
        // 重连：原位替换标签，分屏顺序、活动标签和分组归属都跟着迁移。
        const idx = this.sessions.findIndex((s) => s.id === replaceId);
        if (idx >= 0) this.sessions[idx] = placeholder;
        else this.sessions.push(placeholder);
        const groupId = this.sessionGroup[replaceId];
        if (groupId) {
          this.sessionGroup[logId] = groupId;
          delete this.sessionGroup[replaceId];
        }
        usePanesStore().rebindSession(replaceId, logId);
      } else {
        this.sessions.push(placeholder);
      }
      this.activeSessionId = logId;
      this.view = "terminal";
      // 先把占位页放进焦点分屏：连接日志要立刻可见，不用等建链完成。
      usePanesStore().followActive(logId);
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
        // 分屏里绑的可能是占位页的 log_id，换成真实会话 ID 后布局才不会丢。
        usePanesStore().rebindSession(logId, info.id);
        usePanesStore().followActive(info.id);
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
      // 分屏布局里也要摘掉，父节点由兄弟顶替，不留下空洞。
      usePanesStore().detach(id);
      if (this.activeSessionId === id) {
        const next = this.sessions[Math.min(idx, this.sessions.length - 1)];
        this.activeSessionId = next?.id ?? "";
        // 关掉的正好是焦点会话：让分屏跟着切到邻居，避免焦点与可见内容脱节。
        usePanesStore().followActive(this.activeSessionId);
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
      // 会话已在某个分屏里就聚焦它；否则放进当前焦点分屏。
      usePanesStore().followActive(id);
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
