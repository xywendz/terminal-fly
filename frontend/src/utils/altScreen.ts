/**
 * 备用屏幕（alternate screen）探测器。
 *
 * less / vim / top / htop 等全屏程序会发送 `ESC[?1049h` 切换到备用屏幕，
 * 退出时发送 `ESC[?1049l`。命令采集器需要知道这段区间：期间用户敲的键
 * 是给全屏程序的，不是 shell 命令；退出后还必须丢弃残留的按键，
 * 否则它们会拼到下一条命令前面。
 *
 * 终端输出可能跨 chunk 截断序列，所以保留 7 字节尾巴与下一块拼接。
 * 检测直接在字节上单遍扫描（不再把整块逐字节拼成字符串、再对每个块做
 * 3~4 次 includes）；所有目标序列都以 ESC [ ? 开头，用前缀快速排除绝大多数位置。
 */

const ESC = 0x1b;
const LBRACKET = 0x5b;
const QUESTION = 0x3f;

/** ESC [ ? 1049 / 1047 / 47 h —— 进入备用屏幕。 */
const ENTER: ReadonlyArray<readonly number[]> = [
  [0x1b, 0x5b, 0x3f, 0x31, 0x30, 0x34, 0x39, 0x68],
  [0x1b, 0x5b, 0x3f, 0x31, 0x30, 0x34, 0x37, 0x68],
  [0x1b, 0x5b, 0x3f, 0x34, 0x37, 0x68],
];
/** 同上，末字节 l —— 退出备用屏幕。 */
const LEAVE: ReadonlyArray<readonly number[]> = [
  [0x1b, 0x5b, 0x3f, 0x31, 0x30, 0x34, 0x39, 0x6c],
  [0x1b, 0x5b, 0x3f, 0x31, 0x30, 0x34, 0x37, 0x6c],
  [0x1b, 0x5b, 0x3f, 0x34, 0x37, 0x6c],
];
/** 最长序列 8 字节，保留 7 字节即可覆盖任意跨界截断。 */
const TAIL = 7;

export type AltScreenEvent = 0 | 1 | -1;

export class AltScreenDetector {
  private tail: number[] = [];

  /** 返回 1 = 进入全屏，-1 = 退出全屏，0 = 无事件。 */
  feed(bytes: Uint8Array): AltScreenEvent {
    const tail = this.tail;
    const tailLen = tail.length;
    const total = tailLen + bytes.length;
    // tail + bytes 的逻辑视图，不真正拼接，避免整块拷贝。
    const at = (k: number): number => (k < tailLen ? tail[k]! : bytes[k - tailLen]!);

    const matches = (pos: number, seq: readonly number[]): boolean => {
      if (pos + seq.length > total) return false;
      for (let q = 0; q < seq.length; q += 1) {
        if (at(pos + q) !== seq[q]) return false;
      }
      return true;
    };

    let entered = false;
    let left = false;
    for (let p = 0; p < total; p += 1) {
      if (at(p) !== ESC || at(p + 1) !== LBRACKET || at(p + 2) !== QUESTION) continue;
      for (const seq of ENTER) if (matches(p, seq)) entered = true;
      for (const seq of LEAVE) if (matches(p, seq)) left = true;
    }
    // 与旧实现一致：先判进入、再判离开，同一 chunk 两者都有时离开优先。
    const event: AltScreenEvent = left ? -1 : entered ? 1 : 0;

    // 只保留末尾 7 字节供下一块拼接；完整序列至少 6 字节，不会整段残留在尾巴里
    // 而被重复上报（行为与旧实现一致）。
    const next: number[] = [];
    for (let k = Math.max(0, total - TAIL); k < total; k += 1) next.push(at(k));
    this.tail = next;
    return event;
  }

  reset(): void {
    this.tail = [];
  }
}
