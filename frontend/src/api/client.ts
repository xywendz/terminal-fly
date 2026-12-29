// 前端与 Go 后端之间的唯一通道。
//
// 这里直接使用 @wailsio/runtime 的 Call.ByName，而不是依赖 wails3 生成的绑定：
// 方法 ID 由 "包路径.结构体.方法名" 决定，手写一层薄封装既避免了代码生成
// 步骤，也让参数/返回值类型集中在这一个文件里，便于统一维护。
import { Call, Events } from "@wailsio/runtime";

import type {
  AppInfo,
  Command,
  CommandInput,
  FavoritesDoc,
  Folder,
  HistoryEntry,
  HistoryPage,
  HistoryStats,
  Host,
  HostInput,
  KeyInput,
  KeyMaterial,
  KeyMeta,
  Preferences,
  RemoteListResult,
  ScpResult,
  SessionInfo,
  Settings,
  SyncStatus,
  LoginSession,
  TestHostResult,
  TransferTask,
  WSLStatus,
} from "./types";

const SERVICE = "github.com/xywendz/terminal-fly/internal/bridge.Bridge";

function call<T>(method: string, ...args: unknown[]): Promise<T> {
  return Call.ByName(`${SERVICE}.${method}`, ...args) as Promise<T>;
}

/** 业务错误：code 来自 Go 侧 domain.Code，便于前端分支处理。 */
export class AppError extends Error {
  readonly code: string;
  constructor(code: string, message: string) {
    super(message);
    this.code = code;
    this.name = "AppError";
  }
}

/**
 * 解析后端抛出的错误。
 *
 * Go 侧把业务错误包装成 "[code] message" 文本，这里还原成结构化对象；
 * 其余错误统一归为 internal，保证界面永远有可读文案。
 */
export function toAppError(err: unknown): AppError {
  const raw = err instanceof Error ? err.message : String(err ?? "");
  const match = /^\[([a-z_]+)\]\s*([\s\S]*)$/.exec(raw.trim());
  if (match) {
    return new AppError(match[1], match[2]);
  }
  return new AppError("internal", raw || "未知错误");
}

export interface TransferRequest {
  session_id: string;
  host_id: string;
  local_paths: string[];
  remote_paths: string[];
  remote_dir: string;
  local_dir: string;
  /** 单文件改名目标（scp 语义），一般由后端填充 */
  remote_file?: string;
  local_file?: string;
  recursive: boolean;
}

export interface RemoteListRequest {
  session_id: string;
  host_id: string;
  path: string;
}

export const api = {
  // ---------- 元信息 ----------
  info: () => call<AppInfo>("Info"),
  ping: () => call<string>("Ping"),

  // ---------- 主机 ----------
  listHosts: () => call<Host[]>("ListHosts"),
  getHost: (id: string) => call<Host>("GetHost", id),
  saveHost: (input: HostInput) => call<Host>("SaveHost", input),
  deleteHost: (id: string) => call<void>("DeleteHost", id),
  testHost: (input: HostInput) => call<TestHostResult>("TestHost", input),
  wslStatus: () => call<WSLStatus>("WSLStatus"),
  groups: () => call<string[]>("Groups"),
  createGroup: (name: string) => call<string[]>("CreateGroup", name),
  renameGroup: (oldName: string, nextName: string) =>
    call<string[]>("RenameGroup", oldName, nextName),
  deleteGroup: (name: string, moveTo: string) =>
    call<string[]>("DeleteGroup", name, moveTo),

  // ---------- 密钥 ----------
  listKeys: () => call<KeyMeta[]>("ListKeys"),
  generateKey: (input: KeyInput) => call<KeyMeta>("GenerateKey", input),
  importKey: (input: KeyInput) => call<KeyMeta>("ImportKey", input),
  renameKey: (id: string, name: string) => call<KeyMeta>("RenameKey", id, name),
  keyHosts: (id: string) => call<string[]>("KeyHosts", id),
  deleteKey: (id: string, force = false) => call<void>("DeleteKey", id, force),
  exportKey: (id: string, withPrivate: boolean) =>
    call<KeyMaterial>("ExportKey", id, withPrivate),
  copyPublicKeyToHost: (hostId: string, keyId: string) =>
    call<void>("CopyPublicKeyToHost", hostId, keyId),

  // ---------- 收藏 ----------
  listFavorites: () => call<FavoritesDoc>("ListFavorites"),
  saveCommand: (cmd: CommandInput) => call<Command>("SaveCommand", cmd),
  deleteCommand: (id: string) => call<void>("DeleteCommand", id),
  touchCommand: (id: string) => call<void>("TouchCommand", id),
  moveCommand: (id: string, folderId: string) =>
    call<void>("MoveCommand", id, folderId),
  createFolder: (name: string, parentId: string) =>
    call<Folder>("CreateFolder", name, parentId),
  renameFolder: (id: string, name: string) =>
    call<void>("RenameFolder", id, name),
  deleteFolder: (id: string) =>
    call<{ moved_commands: number }>("DeleteFolder", id),

  // ---------- 历史 ----------
  listHistory: (keyword: string, limit: number) =>
    call<HistoryEntry[]>("ListHistory", keyword, limit),
  /** 分页读取历史；offset 以"匹配 keyword 的条目"计数，供滚动加载使用。 */
  listHistoryPage: (keyword: string, offset: number, limit: number) =>
    call<HistoryPage>("ListHistoryPage", keyword, offset, limit),
  recordCommand: (input: {
    session_id: string;
    command: string;
    source: string;
  }) => call<HistoryEntry>("RecordCommand", input),
  deleteHistory: (id: string) => call<void>("DeleteHistory", id),
  clearHistory: () => call<void>("ClearHistory"),
  historyStats: () => call<HistoryStats>("GetHistoryStats"),

  // ---------- 会话 ----------
  openSession: (req: {
    host_id: string;
    cols: number;
    rows: number;
    title: string;
    /** 前端生成的日志关联 ID：会话 ID 产生前就能收到连接日志事件。 */
    log_id?: string;
  }) => call<SessionInfo>("OpenSession", req),
  closeSession: (id: string) => call<void>("CloseSession", id),
  writeSession: (id: string, dataB64: string) =>
    call<void>("WriteSession", id, dataB64),
  resizeSession: (id: string, cols: number, rows: number) =>
    call<void>("ResizeSession", id, cols, rows),
  listSessions: () => call<SessionInfo[]>("ListSessions"),
  uploadToSession: (id: string, paths: string[]) =>
    call<void>("UploadToSession", id, paths),

  // ---------- 传输 ----------
  upload: (req: TransferRequest) => call<TransferTask[]>("Upload", req),
  download: (req: TransferRequest) => call<TransferTask[]>("Download", req),
  cancelTransfer: (id: string) => call<void>("CancelTransfer", id),
  listTransfers: () => call<TransferTask[]>("ListTransfers"),
  clearFinishedTransfers: () => call<void>("ClearFinishedTransfers"),
  listRemote: (req: RemoteListRequest) =>
    call<RemoteListResult>("ListRemote", req),
  remoteHome: (sessionId: string, hostId: string) =>
    call<string>("RemoteHome", sessionId, hostId),
  remoteMkdir: (req: RemoteListRequest) => call<void>("RemoteMkdir", req),
  remoteRemove: (req: RemoteListRequest) => call<void>("RemoteRemove", req),
  runScpCommand: (command: string) => call<ScpResult>("RunScpCommand", command),

  // ---------- 设置 ----------
  getSettings: () => call<Settings>("GetSettings"),
  savePreferences: (prefs: Preferences) =>
    call<Preferences>("SavePreferences", prefs),
  knownHosts: () => call<Record<string, string>>("KnownHosts"),
  forgetHostKey: (address: string) => call<void>("ForgetHostKey", address),

  // ---------- GitHub 同步 ----------
  syncStatus: () => call<SyncStatus>("SyncStatus"),
  syncLoginStart: () => call<LoginSession>("SyncLoginStart"),
  syncLoginPoll: () => call<LoginSession>("SyncLoginPoll"),
  syncLoginCancel: () => call<void>("SyncLoginCancel"),
  syncLogout: () => call<void>("SyncLogout"),
  syncNow: () => call<void>("SyncNow"),
  syncSetGistId: (id: string) => call<void>("SyncSetGistID", id),
  syncSetPassword: (password: string) => call<void>("SyncSetPassword", password),
  syncSetOptions: (syncPasswords: boolean, syncKeys: boolean) =>
    call<void>("SyncSetOptions", syncPasswords, syncKeys),
  syncNotifyActive: () => call<void>("SyncNotifyActive"),
};

/** 订阅后端事件，返回取消订阅函数。 */
export function onEvent<T>(name: string, handler: (payload: T) => void): () => void {
  const off = Events.On(name, (event: { data: T }) => {
    handler(event.data);
  });
  return typeof off === "function" ? (off as () => void) : () => undefined;
}

export const EVENTS = {
  terminalData: "terminal:data",
  terminalState: "terminal:state",
  sessionLog: "session:log",
  transferState: "transfer:state",
  transferTask: "transfer:task",
  hostKey: "hostkey:event",
  notify: "app:notify",
  syncState: "sync:state",
  syncApplied: "sync:applied",
  checkUpdates: "terminal-fly:check-updates",
  openSettings: "terminal-fly:open-settings",
  /** 后端宣告「用户可见的更新流程已开始」（后台静默检查不发）。 */
  updateStarted: "terminal-fly:update-started",
  /** 更新器事件之外、由本项目补报的失败（如替换二进制失败）。 */
  updateFailed: "terminal-fly:update-failed",
  /** 以下来自 Wails 更新器，payload 见 stores/update.ts 的注释。 */
  updateAvailable: "wails:updater:update-available",
  updateNone: "wails:updater:no-update",
  updateDownloadStarted: "wails:updater:download-started",
  updateProgress: "wails:updater:download-progress",
  updateDownloadComplete: "wails:updater:download-complete",
  updateVerifying: "wails:updater:verifying",
  updateInstalling: "wails:updater:installing",
  updateReady: "wails:updater:update-ready",
  updateError: "wails:updater:error",
} as const;

/**
 * 请求后端执行一次更新：检查 → 下载 → 校验 → 自动替换并重启。
 *
 * 后端在独立 goroutine 里跑完整流程，前端只通过事件画进度条，
 * 所以关掉设置页或隐藏窗口都不会中断。
 */
export function requestUpdateCheck(): void {
  void Events.Emit(EVENTS.checkUpdates, null);
}
