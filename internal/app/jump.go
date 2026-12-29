package app

import (
	"strings"

	"github.com/xywendz/terminal-fly/internal/domain"
)

// 跳板机链路解析。
//
// 配置是链式的：每台主机只记录"我的上一跳是谁"（Host.JumpHostID）。
// 多级跳由链式引用自然表达，例如目标 T → A → B 表示本机先连 B，再从 B 打通道到 A，
// 最后从 A 打通道到 T。因此解析需要反向回溯，再把结果反转成拨号顺序。
//
// 本文件只做纯逻辑（不拨号、不碰凭证），便于单元测试覆盖环、超深、缺失等边界。

// resolveChain 返回按拨号顺序排列的链路，最后一个元素是目标主机。
//
// 直连主机返回 [target]；链路非法时返回带可读链路的 invalid_argument 错误。
func (a *App) resolveChain(target domain.Host) ([]domain.Host, error) {
	hosts, err := a.hosts.Load()
	if err != nil {
		return nil, err
	}
	return chainOf(hosts, target)
}

// chainOf 是 resolveChain 的纯函数版本：hosts 是全部主机配置，target 是待连接主机。
func chainOf(hosts []domain.Host, target domain.Host) ([]domain.Host, error) {
	byID := make(map[string]domain.Host, len(hosts))
	for _, h := range hosts {
		byID[h.ID] = h
	}

	if target.IsWSL() && target.JumpHostID != "" {
		return nil, domain.NewError(domain.CodeInvalid, "WSL 主机不支持跳板机", nil)
	}
	// 目标主机自身同时配跳板链和 ProxyCommand 会语义冲突：ProxyCommand 描述的是
	// "如何直连本机"，而跳板链已经接管了传输层。
	if target.JumpHostID != "" && strings.TrimSpace(target.ProxyCommand) != "" {
		return nil, errJumpProxyConflict(target.Name)
	}
	if target.ID != "" && target.JumpHostID == target.ID {
		return nil, domain.NewError(domain.CodeInvalid, "跳板机不能是主机自身", nil)
	}

	// 反向回溯：目标 → 上一跳 → …，reversed 保存"离目标最近"在前的顺序。
	reversed := make([]domain.Host, 0, domain.MaxJumpDepth)
	visited := map[string]bool{}
	if target.ID != "" {
		visited[target.ID] = true
	}

	for next := target.JumpHostID; next != ""; {
		if visited[next] {
			return nil, domain.Errorf(domain.CodeInvalid,
				"跳板机链路存在环：%s", cyclePath(byID, next))
		}
		hop, ok := byID[next]
		if !ok {
			return nil, domain.Errorf(domain.CodeInvalid,
				"跳板机「%s」不存在，可能已被删除", next)
		}
		if hop.IsWSL() {
			return nil, domain.Errorf(domain.CodeInvalid, "WSL 主机「%s」不能作为跳板机", hop.Name)
		}
		if hop.JumpHostID != "" && strings.TrimSpace(hop.ProxyCommand) != "" {
			return nil, errJumpProxyConflict(hop.Name)
		}
		if len(reversed) >= domain.MaxJumpDepth {
			// 把"再走一跳"的完整链路拼出来，让用户看清是哪一段超了。
			full := append([]domain.Host{hop}, reversed...)
			full = append(full, target)
			return nil, domain.Errorf(domain.CodeInvalid,
				"跳板机最多 %d 级，当前链路：%s", domain.MaxJumpDepth, chainLabel(full))
		}
		visited[next] = true
		reversed = append(reversed, hop)
		next = hop.JumpHostID
	}

	out := make([]domain.Host, 0, len(reversed)+1)
	for i := len(reversed) - 1; i >= 0; i-- {
		out = append(out, reversed[i])
	}
	return append(out, target), nil
}

// validateJumpChain 在保存前校验链路合法性：把待保存的主机代入现有列表，
// 再跑一次解析。这样"指向自己/形成环/引用了不存在的主机/超过深度/与
// ProxyCommand 并存"都由同一套逻辑判定，不会出现保存与连接两套规则。
func (a *App) validateJumpChain(hosts []domain.Host, h domain.Host) error {
	probe := make([]domain.Host, 0, len(hosts)+1)
	replaced := false
	for _, other := range hosts {
		if other.ID == h.ID {
			probe = append(probe, h)
			replaced = true
			continue
		}
		probe = append(probe, other)
	}
	if !replaced {
		probe = append(probe, h)
	}
	_, err := chainOf(probe, h)
	return err
}

// jumpChainOf 返回链路中的跳板机（不含目标），供界面展示与日志使用。
func jumpChainOf(chain []domain.Host) []domain.Host {
	if len(chain) <= 1 {
		return nil
	}
	return chain[:len(chain)-1]
}

// jumpNames 把跳板机转成名称列表。
func jumpNames(hops []domain.Host) []string {
	if len(hops) == 0 {
		return nil
	}
	out := make([]string, 0, len(hops))
	for _, h := range hops {
		out = append(out, h.Name)
	}
	return out
}

// chainLabel 把链路渲染成「本机 → B → A → 目标」的可读文本。
func chainLabel(chain []domain.Host) string {
	if len(chain) == 0 {
		return "本机"
	}
	names := make([]string, 0, len(chain)+1)
	names = append(names, "本机")
	for _, h := range chain {
		names = append(names, h.Name)
	}
	return strings.Join(names, " → ")
}

// cyclePath 从重复出现的节点出发，绕一圈回到它自己，输出如「A → B → A」。
func cyclePath(byID map[string]domain.Host, start string) string {
	names := make([]string, 0, 4)
	cur := start
	// 上限兜底：即便数据里存在"指向自己"之类的畸形结构也不会死循环。
	for i := 0; i <= len(byID)+1; i++ {
		names = append(names, hostNameOrID(byID, cur))
		next := byID[cur].JumpHostID
		if next == start || next == "" {
			break
		}
		cur = next
	}
	names = append(names, hostNameOrID(byID, start))
	return strings.Join(names, " → ")
}

func hostNameOrID(byID map[string]domain.Host, id string) string {
	if h, ok := byID[id]; ok && strings.TrimSpace(h.Name) != "" {
		return h.Name
	}
	return id
}

func errJumpProxyConflict(name string) error {
	label := name
	if strings.TrimSpace(label) == "" {
		label = "该主机"
	}
	return domain.Errorf(domain.CodeInvalid,
		"「%s」同时配置了跳板机与 ProxyCommand，两者语义冲突，请清空其一", label)
}
