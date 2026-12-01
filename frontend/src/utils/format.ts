/** 展示层的格式化工具，统一单位与相对时间的口径。 */

export function formatBytes(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let value = n;
  let idx = 0;
  while (value >= 1024 && idx < units.length - 1) {
    value /= 1024;
    idx += 1;
  }
  const digits = value >= 100 || idx === 0 ? 0 : 1;
  return `${value.toFixed(digits)} ${units[idx]}`;
}

export function formatSpeed(bytesPerSec: number): string {
  if (!bytesPerSec || bytesPerSec <= 0) return "—";
  return `${formatBytes(bytesPerSec)}/s`;
}

export function formatDuration(ms: number): string {
  if (!Number.isFinite(ms) || ms <= 0) return "—";
  if (ms < 1000) return `${Math.round(ms)} ms`;
  const sec = ms / 1000;
  if (sec < 60) return `${sec.toFixed(1)} s`;
  const min = Math.floor(sec / 60);
  const rest = Math.round(sec % 60);
  return `${min}m ${rest}s`;
}

/** 把字符串解析成有效时间；Go 的 time.Time 零值是 "0001-01-01T00:00:00Z"。 */
export function parseTime(input: string | Date | undefined | null): Date | null {
  if (!input) return null;
  const date = typeof input === "string" ? new Date(input) : input;
  if (Number.isNaN(date.getTime())) return null;
  // 年 1 是 Go 零值，不是用户真实数据；JS 解析出的本地年份可能是 1 或 2。
  if (date.getUTCFullYear() <= 1) return null;
  return date;
}

/** 模板里的 v-if 用它判断，避免把 Go 零值当成"有时间"。 */
export function hasRealTime(input: string | Date | undefined | null): boolean {
  return parseTime(input) !== null;
}

/** 精确到秒的时钟：20:05:57 */
export function formatClock(input: string | Date | undefined | null): string {
  const date = parseTime(input);
  return date ? `${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}` : "—";
}

/** 完整时间：2026-12-01 20:05:57 */
export function formatDateTime(input: string | Date | undefined | null): string {
  const date = parseTime(input);
  return date
    ? `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${formatClock(date)}`
    : "—";
}

/** 相对时间：刚刚 / 5 分钟前 / 昨天 14:20 / 2026-01-02 14:20 */
export function formatRelative(input: string | Date | undefined | null): string {
  const date = parseTime(input);
  if (!date) return "—";
  const now = Date.now();
  const diff = now - date.getTime();
  if (diff < 45_000) return "刚刚";
  if (diff < 3_600_000) return `${Math.floor(diff / 60_000)} 分钟前`;
  if (diff < 86_400_000) return `${Math.floor(diff / 3_600_000)} 小时前`;

  const sameDay = new Date(now).toDateString() === date.toDateString();
  const time = `${pad(date.getHours())}:${pad(date.getMinutes())}`;
  if (sameDay) return time;
  if (diff < 172_800_000) return `昨天 ${time}`;
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${time}`;
}

function pad(n: number): string {
  return n < 10 ? `0${n}` : String(n);
}

/** 把命令按首词分组，用于历史面板的高亮。 */
export function commandHead(command: string): string {
  const head = command.trim().split(/\s+/)[0] ?? "";
  return head;
}
