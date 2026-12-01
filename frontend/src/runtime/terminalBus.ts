/**
 * 终端数据分发：全局只订阅一次 Wails 事件，再按会话 ID 路由到对应终端。
 *
 * 缓冲设计：连接建立后远端会立即吐出登录 banner 与提示符，而终端组件要等到
 * 会话信息返回、标签页渲染完成后才订阅。若直接丢弃这段输出，用户会看到一片
 * 空白的终端。因此这里为尚无订阅者的会话暂存输出，等订阅时一次性回放。
 */

type DataHandler = (bytes: Uint8Array) => void;

/** 每个会话最多暂存的字节数，超出后丢弃最早的数据。 */
const MAX_PENDING_BYTES = 256 * 1024;

const handlers = new Map<string, Set<DataHandler>>();
const pending = new Map<string, Uint8Array[]>();

export function onTerminalData(sessionId: string, handler: DataHandler): () => void {
  let set = handlers.get(sessionId);
  if (!set) {
    set = new Set();
    handlers.set(sessionId, set);
  }
  set.add(handler);

  // 回放订阅前到达的输出。
  const buffered = pending.get(sessionId);
  if (buffered) {
    pending.delete(sessionId);
    for (const chunk of buffered) handler(chunk);
  }

  return () => {
    const current = handlers.get(sessionId);
    if (!current) return;
    current.delete(handler);
    if (current.size === 0) handlers.delete(sessionId);
  };
}

export function dispatchTerminalData(sessionId: string, bytes: Uint8Array): void {
  const set = handlers.get(sessionId);
  if (!set || set.size === 0) {
    const list = pending.get(sessionId) ?? [];
    list.push(bytes);
    let total = list.reduce((sum, chunk) => sum + chunk.length, 0);
    while (total > MAX_PENDING_BYTES && list.length > 1) {
      total -= list.shift()!.length;
    }
    pending.set(sessionId, list);
    return;
  }
  for (const handler of set) {
    handler(bytes);
  }
}

export function clearTerminalHandlers(sessionId: string): void {
  handlers.delete(sessionId);
  pending.delete(sessionId);
}
