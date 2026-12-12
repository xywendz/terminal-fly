// 跳板机链路的前端解析。
//
// 后端是唯一权威（保存与连接都会校验），这里只负责"输入时就能看到链路长什么样"，
// 让用户在保存前发现环、缺失或超过层级上限，而不是等到连接失败。
import type { Host } from "../api/types";

/** 链路解析只需要这几个字段，Host 与表单草稿都能直接传。 */
export interface JumpNode {
  id: string;
  name: string;
  jump_host_id?: string;
}

/** 与后端 domain.MaxJumpDepth 保持一致。 */
export const MAX_JUMP_DEPTH = 4;

export interface JumpChain {
  /** 按拨号顺序排列的跳板机（不含目标主机）。 */
  hops: JumpNode[];
  /** 非空表示链路非法，内容可直接展示给用户。 */
  error: string;
}

export function resolveJumpChain(nodes: JumpNode[], target: JumpNode): JumpChain {
  const byId = new Map<string, JumpNode>();
  for (const n of nodes) byId.set(n.id, n);

  const visited = new Set<string>();
  if (target.id) visited.add(target.id);

  const reversed: JumpNode[] = [];
  let next = target.jump_host_id ?? "";
  while (next) {
    if (visited.has(next)) {
      return { hops: [], error: "跳板机链路存在环，请检查各主机的跳板设置" };
    }
    const hop = byId.get(next);
    if (!hop) {
      return { hops: [], error: "所选跳板机已不存在，请重新选择" };
    }
    if (reversed.length >= MAX_JUMP_DEPTH) {
      return { hops: [], error: `跳板机最多 ${MAX_JUMP_DEPTH} 级` };
    }
    visited.add(next);
    reversed.push(hop);
    next = hop.jump_host_id ?? "";
  }
  return { hops: reversed.reverse(), error: "" };
}

/** 渲染「本机 → bastion → 目标」形式的一行链路。 */
export function chainText(hops: JumpNode[], targetName: string): string {
  return ["本机", ...hops.map((h) => h.name), targetName].join(" → ");
}
