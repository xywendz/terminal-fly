/**
 * 命令历史捕获器。
 *
 * 客户端无法直接知道远端 shell 执行了什么，因此这里在本地回显的输入流上做
 * 一个"行缓冲"：记录用户敲入的可见字符，回车时提交。
 *
 * 可靠性取舍：一旦出现方向键、Tab 补全等转义序列，本地缓冲就不再等于真实
 * 命令行（可能是从历史里召回的内容），此时把该行标记为不可信并放弃记录，
 * 宁可少记也不写入错误命令。
 */
export class CommandTracker {
  private buffer = "";
  /** 本行是否出现过转义序列（内容不可信）。 */
  private dirty = false;
  /** 转义序列解析状态：0 普通 / 1 ESC / 2 CSI / 3 OSC / 4 OSC-ST */
  private escState = 0;
  /** less / vim / top 等全屏程序占用终端期间暂停采集。 */
  private suspended = false;

  reset(): void {
    this.buffer = "";
    this.dirty = false;
    this.escState = 0;
  }

  /** 进入备用屏幕：清空未提交的行，且期间所有输入都不算命令。 */
  suspend(): void {
    this.suspended = true;
    this.reset();
  }

  /** 退出备用屏幕：丢弃全屏程序里残留的按键，重新从干净状态采集。 */
  resume(): void {
    this.suspended = false;
    this.reset();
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
        const trustworthy = !this.dirty;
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
        // Ctrl+C 中断，丢弃当前行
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
