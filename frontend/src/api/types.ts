// 与 Go 侧 internal/domain 保持一致的 TypeScript 类型定义。
// 命名转换由 wails 的 JSON 序列化规则决定：Go 结构体 tag 为 snake_case，
// 因此这里统一使用 snake_case 字段名。

export type HostKind = "ssh" | "wsl";
export type AuthMethod = "password" | "key" | "agent" | "keyboard-interactive";
export type HostKeyPolicy = "strict" | "tofu" | "insecure";
export type SessionStatus = "connecting" | "active" | "closed" | "error";
export type SessionLogLevel = "info" | "success" | "error";
export type TransferDirection = "upload" | "download";
export type TransferStatus = "pending" | "running" | "done" | "failed" | "canceled";
export type KeyType = "ed25519" | "rsa-2048" | "rsa-4096" | "ecdsa-p256";

/** 连接日志事件：会话建立前由 log_id 关联占位标签页。 */
export interface SessionLogEvent {
  log_id: string;
  session_id: string;
  time: string;
  level: SessionLogLevel;
  message: string;
}

export interface Host {
  id: string;
  name: string;
  group: string;
  kind?: HostKind;
  address: string;
  port: number;
  username: string;
  auth_method: AuthMethod;
  key_id: string;
  terminal_type: string;
  charset: string;
  proxy_command: string;
  /** 前置跳板机的主机 ID，缺省表示直连；与 proxy_command 互斥。 */
  jump_host_id?: string;
  /** 以下三个字段仅 kind === "wsl" 时有效。 */
  wsl_distro?: string;
  wsl_user?: string;
  wsl_dir?: string;
  tags: string[] | null;
  color: string;
  notes: string;
  has_password: boolean;
  key_has_passphrase: boolean;
  created_at: string;
  updated_at: string;
  last_used_at?: string;
}

/**
 * HostDraft 是提交给后端的主机字段。
 *
 * 不含 created_at / updated_at / last_used_at / has_password / key_has_passphrase：
 * 这些由服务端维护。曾经直接传完整 Host 导致新建主机时 `created_at: ""`
 * 让 Wails 的 time.Time 解码器报 RFC3339 解析错误。
 */
export interface HostDraft {
  id: string;
  name: string;
  group: string;
  kind: HostKind;
  address: string;
  port: number;
  username: string;
  auth_method: AuthMethod;
  key_id: string;
  terminal_type: string;
  charset: string;
  proxy_command: string;
  jump_host_id: string;
  wsl_distro: string;
  wsl_user: string;
  wsl_dir: string;
  tags: string[] | null;
  color: string;
  notes: string;
}

export interface HostInput {
  host: HostDraft;
  /** null 表示"保持不变"；空串表示"清除"；非空表示"写入" */
  password: string | null;
  passphrase: string | null;
}

export interface KeyMeta {
  id: string;
  name: string;
  type: KeyType;
  public_key: string;
  fingerprint: string;
  comment: string;
  has_passphrase: boolean;
  source: string;
  created_at: string;
}

export interface KeyInput {
  name: string;
  type: KeyType;
  comment: string;
  passphrase: string;
  private_key: string;
}

export interface KeyMaterial {
  public_key: string;
  private_key?: string;
  fingerprint: string;
}

export interface Folder {
  id: string;
  name: string;
  parent_id: string;
  sort: number;
  created_at: string;
}

export interface Command {
  id: string;
  name: string;
  command: string;
  description: string;
  folder_id: string;
  host_id: string;
  tags: string[] | null;
  usage_count: number;
  last_used_at?: string;
  created_at: string;
  updated_at: string;
}

export interface FavoritesDoc {
  folders: Folder[];
  commands: Command[];
}

/** CommandInput 是提交给后端的收藏命令字段，时间戳与使用次数由服务端维护。 */
export interface CommandInput {
  id: string;
  name: string;
  command: string;
  description: string;
  folder_id: string;
  host_id: string;
  tags: string[] | null;
}

export interface HistoryEntry {
  id: string;
  at: string;
  host_id: string;
  host_name: string;
  session_id: string;
  command: string;
  source: string;
  exit_code: number;
  duration_ms: number;
}

export interface HistoryStats {
  total: number;
  today: number;
  hosts: number;
}

/** 命令历史的一页，用于滚动加载。 */
export interface HistoryPage {
  items: HistoryEntry[];
  /** 匹配关键字后的全量条数，不只是本页。 */
  total: number;
  has_more: boolean;
}

export interface SessionInfo {
  id: string;
  host_id: string;
  host_name: string;
  kind?: HostKind;
  address: string;
  username: string;
  title: string;
  status: SessionStatus;
  cols: number;
  rows: number;
  started_at: string;
  ended_at?: string;
  exit_reason: string;
  /** 本次会话经过的跳板机名称（拨号顺序）。 */
  jump_hosts?: string[] | null;
  transferring: boolean;
}

export interface RemoteEntry {
  name: string;
  path: string;
  is_dir: boolean;
  size: number;
  mode: string;
  mod_time: string;
}

export interface RemoteListResult {
  path: string;
  entries: RemoteEntry[];
}

export interface TransferTask {
  id: string;
  session_id: string;
  host_id: string;
  direction: TransferDirection;
  local_path: string;
  remote_path: string;
  name: string;
  total: number;
  transferred: number;
  speed: number;
  status: TransferStatus;
  error: string;
  started_at: string;
  finished_at?: string;
}

export interface Preferences {
  theme: string;
  font_family: string;
  font_size: number;
  line_height: number;
  cursor_style: string;
  scrollback: number;
  copy_on_select: boolean;
  capture_history: boolean;
  host_key_policy: HostKeyPolicy;
  download_dir: string;
  upload_dir: string;
  history_limit: number;
  confirm_close: boolean;
  click_behavior: "insert" | "execute";
  language: string;
}

export interface Settings {
  preferences: Preferences;
  data_dir: string;
  version: string;
  cipher_name: string;
  platform: string;
}

export interface AppInfo {
  version: string;
  data_dir: string;
  cipher_name: string;
  repository: string;
}

export interface TestHostResult {
  ok: boolean;
  message: string;
  server_version?: string;
  duration_ms: number;
}

export interface HostKeyEvent {
  address: string;
  key_type: string;
  fingerprint: string;
  trusted: boolean;
  changed: boolean;
  first_seen: boolean;
}

export interface ScpResult {
  spec: string;
  host_id: string;
  host_name: string;
  upload: boolean;
  tasks: TransferTask[];
}

export interface TerminalDataEvent {
  session_id: string;
  /** base64 编码的原始字节 */
  data: string;
}

export interface NotifyEvent {
  level: "info" | "success" | "warning" | "error";
  message: string;
}

/** GitHub 同步状态。time.Time 零值在 JSON 中可能被序列化为空串，展示时需容错。 */
export interface SyncStatus {
  logged_in: boolean;
  login?: string;
  /** disabled | login | idle | syncing | error */
  state: string;
  last_success_at?: string;
  last_error?: string;
  gist_id?: string;
  /** GitHub API 限流恢复时间；该时间之前不会发起同步请求 */
  rate_limited_until?: string;
  /** 是否把主机密码 / 私钥与 passphrase 加密后同步 */
  sync_passwords: boolean;
  sync_keys: boolean;
  has_sync_password: boolean;
  /** 远端含加密凭证但本机口令缺失或不正确 */
  secrets_locked: boolean;
}

/** 设备码授权过程中展示给用户的公开信息。 */
export interface LoginSession {
  user_code: string;
  verification_uri: string;
  expires_at?: string;
  /** pending | success | expired | denied | none */
  status: string;
}

export interface SyncEvent extends SyncStatus {
  login_session?: LoginSession;
}

export interface SyncAppliedEvent {
  missing_private_keys?: number;
}

/** 本机已安装的 WSL 发行版。unavailable 为前端编辑历史配置时的本地标记。 */
export interface WSLDistro {
  name: string;
  version: number;
  is_default: boolean;
  unavailable?: boolean;
}

/** 后端 WSLStatus 的返回值。 */
export interface WSLStatus {
  available: boolean;
  reason?: string;
  distros: WSLDistro[];
}
