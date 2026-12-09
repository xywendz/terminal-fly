package app

import (
	"testing"

	"github.com/xywendz/terminal-fly/internal/domain"
)

func TestDeleteKeyForceClearsHostReferences(t *testing.T) {
	a := newTestApp(t)
	key, err := a.GenerateKey(KeyInput{Name: "work", Type: domain.KeyED25519})
	if err != nil {
		t.Fatalf("生成密钥失败: %v", err)
	}
	h, err := a.SaveHost(HostInput{Host: HostDraft{
		Name: "web", Address: "127.0.0.1", Port: 22, Username: "root",
		AuthMethod: domain.AuthKey, KeyID: key.ID,
	}})
	if err != nil {
		t.Fatalf("保存主机失败: %v", err)
	}

	names, err := a.KeyHosts(key.ID)
	if err != nil || len(names) != 1 || names[0] != "web" {
		t.Fatalf("KeyHosts 结果不正确: %v, %v", names, err)
	}

	if err := a.DeleteKey(key.ID, false); err == nil {
		t.Fatal("默认删除应被主机引用拦截")
	}
	if err := a.DeleteKey(key.ID, true); err != nil {
		t.Fatalf("强制删除失败: %v", err)
	}

	keys, err := a.ListKeys()
	if err != nil || len(keys) != 0 {
		t.Fatalf("密钥未被删除: %v, %v", keys, err)
	}
	hosts, err := a.ListHosts()
	if err != nil || len(hosts) != 1 {
		t.Fatalf("主机列表不正确: %v, %v", hosts, err)
	}
	if hosts[0].ID != h.ID || hosts[0].KeyID != "" {
		t.Fatalf("强制删除后主机仍引用旧密钥: %+v", hosts[0])
	}
	if hosts[0].UpdatedAt.IsZero() {
		t.Fatal("清除引用后未更新时间戳，同步无法传播该变更")
	}
}
