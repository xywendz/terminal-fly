/**
 * 连接日志与占位标签页状态。
 *
 * 点击连接后立刻创建一个"连接日志"标签页，等待 SSH 建链完成再替换成
 * 真正的终端。后端的 session:log 事件用前端生成的 log_id 关联，因此
 * 日志可以在会话 ID 产生之前就开始流入。
 *
 * 这层是模块级状态（不放 Pinia）：日志是高频追加的行级数据，
 * 不需要进响应式依赖图之外的跨组件共享，组件直接读取即可。
 */
import { reactive } from "vue";

import type { SessionLogEvent } from "../api/types";

export interface ConnectLogEntry {
  time: string;
  level: SessionLogEvent["level"];
  message: string;
}

const MAX_ENTRIES = 300;

const logs = reactive<Record<string, ConnectLogEntry[]>>({});
/** 正在连接中的占位标签页（连接成功或失败后移除）。 */
const connecting = reactive<Record<string, boolean>>({});
/** 连接失败但仍保留日志标签页的会话 ID。 */
const failed = reactive<Record<string, boolean>>({});

export function beginConnect(logId: string): void {
  connecting[logId] = true;
  delete failed[logId];
  logs[logId] = [];
}

export function appendConnectLog(logId: string, entry: ConnectLogEntry): void {
  let list = logs[logId];
  if (!list) {
    list = [];
    logs[logId] = list;
  }
  list.push(entry);
  if (list.length > MAX_ENTRIES) list.splice(0, list.length - MAX_ENTRIES);
}

export function completeConnect(logId: string, sessionId: string): void {
  delete connecting[logId];
  delete failed[logId];
  // 日志迁到真实会话 ID 名下，断开重连等场景仍可追溯。
  if (logId !== sessionId) {
    logs[sessionId] = logs[logId] ?? [];
    delete logs[logId];
  }
}

export function failConnect(logId: string, message: string): void {
  delete connecting[logId];
  failed[logId] = true;
  appendConnectLog(logId, {
    time: new Date().toLocaleTimeString("zh-CN", { hour12: false }),
    level: "error",
    message,
  });
}

export function isConnecting(logId: string): boolean {
  return !!connecting[logId];
}

export function isFailed(logId: string): boolean {
  return !!failed[logId];
}

export function hasConnectLog(id: string): boolean {
  return (logs[id]?.length ?? 0) > 0;
}

export function getConnectLog(id: string): ConnectLogEntry[] {
  return logs[id] ?? [];
}

export function clearConnectLog(id: string): void {
  delete logs[id];
  delete connecting[id];
  delete failed[id];
}
