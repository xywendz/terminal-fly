package app

import (
	"strings"
	"testing"

	"github.com/xywendz/terminal-fly/internal/domain"
)

func newTestApp(t *testing.T) *App {
	t.Helper()
	a, err := New(Options{DataDir: t.TempDir(), Version: "test"})
	if err != nil {
		t.Fatalf("创建 App 失败: %v", err)
	}
	return a
}

func hasGroup(groups []string, name string) bool {
	for _, g := range groups {
		if strings.EqualFold(g, name) {
			return true
		}
	}
	return false
}

func saveTestHost(t *testing.T, a *App, name, group string) domain.Host {
	t.Helper()
	h, err := a.SaveHost(HostInput{Host: HostDraft{
		Name: name, Group: group, Address: "127.0.0.1", Port: 22,
		Username: "root", AuthMethod: domain.AuthPassword,
	}})
	if err != nil {
		t.Fatalf("保存主机失败: %v", err)
	}
	return h
}

func TestGroupCreateAndConflicts(t *testing.T) {
	a := newTestApp(t)

	groups, err := a.CreateGroup("dev")
	if err != nil {
		t.Fatalf("新建分组失败: %v", err)
	}
	if !hasGroup(groups, "dev") {
		t.Fatalf("新建后分组列表缺少 dev: %v", groups)
	}

	if _, err := a.CreateGroup(" DEV "); err == nil {
		t.Fatal("同名（忽略大小写与空白）分组应当冲突")
	}
	if _, err := a.CreateGroup("未分组"); err == nil {
		t.Fatal("保留名「未分组」不应允许创建")
	}
}

func TestGroupRenameMigratesHosts(t *testing.T) {
	a := newTestApp(t)
	_, err := a.CreateGroup("dev")
	if err != nil {
		t.Fatal(err)
	}
	saveTestHost(t, a, "web", "dev")

	groups, err := a.RenameGroup("dev", "开发")
	if err != nil {
		t.Fatalf("重命名分组失败: %v", err)
	}
	if hasGroup(groups, "dev") || !hasGroup(groups, "开发") {
		t.Fatalf("重命名后分组列表不正确: %v", groups)
	}

	hosts, err := a.ListHosts()
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 1 || hosts[0].Group != "开发" {
		t.Fatalf("主机未迁入新分组: %+v", hosts)
	}
}

func TestGroupDeleteMovesHosts(t *testing.T) {
	a := newTestApp(t)
	_, err := a.CreateGroup("dev")
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.CreateGroup("ops")
	if err != nil {
		t.Fatal(err)
	}
	saveTestHost(t, a, "web", "dev")

	groups, err := a.DeleteGroup("dev", "ops")
	if err != nil {
		t.Fatalf("删除分组失败: %v", err)
	}
	if hasGroup(groups, "dev") {
		t.Fatalf("删除后仍能看到 dev: %v", groups)
	}

	hosts, err := a.ListHosts()
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 1 || hosts[0].Group != "ops" {
		t.Fatalf("主机未迁入目标分组: %+v", hosts)
	}

	// 删除分组但选择"未分组"：主机 group 应清空。
	if _, err := a.DeleteGroup("ops", ""); err != nil {
		t.Fatal(err)
	}
	hosts, _ = a.ListHosts()
	if hosts[0].Group != "" {
		t.Fatalf("取消分组后主机 group 应为空: %+v", hosts[0])
	}
}

func TestEmptyGroupPersistsAcrossReload(t *testing.T) {
	dir := t.TempDir()
	a, err := New(Options{DataDir: dir, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.CreateGroup("空分组"); err != nil {
		t.Fatal(err)
	}

	// 用同一目录重建 App，模拟进程重启。
	b, err := New(Options{DataDir: dir, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	groups, err := b.Groups()
	if err != nil {
		t.Fatal(err)
	}
	if !hasGroup(groups, "空分组") {
		t.Fatalf("空分组未持久化: %v", groups)
	}
}

func TestGroupErrors(t *testing.T) {
	a := newTestApp(t)
	if _, err := a.RenameGroup("不存在", "new"); err == nil {
		t.Fatal("重命名不存在的分组应报错")
	}
	if _, err := a.DeleteGroup("不存在", ""); err == nil {
		t.Fatal("删除不存在的分组应报错")
	}

	_, err := a.CreateGroup("a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.DeleteGroup("a", "a"); err == nil {
		t.Fatal("目标分组不能与被删除分组相同")
	}
	if _, err := a.DeleteGroup("a", "不存在的目标"); err == nil {
		t.Fatal("目标分组不存在应报错")
	}
}
