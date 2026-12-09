/**
 * 标签分组的类型与配色。
 *
 * 分组只存内存：它描述的是"这次运行里把哪几个标签归在一起看"，
 * 进程退出即消失——SSH 会话本身也不跨进程存活，持久化一份指向已死会话的
 * 分组只会变成脏数据。想长期保留的组织关系请用主机分组（groups.json）。
 */

export interface TabGroup {
  id: string;
  name: string;
  color: string;
}

export const TAB_GROUP_COLORS = [
  "#2dd4bf",
  "#60a5fa",
  "#f59e0b",
  "#a78bfa",
  "#f472b6",
  "#4ade80",
  "#fb7185",
  "#38bdf8",
] as const;

/** 拖动标签到另一个标签上时，自动建组的默认名字。 */
export function nextGroupName(taken: string[]): string {
  const used = new Set(taken.map((name) => name.trim()));
  for (let i = 1; i < 100; i += 1) {
    const name = `分组 ${i}`;
    if (!used.has(name)) return name;
  }
  return `分组 ${Date.now().toString(36)}`;
}
