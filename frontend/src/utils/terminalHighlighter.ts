/**
 * 终端输出着色器。
 *
 * 在 xterm.write 之前对后端送来的字节流做轻量词法着色：提示符后的命令行
 * 给命令名/选项上色，普通输出里的文件路径给文件名上色。
 *
 * 设计约束：
 * 1. 字节级处理，避免把任意 UTF-8 / 二进制输出解码成字符串造成损坏。
 * 2. 所有控制序列原样透传；只插入 SGR，并在 token 结束后恢复原 SGR 状态。
 * 3. 备用屏幕、二进制密度高的 chunk 直接透传，避免影响 vim/less/zmodem。
 * 4. token 与转义序列都可能跨 chunk，保留必要状态，保证半截数据不被误判。
 * 5. 命令行 token 逐字节写屏，避免用户输入要等空格/回车才显示；普通输出
 *    才缓冲到 token 结束再着色（输出已生成，缓冲不产生可见延迟）。
 * 6. readline 召回历史命令时用「光标定位 + 只重写行尾 + EL 擦除」局部重绘，
 *    这段文本必须原样立即写屏，不能缓存、也不能插入着色 SGR。
 */

type TokenKind = "command" | "flag" | "file";
/** null=尚未判定；plain=已判定为不着色，避免后续字节再触发着色。 */
type TokenDecision = TokenKind | "plain";

const COLORS: Record<TokenKind, string> = {
  command: "96", // 亮青：命令名
  flag: "93", // 亮黄：选项
  file: "94", // 亮蓝：路径/文件名
};

const MAX_TOKEN = 256;
/** 提示符识别只需行尾一小段可见文本，保留长度上限远小于整行。 */
const PROMPT_TAIL_MAX = 64;
const PROMPT_TAIL_KEEP = 32;
/** 可见字节超过此长度（异常长行/二进制碎片）时不再尝试提示符识别。 */
const MAX_PROMPT_LINE = 4096;

/** 行尾出现这些符号加空格，认为接下来是用户输入的命令行。 */
const PROMPT_RE = /[$#%>❯›][ \t]+$/;

/** 只给常见扩展名着色，避免把版本号、日期、普通单词当成文件。 */
const FILE_EXT_RE =
  /\.(?:ts|tsx|js|jsx|mjs|cjs|json|go|mod|sum|md|txt|rst|png|jpe?g|gif|svg|webp|pdf|zip|tar|gz|bz2|xz|sh|bash|ps1|bat|cmd|yml|yaml|toml|ini|conf|cfg|log|html?|css|scss|vue|db|sqlite3?|exe|dll|so|dylib|lock|env|gitignore)$/i;

function isWhitespace(b: number): boolean {
  return b === 0x20 || b === 0x09;
}

function looksLikeFile(bytes: number[]): boolean {
  if (bytes.length === 0) return false;
  let text = "";
  for (const b of bytes) text += String.fromCharCode(b);
  // URL 不是本地文件；数字/版本号也不是。
  if (text.includes("://") && !text.startsWith("file://")) return false;
  // shell 提示符（user@host:~$、[user@host ~]#）不是文件。
  if (/[$#%>❯›]$/.test(text)) return false;
  if (/^\d+(?:\.\d+)*$/.test(text)) return false;
  if (text.includes("/") || text.startsWith("~") || text.startsWith(".")) return true;
  return FILE_EXT_RE.test(text);
}

export class TerminalHighlighter {
  /**
   * 行尾可见文本（已解码、已剔除 ANSI），只保留末尾 PROMPT_TAIL_KEEP 个字符。
   * 提示符只在行尾匹配，因此维护这段有界尾部即可，无需每次空白字符都解码整行。
   */
  private visibleTail = "";
  /** 可见文本的增量 UTF-8 解码器，处理跨 chunk 的多字节字符。 */
  private readonly tailDecoder = new TextDecoder("utf-8");
  /** 1 字节视图，避免逐字节 append 时反复分配 Uint8Array。 */
  private readonly oneByte = new Uint8Array(1);
  /** 当前行可见字符数，仅用于超过阈值后停止无意义的尾部累积。 */
  private visibleCount = 0;
  /** 当前行已识别到提示符，后续 token 属于命令行。 */
  private inCommandLine = false;
  /** 命令行的第一个 token 已经着色。 */
  private commandTokenSeen = false;
  private token: number[] = [];
  private tokenKind: TokenDecision | null = null;
  private tokenOpen = false;
  /** 远端最近一次 SGR 参数，用来在自定义颜色结束后还原。 */
  private sgr = "";
  /** 跨 chunk 未完整的转义序列。 */
  private pendingEscape: number[] = [];
  /** readline 局部重绘中：后续字节原样写屏，不缓存、不着色。 */
  private redraw = false;

  reset(): void {
    this.clearVisibleTail();
    this.inCommandLine = false;
    this.commandTokenSeen = false;
    this.token = [];
    this.tokenKind = null;
    this.tokenOpen = false;
    this.sgr = "";
    this.pendingEscape = [];
    this.redraw = false;
  }

  /** 把一段终端输出转换成带高亮 SGR 的字节流；enabled=false 时原样返回。 */
  transform(bytes: Uint8Array, enabled = true): Uint8Array {
    if (bytes.length === 0) return bytes;

    // 全屏程序 / 疑似二进制协议时本块只做透传，但不能丢掉上一块暂存的 token：
    // readline 重绘会连发 \b，只有几个字节的短块很容易被误判成二进制；
    // 一旦在这里直接 reset()，已经暂存、还没写屏的提示符文本（含当前目录）
    // 就会整段消失，表现为上/下键召回的历史命令“盖掉”了提示符。
    if (!enabled || this.looksBinary(bytes)) {
      const out: number[] = [];
      this.flushToken(out, false);
      this.reset();
      if (out.length === 0) return bytes;
      const merged = new Uint8Array(out.length + bytes.length);
      merged.set(out, 0);
      merged.set(bytes, out.length);
      return merged;
    }

    const out: number[] = [];
    let start = 0;

    // 先尝试补齐上一块未完成的转义序列。
    if (this.pendingEscape.length > 0) {
      const oldLength = this.pendingEscape.length;
      const merged = [...this.pendingEscape, ...bytes];
      const end = this.escapeEnd(merged, 0);
      if (end < 0) {
        this.pendingEscape = merged;
        // 转义序列不属于可见文本，不喂入 visibleTail。
        for (const b of bytes) out.push(b);
        return Uint8Array.from(out);
      }
      // 上一块已经输出过 pendingEscape，这里只补发新到的那部分字节。
      // merged 中新增部分的起点是 oldLength；而新 chunk 里已消费的字节数是 end-oldLength。
      const emitFrom = oldLength;
      for (let i = emitFrom; i < end; i += 1) out.push(merged[i]!);
      this.recordSgr(merged, 0, end);
      if (this.isCursorMove(merged, 0, end)) this.redraw = true;
      this.pendingEscape = [];
      start = end - oldLength;
    }

    for (let i = start; i < bytes.length; i += 1) {
      const b = bytes[i]!;

      if (b === 0x1b) {
        this.flushToken(out, true);
        const end = this.escapeEnd(bytes, i);
        if (end < 0) {
          // 序列被 chunk 截断：原样保留，等下一块补齐后再解析。
          this.pendingEscape = Array.from(bytes.slice(i));
          for (let j = i; j < bytes.length; j += 1) out.push(bytes[j]!);
          break;
        }
        for (let j = i; j < end; j += 1) out.push(bytes[j]!);
        this.recordSgr(bytes, i, end);
        if (this.isCursorMove(bytes, i, end)) this.redraw = true;
        i = end - 1;
        continue;
      }

      if (b === 0x0a) {
        // LF：结束当前行。
        this.flushToken(out, true);
        out.push(b);
        this.clearVisibleTail();
        this.inCommandLine = false;
        this.commandTokenSeen = false;
        this.redraw = false;
        continue;
      }

      if (b === 0x0d) {
        this.flushToken(out, true);
        out.push(b);
        // \r 回到行首：readline 会用「\r + 提示符 + 历史命令」重绘整行。
        // 不清状态的话重绘出的提示符不会被重新识别，召回的命令会被当成
        // 上一条命令的续行而着色错乱。
        this.clearVisibleTail();
        this.inCommandLine = false;
        this.commandTokenSeen = false;
        this.redraw = true;
        continue;
      }

      if (isWhitespace(b)) {
        this.flushToken(out, true);
        out.push(b);
        this.appendVisibleByte(b);
        this.detectPrompt();
        continue;
      }

      if (this.redraw) {
        // readline 召回历史命令时只重写行尾的若干字符，并紧跟 CUP/EL 控制序列。
        // 这里原样逐字节写屏，既不缓存也不插入 SGR，避免最后几个字符错位。
        this.appendVisibleByte(b);
        out.push(b);
        continue;
      }

      this.appendVisibleByte(b);

      if (this.inCommandLine) {
        // 用户输入必须逐字节立即写屏。缓存到分隔符会导致字符要等空格/回车才显示。
        // 因此命令行只在 token 首字节判定颜色；相对路径/扩展名路径不在此处着色。
        if (this.tokenKind === null) {
          if (!this.commandTokenSeen) {
            this.tokenKind = "command";
            this.commandTokenSeen = true;
            this.openToken(out);
          } else if (b === 0x2d) {
            this.tokenKind = "flag";
            this.openToken(out);
          } else if (b === 0x2f || b === 0x7e || b === 0x2e) {
            this.tokenKind = "file";
            this.openToken(out);
          } else {
            this.tokenKind = "plain";
          }
        }
        out.push(b);
      } else {
        // 普通输出整块到达，缓冲到 token 结束再判定文件，避免把提示符
        // （例如 user@host:~$）里的 ~ 误判成路径。
        this.token.push(b);
        if (this.token.length >= MAX_TOKEN) this.flushToken(out, true);
      }
    }

    // 交互式问答（read、脚本提示等）的输入回显不带命令提示符，也不一定
    // 紧跟空白/换行；若把 token 留到分隔符才写出，用户敲入的字符会一直
    // 不可见。每个 chunk 结束时立即刷出，保证回显逐块即时上屏。
    this.flushToken(out, true);

    return Uint8Array.from(out);
  }

  /** 光标定位/移动序列：其后是 readline 的局部重绘文本，必须原样写屏。 */
  private isCursorMove(bytes: ArrayLike<number>, start: number, end: number): boolean {
    if (end < start + 3 || bytes[start + 1] !== 0x5b) return false;
    const final = bytes[end - 1]!;
    // H/f=绝对定位，A/B/C/D=相对移动，E/F=下一/上一行首，G=绝对列。
    return (
      final === 0x48 || final === 0x66 ||
      final === 0x41 || final === 0x42 || final === 0x43 || final === 0x44 ||
      final === 0x45 || final === 0x46 || final === 0x47
    );
  }

  /** 返回转义序列的结束下标（不含）；数据不完整时返回 -1。 */
  private escapeEnd(bytes: ArrayLike<number>, start: number): number {
    if (start + 1 >= bytes.length) return -1;
    const second = bytes[start + 1]!;

    if (second === 0x5b) {
      // CSI: ESC [ params final
      for (let i = start + 2; i < bytes.length; i += 1) {
        const b = bytes[i]!;
        if (b >= 0x40 && b <= 0x7e) return i + 1;
      }
      return -1;
    }

    if (second === 0x5d) {
      // OSC: ESC ] payload BEL 或 ESC \
      for (let i = start + 2; i < bytes.length; i += 1) {
        if (bytes[i] === 0x07) return i + 1;
        if (bytes[i] === 0x1b && bytes[i + 1] === 0x5c) return i + 2;
        if (bytes[i + 1] === undefined) return -1;
      }
      return -1;
    }

    // 其它两字节转义序列。
    return start + 2;
  }

  private recordSgr(bytes: ArrayLike<number>, start: number, end: number): void {
    if (bytes[start + 1] !== 0x5b || bytes[end - 1] !== 0x6d) return;
    let params = "";
    for (let i = start + 2; i < end - 1; i += 1) params += String.fromCharCode(bytes[i]!);
    this.sgr = params;
  }

  /** 逐字节累积"行尾可见文本"：流式解码多字节字符，只保留末尾一小段。 */
  private appendVisibleByte(b: number): void {
    this.oneByte[0] = b;
    const decoded = this.tailDecoder.decode(this.oneByte, { stream: true });
    if (decoded) {
      this.visibleTail += decoded;
      if (this.visibleTail.length > PROMPT_TAIL_MAX) {
        this.visibleTail = this.visibleTail.slice(-PROMPT_TAIL_KEEP);
      }
    }
    this.visibleCount += 1;
  }

  /** 换行/回车/重置时清空可见尾部，并丢弃解码器里未凑齐的多字节残片。 */
  private clearVisibleTail(): void {
    this.visibleTail = "";
    this.visibleCount = 0;
    this.tailDecoder.decode();
  }

  private detectPrompt(): void {
    // 只在行尾匹配，检查有界尾部即可；避免每次空白字符都解码整行 + 正则替换 ANSI。
    if (this.inCommandLine || this.visibleTail.length === 0 || this.visibleCount > MAX_PROMPT_LINE) return;
    if (PROMPT_RE.test(this.visibleTail)) {
      this.inCommandLine = true;
      this.commandTokenSeen = false;
      // 提示符重绘完成，后续输入恢复正常着色。
      this.redraw = false;
    }
  }

  private openToken(out: number[]): void {
    if (this.tokenOpen || this.tokenKind === null || this.tokenKind === "plain") return;
    this.tokenOpen = true;
    const prefix = `\x1b[${COLORS[this.tokenKind]}m`;
    for (const ch of prefix) out.push(ch.charCodeAt(0));
  }

  private flushToken(out: number[], checkFile: boolean): void {
    if (this.token.length > 0) {
      if (this.tokenKind === null && checkFile && looksLikeFile(this.token)) {
        this.tokenKind = "file";
        this.openToken(out);
      }
      for (const b of this.token) out.push(b);
    }
    // 命令行的 token 已逐字节写出，这里只负责在结束时恢复原 SGR。
    if (this.tokenOpen) {
      const restore = `\x1b[${this.sgr || "0"}m`;
      for (const ch of restore) out.push(ch.charCodeAt(0));
    }
    this.token = [];
    this.tokenKind = null;
    this.tokenOpen = false;
  }

  /** 控制字符过密时按二进制处理，避免误伤 zmodem / 非文本协议。 */
  private looksBinary(bytes: Uint8Array): boolean {
    // 太短的块样本不足，几乎都是 shell 重绘片段；按二进制处理只会误伤。
    if (bytes.length < 64) return false;
    let control = 0;
    for (const b of bytes) {
      // \b 是 readline 回退光标的常规手段，不是二进制特征。
      if (b === 0x1b || b === 0x09 || b === 0x0a || b === 0x0d || b === 0x08) continue;
      if (b < 0x20 || b === 0x7f) control += 1;
    }
    return control > Math.max(4, bytes.length * 0.1);
  }
}
