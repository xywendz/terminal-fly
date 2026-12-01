/**
 * 备用屏幕（alternate screen）探测器。
 *
 * less / vim / top / htop 等全屏程序会发送 `ESC[?1049h` 切换到备用屏幕，
 * 退出时发送 `ESC[?1049l`。命令采集器需要知道这段区间：期间用户敲的键
 * 是给全屏程序的，不是 shell 命令；退出后还必须丢弃残留的按键，
 * 否则它们会拼到下一条命令前面。
 *
 * 终端输出可能跨 chunk 截断序列，所以保留 7 字节尾巴与下一块拼接。
 */

const ENTER = ["\x1b[?1049h", "\x1b[?1047h", "\x1b[?47h"];
const LEAVE = ["\x1b[?1049l", "\x1b[?1047l", "\x1b[?47l"];
const TAIL = 7;

export type AltScreenEvent = 0 | 1 | -1;

export class AltScreenDetector {
  private tail = "";

  /** 返回 1 = 进入全屏，-1 = 退出全屏，0 = 无事件。 */
  feed(bytes: Uint8Array): AltScreenEvent {
    let text = "";
    for (const byte of bytes) text += String.fromCharCode(byte);

    const scan = this.tail + text;
    let event: AltScreenEvent = 0;
    for (const seq of ENTER) if (scan.includes(seq)) event = 1;
    for (const seq of LEAVE) if (scan.includes(seq)) event = -1;

    // 完整序列至少 8 字节，不可能整个落在 7 字节的尾巴里，
    // 所以这里只留尾巴既不会漏检，也不会把同一序列重复上报。
    this.tail = scan.slice(-TAIL);
    return event;
  }

  reset(): void {
    this.tail = "";
  }
}
