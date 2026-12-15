/**
 * 命令历史捕获器。
 *
 * 客户端无法直接知道远端 shell 执行了什么，因此这里在本地回显的输入流上做
 * 一个"行缓冲"：记录用户敲入的可见字符，回车时提交。
 *
 * 可靠性取舍：一旦出现方向键、Tab 补全等转义序列，本地缓冲就不再等于真实
 * 命令行（可能是从历史里召回的内容），此时把该行标记为不可信并放弃记录，
 * 宁可少记也不写入错误命令。
 *
 * 敏感信息：终端输出出现 password/passphrase/密码 等行尾提示时，紧随其后的
 * 输入整行丢弃；命令本身直接带出口令/令牌的（赋值、URL 凭据、sshpass 等）
 * 同样不提交。后端 RecordCommand 还有一道兜底过滤。
 */
/** 终端输出里的 ANSI 控制序列；剔除后再识别提示文本，避免颜色码干扰。 */
const ANSI_RE = /\u001b(?:\[[0-?]*[ -/]*[@-~]|\][^\u0007]*(?:\u0007|\u001b\\)|[@-_])/g;

/** 行尾出现这些提示时，下一行输入是密码/口令，不能记录。 */
const PASSWORD_PROMPT_RE =
  /(?:\b(?:password|passwd|passphrase|pass\s?phrase|pin)\b|口令|密码)[^\n:]{0,80}[:：]\s*$/i;

/** 命令里直接写出明文密钥的高置信模式；宁可少记，也不落盘明文。 */
const SENSITIVE_ASSIGN_RE =
  /(?:^|[\s;&|])(?:export\s+)?[A-Za-z0-9_]*(?:PASS(?:WORD|WD|PHRASE)?|SECRET|TOKEN|API_?KEY|PRIVATE_?KEY|CREDENTIAL)[A-Za-z0-9_]*\s*=\s*(?:"[^"]*"|'[^']*'|\S+)/i;
const SENSITIVE_FLAG_RE =
  /(?:^|\s)--(?:password|passphrase|token|secret|api[-_]?key|access[-_]?key)(?:=|\s)(?:"[^"]*"|'[^']*'|\S+)/i;
const URL_CREDENTIAL_RE = /:\/\/[^/\s:@]+:[^/\s@]+@/;
const BASIC_AUTH_RE =
  /(?:^|\s)(?:curl|wget)\b[^\n]*(?:-u|--user)(?:=|\s)(?:"[^"]*"|'[^']*'|[^\s/]+:[^\s@]+)/i;
const SSHPASS_RE = /(?:^|\s)sshpass\b/i;
const MYSQL_INLINE_PASSWORD_RE = /(?:^|\s)(?:mysql|mariadb|mysqladmin)\b[^\n]*\s-p\S+/i;
const DOCKER_LOGIN_PASSWORD_RE = /(?:^|\s)docker\s+login\b[^\n]*(?:-p|--password)(?:=|\s)/i;
const HTPASSWD_BATCH_RE = /(?:^|\s)htpasswd\b[^\n]*-[bB]/i;
const SUDO_STDIN_RE = /\b(?:echo|printf)\b[^\n|]*\|\s*(?:sudo\s+-S|su)\b/i;

function isInlineSecret(command: string): boolean {
  return (
    SENSITIVE_ASSIGN_RE.test(command) ||
    SENSITIVE_FLAG_RE.test(command) ||
    URL_CREDENTIAL_RE.test(command) ||
    BASIC_AUTH_RE.test(command) ||
    SSHPASS_RE.test(command) ||
    MYSQL_INLINE_PASSWORD_RE.test(command) ||
    DOCKER_LOGIN_PASSWORD_RE.test(command) ||
    HTPASSWD_BATCH_RE.test(command) ||
    SUDO_STDIN_RE.test(command)
  );
}

export class CommandTracker {
  private buffer = "";
  /** 本行是否出现过转义序列（内容不可信）。 */
  private dirty = false;
  /** 转义序列解析状态：0 普通 / 1 ESC / 2 CSI / 3 OSC / 4 OSC-ST */
  private escState = 0;
  /** less / vim / top 等全屏程序占用终端期间暂停采集。 */
  private suspended = false;
  /** 输出里刚出现过密码提示：接下来若干行输入是密码，不能记录。 */
  private secretLinesRemaining = 0;
  /** 终端输出尾部，用于跨 chunk 识别行尾的密码提示。 */
  private outputTail = "";
  private readonly outputDecoder = new TextDecoder("utf-8");

  reset(): void {
    this.buffer = "";
    this.dirty = false;
    this.escState = 0;
    // 不清 secretLinesRemaining：密码提示与回车提交可能分属不同的数据块。
  }

  /** 进入备用屏幕：清空未提交的行，且期间所有输入都不算命令。 */
  suspend(): void {
    this.suspended = true;
    this.secretLinesRemaining = 0;
    this.outputTail = "";
    this.reset();
  }

  /** 退出备用屏幕：丢弃全屏程序里残留的按键，重新从干净状态采集。 */
  resume(): void {
    this.suspended = false;
    this.secretLinesRemaining = 0;
    this.outputTail = "";
    this.reset();
  }

  /**
   * 喂入终端输出：识别行尾的密码提示，把紧随其后的输入标记为密码。
   * 输出可能跨 chunk 到来，所以保留一段尾部文本再按行判断。
   */
  observeOutput(bytes: Uint8Array): void {
    if (this.suspended) return;
    // 必须先喂入全部字节以推进流式解码器（UTF-8 可能跨块），但 ANSI 剥离
    // 与分行的正则只需作用于最终保留的 512 字符尾部，不必对整块输出做全局替换。
    const text = this.outputDecoder.decode(bytes, { stream: true });
    this.outputTail = (this.outputTail + text).slice(-512);

    const visible = this.outputTail.replace(ANSI_RE, "");
    const lines = visible.split("\n");
    const last = lines[lines.length - 1] ?? "";
    if (PASSWORD_PROMPT_RE.test(last)) {
      this.secretLinesRemaining = 1;
      this.outputTail = ""; // 同一提示不要反复触发
      // 提示到达前用户可能已抢先敲了几个字符，这些同样属于密码。
      this.buffer = "";
      this.dirty = false;
    }
  }

  /** 喂入一段输入，若本段触发了回车则返回被提交的命令。 */
  feed(data: string): string | null {
    if (this.suspended) return null;
    let committed: string | null = null;

    for (const ch of data) {
      const code = ch.charCodeAt(0);

      if (this.escState === 1) {
        if (ch === "[") this.escState = 2;
        else if (ch === "]") this.escState = 3;
        else this.escState = 0;
        continue;
      }
      if (this.escState === 2) {
        if (code >= 0x40 && code <= 0x7e) this.escState = 0;
        continue;
      }
      if (this.escState === 3) {
        if (ch === "\x07") this.escState = 0;
        else if (ch === "\x1b") this.escState = 4;
        continue;
      }
      if (this.escState === 4) {
        this.escState = 0;
        continue;
      }

      if (ch === "\r" || ch === "\n") {
        const command = this.buffer.trim();
        const secretLine = this.secretLinesRemaining > 0;
        if (secretLine) this.secretLinesRemaining -= 1;
        const trustworthy =
          !this.dirty && !secretLine && command.length > 0 && !isInlineSecret(command);
        this.reset();
        if (command && trustworthy) committed = command;
        continue;
      }

      if (ch === "\x1b") {
        // 转义序列：方向键、功能键、终端控制等，行内容不再可信。
        this.escState = 1;
        this.dirty = true;
        this.buffer = "";
        continue;
      }

      if (ch === "\x7f" || ch === "\b") {
        this.buffer = this.buffer.slice(0, -1);
        continue;
      }
      if (ch === "\x15") {
        // Ctrl+U 清空当前行
        this.buffer = "";
        continue;
      }
      if (ch === "\x03") {
        // Ctrl+C 中断：丢弃当前行；若正在密码提示下，等于取消这次输入。
        this.secretLinesRemaining = 0;
        this.reset();
        continue;
      }
      if (ch === "\t") {
        // Tab 补全会改写行内容，标记为不可信
        this.dirty = true;
        continue;
      }
      if (code < 0x20) {
        // 其它控制字符（Ctrl+A/E/K 等）会移动光标，同样不可信
        this.dirty = true;
        continue;
      }

      this.buffer += ch;
    }

    return committed;
  }
}
