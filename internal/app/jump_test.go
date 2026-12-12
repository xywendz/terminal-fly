package app

import (
	"strings"
	"testing"

	"github.com/xywendz/terminal-fly/internal/domain"
)

func hostWithJump(id, name, jump string) domain.Host {
	return domain.Host{
		ID: id, Name: name, Address: "10.0.0." + id, Port: 22,
		Username: "root", AuthMethod: domain.AuthPassword, JumpHostID: jump,
	}
}

func chainIDs(chain []domain.Host) string {
	ids := make([]string, 0, len(chain))
	for _, h := range chain {
		ids = append(ids, h.ID)
	}
	return strings.Join(ids, ",")
}

func TestChainOfDirect(t *testing.T) {
	hosts := []domain.Host{hostWithJump("t", "target", "")}
	chain, err := chainOf(hosts, hosts[0])
	if err != nil {
		t.Fatalf("直连不应报错: %v", err)
	}
	if got := chainIDs(chain); got != "t" {
		t.Fatalf("直连链路应为 [t]，得到 %s", got)
	}
	if jumpChainOf(chain) != nil {
		t.Fatal("直连不应有跳板")
	}
}

func TestChainOfSingleHop(t *testing.T) {
	hosts := []domain.Host{
		hostWithJump("a", "bastion", ""),
		hostWithJump("t", "target", "a"),
	}
	chain, err := chainOf(hosts, hosts[1])
	if err != nil {
		t.Fatalf("单跳不应报错: %v", err)
	}
	if got := chainIDs(chain); got != "a,t" {
		t.Fatalf("链路应为 [a,t]（跳板在前），得到 %s", got)
	}
	if label := chainLabel(chain); label != "本机 → bastion → target" {
		t.Fatalf("链路文本不符: %s", label)
	}
	if names := jumpNames(jumpChainOf(chain)); len(names) != 1 || names[0] != "bastion" {
		t.Fatalf("跳板名称不符: %v", names)
	}
}

func TestChainOfMultiHop(t *testing.T) {
	// t → a → b（b 直连），拨号顺序应为 b, a, t。
	hosts := []domain.Host{
		hostWithJump("b", "outer", ""),
		hostWithJump("a", "middle", "b"),
		hostWithJump("t", "target", "a"),
	}
	chain, err := chainOf(hosts, hosts[2])
	if err != nil {
		t.Fatalf("多级跳不应报错: %v", err)
	}
	if got := chainIDs(chain); got != "b,a,t" {
		t.Fatalf("链路应为 [b,a,t]，得到 %s", got)
	}
}

func TestChainOfSelfReference(t *testing.T) {
	hosts := []domain.Host{hostWithJump("a", "self", "a")}
	_, err := chainOf(hosts, hosts[0])
	if err == nil {
		t.Fatal("自引用应报错")
	}
	if domain.CodeOf(err) != domain.CodeInvalid {
		t.Fatalf("错误码应为 invalid_argument，得到 %s", domain.CodeOf(err))
	}
	if !strings.Contains(err.Error(), "自身") {
		t.Fatalf("文案应说明不能指向自身: %s", err.Error())
	}
}

func TestChainOfCycle(t *testing.T) {
	// a → b → a
	hosts := []domain.Host{
		hostWithJump("a", "alpha", "b"),
		hostWithJump("b", "beta", "a"),
		hostWithJump("t", "target", "a"),
	}
	_, err := chainOf(hosts, hosts[2])
	if err == nil {
		t.Fatal("环应报错")
	}
	if domain.CodeOf(err) != domain.CodeInvalid {
		t.Fatalf("错误码应为 invalid_argument，得到 %s", domain.CodeOf(err))
	}
	if !strings.Contains(err.Error(), "环") || !strings.Contains(err.Error(), "alpha") {
		t.Fatalf("文案应包含环与节点名: %s", err.Error())
	}
}

func TestChainOfMissingHop(t *testing.T) {
	hosts := []domain.Host{hostWithJump("t", "target", "ghost")}
	_, err := chainOf(hosts, hosts[0])
	if err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("缺失跳板应报「不存在」: %v", err)
	}
}

func TestChainOfTooDeep(t *testing.T) {
	// 5 级跳板超过 MaxJumpDepth=4。
	hosts := []domain.Host{hostWithJump("h5", "h5", "")}
	for i := 4; i >= 1; i-- {
		hosts = append(hosts, hostWithJump(
			"h"+string(rune('0'+i)), "h"+string(rune('0'+i)), "h"+string(rune('0'+i+1))))
	}
	target := hostWithJump("t", "target", "h1")
	hosts = append(hosts, target)

	_, err := chainOf(hosts, target)
	if err == nil {
		t.Fatal("超过最大级数应报错")
	}
	if !strings.Contains(err.Error(), "最多") {
		t.Fatalf("文案应说明级数上限: %s", err.Error())
	}
}

func TestChainOfProxyCommandConflict(t *testing.T) {
	target := hostWithJump("t", "target", "a")
	target.ProxyCommand = "nc %h %p"
	hosts := []domain.Host{hostWithJump("a", "bastion", ""), target}
	if _, err := chainOf(hosts, target); err == nil ||
		!strings.Contains(err.Error(), "ProxyCommand") {
		t.Fatalf("跳板与 ProxyCommand 并存应报错: %v", err)
	}
}

func TestSaveHostValidatesJumpChain(t *testing.T) {
	a := newTestApp(t)
	bastion := saveTestHost(t, a, "bastion", "")
	target := saveTestHost(t, a, "target", "")

	// 正常保存：目标指向 bastion。
	draft := HostDraft{
		ID: target.ID, Name: target.Name, Address: target.Address, Port: 22,
		Username: "root", AuthMethod: domain.AuthPassword, JumpHostID: bastion.ID,
	}
	if _, err := a.SaveHost(HostInput{Host: draft}); err != nil {
		t.Fatalf("合法链路应保存成功: %v", err)
	}

	// 自引用应被拒。
	draft.JumpHostID = target.ID
	if _, err := a.SaveHost(HostInput{Host: draft}); err == nil {
		t.Fatal("指向自身应保存失败")
	}

	// 跳板机不存在应被拒。
	draft.JumpHostID = "host_missing"
	if _, err := a.SaveHost(HostInput{Host: draft}); err == nil {
		t.Fatal("引用不存在的主机应保存失败")
	}
}

func TestDeleteHostClearsJumpReferences(t *testing.T) {
	a := newTestApp(t)
	bastion := saveTestHost(t, a, "bastion", "")
	target := saveTestHost(t, a, "target", "")
	if _, err := a.SaveHost(HostInput{Host: HostDraft{
		ID: target.ID, Name: target.Name, Address: target.Address, Port: 22,
		Username: "root", AuthMethod: domain.AuthPassword, JumpHostID: bastion.ID,
	}}); err != nil {
		t.Fatalf("保存链路失败: %v", err)
	}

	if err := a.DeleteHost(bastion.ID); err != nil {
		t.Fatalf("删除跳板机失败: %v", err)
	}

	got, err := a.GetHost(target.ID)
	if err != nil {
		t.Fatalf("读取目标主机失败: %v", err)
	}
	if got.JumpHostID != "" {
		t.Fatalf("删除跳板机后引用应被清空，仍为 %s", got.JumpHostID)
	}
}
