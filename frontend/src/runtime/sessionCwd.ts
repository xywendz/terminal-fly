/**
 * 每个 SSH 会话的远端当前目录。
 *
 * 传输面板打开时要落到"该连接当前所在的目录"，而不是固定 home。
 * 后端没有交互式 shell 的 cwd（另开 exec 通道跑 pwd 只会回到 home），
 * 所以这里在终端数据流上做轻量跟踪：
 *
 * 1. shell 提示里的 OSC 7 (`ESC]7;file://host/path BEL`) —— 最准确；
 * 2. 本地输入的 `cd` 命令 —— 覆盖大多数没有开启 OSC 7 的 shell；
 * 3. 两者都没有时，首次打开传输面板用 RemoteHome 取 home 作为基线。
 *
 * 这是 best-effort 的 UI 状态，不落盘、不影响 SSH 会话本身：猜错时用户
 * 仍可在传输面板里手动输入路径或点上级目录。
 */
import { api } from "../api/client";
import type { SessionInfo } from "../api/types";

const cwdBySession = new Map<string, string>();
const homeBySession = new Map<string, string>();
const previousBySession = new Map<string, string>();
const pendingBySession = new Map<string, string[]>();
const resolvingHome = new Map<string, Promise<string>>();
const oscBuffers = new Map<string, string>();

const OSC7_PREFIX = "\u001b]7;";
/**
 * OSC 7 只可能在一段输出的尾部出现，且下方扫描窗口本就限制为 256 字符；
 * 因此只需把 chunk 的最后这些字节转成字符串，避免对 64KB 大块逐字节拼串。
 */
const OSC_SCAN_TAIL = 256;

/** 读取会话当前目录；未知时返回空串。 */
export function getSessionCwd(sessionId: string): string {
  return cwdBySession.get(sessionId) ?? "";
}

/** 记录目录。rememberPrevious=false 用于 OSC 7 只同步显示、不制造 cd - 历史。 */
export function setSessionCwd(sessionId: string, path: string, rememberPrevious = true): void {
  const next = normalizePath(path);
  if (!next || next === cwdBySession.get(sessionId)) return;
  if (rememberPrevious && cwdBySession.has(sessionId)) {
    previousBySession.set(sessionId, cwdBySession.get(sessionId) ?? "");
  }
  cwdBySession.set(sessionId, next);
}

export function clearSessionCwd(sessionId: string): void {
  cwdBySession.delete(sessionId);
  homeBySession.delete(sessionId);
  previousBySession.delete(sessionId);
  pendingBySession.delete(sessionId);
  oscBuffers.delete(sessionId);
}

/**
 * 返回会话的当前目录，必要时异步取一次 home 作为基线。
 * 传入 null 时返回空串（还没有选中任何连接）。
 */
export async function ensureSessionCwd(session: SessionInfo | null): Promise<string> {
  if (!session) return "";
  const known = cwdBySession.get(session.id);
  if (known) return known;

  const home = await resolveHome(session);
  if (home) setSessionCwd(session.id, home, false);

  // 基线拿到之前用户可能已经 cd 过几次；按顺序补放，避免把目录重置成 home。
  const pending = pendingBySession.get(session.id) ?? [];
  pendingBySession.delete(session.id);
  if (home) {
    for (const command of pending) applyCd(session.id, command);
  }
  return cwdBySession.get(session.id) ?? home;
}

async function resolveHome(session: SessionInfo): Promise<string> {
  const cached = homeBySession.get(session.id);
  if (cached) return cached;
  let inflight = resolvingHome.get(session.id);
  if (!inflight) {
    inflight = api
      .remoteHome(session.id, session.host_id)
      .then((home) => {
        const value = normalizePath(home);
        if (value) homeBySession.set(session.id, value);
        return value;
      })
      .catch(() => "")
      .finally(() => resolvingHome.delete(session.id));
    resolvingHome.set(session.id, inflight);
  }
  return inflight;
}

/** 终端提交一条完整命令时调用，更新 cd / cd - 的目录状态。 */
export function trackShellCommand(sessionId: string, command: string): void {
  const text = command.trim();
  if (!text) return;
  // 只关心整行里的第一条简单命令；多行/管道后的 cd 无法可靠判断执行顺序。
  const first = text.split(/&&|\|\||;|^\s*\|\s*/)[0]?.trim() ?? "";
  const match = /^(?:builtin\s+)?cd\s*(?:-P|-L)?\s*(?:--\s*)?(.*)$/.exec(first);
  if (!match) return;

  const arg = (match[1] ?? "").trim();
  if (!cwdBySession.has(sessionId) && arg && arg !== "/" && !arg.startsWith("/") && arg !== "-") {
    // 还没有 home 基线时，相对 cd 无法求值；先排队，拿到基线后重放。
    const list = pendingBySession.get(sessionId) ?? [];
    if (list.length < 50) list.push(first);
    pendingBySession.set(sessionId, list);
    return;
  }
  applyCd(sessionId, first);
}

function applyCd(sessionId: string, command: string): void {
  const match = /^(?:builtin\s+)?cd\s*(?:-P|-L)?\s*(?:--\s*)?(.*)$/.exec(command.trim());
  if (!match) return;
  const arg = (match[1] ?? "").trim();
  const base = cwdBySession.get(sessionId) ?? homeBySession.get(sessionId) ?? "";
  if (!arg || arg === "~") {
    const home = homeBySession.get(sessionId);
    if (home) setSessionCwd(sessionId, home);
    return;
  }
  if (arg === "-") {
    const previous = previousBySession.get(sessionId);
    if (previous) {
      const current = cwdBySession.get(sessionId) ?? "";
      setSessionCwd(sessionId, previous, false);
      previousBySession.set(sessionId, current);
    }
    return;
  }
  if (arg.startsWith("~/") && homeBySession.get(sessionId)) {
    setSessionCwd(sessionId, joinPath(homeBySession.get(sessionId) ?? "", arg.slice(2)));
    return;
  }
  if (arg.startsWith("/")) {
    setSessionCwd(sessionId, arg);
    return;
  }
  if (base) setSessionCwd(sessionId, joinPath(base, arg));
}

/** 从终端输出字节里识别 OSC 7 目录上报，支持跨 chunk 截断。 */
export function trackTerminalOutput(sessionId: string, bytes: Uint8Array): void {
  let text = oscBuffers.get(sessionId) ?? "";
  // 只处理尾部窗口：此前逐字节遍历整个 chunk（可达 64KB）再 slice 丢掉绝大部分。
  const from = Math.max(0, bytes.length - OSC_SCAN_TAIL);
  for (let i = from; i < bytes.length; i += 1) text += String.fromCharCode(bytes[i]!);
  if (text.length > OSC_SCAN_TAIL) text = text.slice(-OSC_SCAN_TAIL);

  let cursor = 0;
  while (true) {
    const start = text.indexOf(OSC7_PREFIX, cursor);
    if (start < 0) break;
    const bel = text.indexOf("\u0007", start + OSC7_PREFIX.length);
    const st = text.indexOf("\u001b\\", start + OSC7_PREFIX.length);
    let end = -1;
    let terminatorLength = 0;
    if (bel >= 0 && (st < 0 || bel < st)) {
      end = bel;
      terminatorLength = 1;
    } else if (st >= 0) {
      end = st;
      terminatorLength = 2;
    }
    if (end < 0) break;
    applyOsc7(sessionId, text.slice(start + OSC7_PREFIX.length, end));
    cursor = end + terminatorLength;
  }
  oscBuffers.set(sessionId, text.slice(cursor));
}

function applyOsc7(sessionId: string, payload: string): void {
  let dir = payload;
  if (dir.startsWith("file://")) {
    const rest = dir.slice("file://".length);
    const slash = rest.indexOf("/");
    dir = slash >= 0 ? rest.slice(slash) : "/";
  }
  try {
    dir = decodeURIComponent(dir);
  } catch {
    /* 非法转义时按原样使用 */
  }
  if (dir.startsWith("/")) setSessionCwd(sessionId, dir, false);
}

function normalizePath(path: string): string {
  const trimmed = path.trim();
  if (!trimmed) return "";
  return trimmed.replace(/\/+$/, "") || "/";
}

function joinPath(base: string, relative: string): string {
  const parts = normalizePath(base).split("/").filter(Boolean);
  for (const segment of relative.split("/")) {
    if (!segment || segment === ".") continue;
    if (segment === "..") parts.pop();
    else parts.push(segment);
  }
  return "/" + parts.join("/");
}
