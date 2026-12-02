package app

import (
	"fmt"
	"testing"
)

// seedHistory 写入 n 条命令，命令名形如 "cmd-00"、"cmd-01"，方便断言顺序。
// ListHistory 按"最新在前"返回，所以索引 0 对应最后写入的一条。
func seedHistory(t *testing.T, a *App, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		if _, err := a.RecordCommand(RecordInput{
			SessionID: "",
			Command:   fmt.Sprintf("cmd-%02d", i),
			Source:    "test",
		}); err != nil {
			t.Fatalf("写入第 %d 条历史失败: %v", i, err)
		}
	}
}

func TestListHistoryPageWalksAllItems(t *testing.T) {
	a := newTestApp(t)
	seedHistory(t, a, 7)

	// 用 3 条一页依次翻到底，应恰好拿到 7 条且顺序与全量一致，无重复无遗漏。
	var got []string
	offset := 0
	for {
		page, err := a.ListHistoryPage("", offset, 3)
		if err != nil {
			t.Fatalf("分页读取失败: %v", err)
		}
		if page.Total != 7 {
			t.Fatalf("Total = %d, 期望 7", page.Total)
		}
		for _, e := range page.Items {
			got = append(got, e.Command)
		}
		offset += len(page.Items)
		if !page.HasMore {
			break
		}
		if offset > 100 {
			t.Fatal("HasMore 一直为真，疑似死循环")
		}
	}

	all, err := a.ListHistory("", 0)
	if err != nil {
		t.Fatalf("全量读取失败: %v", err)
	}
	if len(got) != len(all) {
		t.Fatalf("分页拿到 %d 条，全量 %d 条", len(got), len(all))
	}
	for i := range all {
		if got[i] != all[i].Command {
			t.Fatalf("第 %d 条不一致：分页 %q，全量 %q", i, got[i], all[i].Command)
		}
	}
}

func TestListHistoryPageBounds(t *testing.T) {
	a := newTestApp(t)
	seedHistory(t, a, 5)

	// 正好整除时最后一页不能报 HasMore，否则前端会白转一圈。
	last, err := a.ListHistoryPage("", 4, 1)
	if err != nil {
		t.Fatalf("读取最后一页失败: %v", err)
	}
	if len(last.Items) != 1 || last.HasMore {
		t.Fatalf("最后一页 len=%d hasMore=%v，期望 1 / false", len(last.Items), last.HasMore)
	}

	// offset 超出范围应返回空页而不是报错，便于前端停止加载。
	beyond, err := a.ListHistoryPage("", 99, 10)
	if err != nil {
		t.Fatalf("越界 offset 不应报错: %v", err)
	}
	if len(beyond.Items) != 0 || beyond.HasMore {
		t.Fatalf("越界应返回空页，实际 len=%d hasMore=%v", len(beyond.Items), beyond.HasMore)
	}
	if beyond.Total != 5 {
		t.Fatalf("越界时 Total 仍应为 5，实际 %d", beyond.Total)
	}

	// 负 offset / 非正 limit 应被纠正而不是 panic。
	fixed, err := a.ListHistoryPage("", -3, 0)
	if err != nil {
		t.Fatalf("负数参数不应报错: %v", err)
	}
	if len(fixed.Items) != 5 {
		t.Fatalf("默认页大小应能容下全部 5 条，实际 %d", len(fixed.Items))
	}
}

func TestListHistoryPageFilterIsPagedAfterMatching(t *testing.T) {
	a := newTestApp(t)
	// 10 条里只有 3 条含 "docker"，分页偏移必须以匹配数为准。
	for i := 0; i < 10; i++ {
		cmd := fmt.Sprintf("ls-%02d", i)
		if i == 2 || i == 5 || i == 8 {
			cmd = fmt.Sprintf("docker ps-%02d", i)
		}
		if _, err := a.RecordCommand(RecordInput{Command: cmd, Source: "test"}); err != nil {
			t.Fatalf("写入失败: %v", err)
		}
	}

	first, err := a.ListHistoryPage("docker", 0, 2)
	if err != nil {
		t.Fatalf("首页失败: %v", err)
	}
	if first.Total != 3 {
		t.Fatalf("Total = %d, 期望 3", first.Total)
	}
	if len(first.Items) != 2 || !first.HasMore {
		t.Fatalf("首页 len=%d hasMore=%v，期望 2 / true", len(first.Items), first.HasMore)
	}

	second, err := a.ListHistoryPage("docker", 2, 2)
	if err != nil {
		t.Fatalf("第二页失败: %v", err)
	}
	if len(second.Items) != 1 || second.HasMore {
		t.Fatalf("第二页 len=%d hasMore=%v，期望 1 / false", len(second.Items), second.HasMore)
	}
	// 两页拼起来不能有重复条目。
	if first.Items[0].ID == second.Items[0].ID || first.Items[1].ID == second.Items[0].ID {
		t.Fatal("分页结果出现重复条目")
	}
}

func TestRecordCommandSkipsSensitiveCommands(t *testing.T) {
	a := newTestApp(t)
	sensitive := []string{
		"PASSWORD=hunter2",
		"export AWS_SECRET_ACCESS_KEY=abc123",
		"curl -u alice:s3cr3t https://example.com",
		"git clone https://alice:s3cr3t@example.com/repo.git",
		"mysql -uroot -p123456",
		"sshpass -p hunter2 ssh user@host",
		"docker login -u alice -p s3cr3t",
		"htpasswd -bn user secret",
		"echo hunter2 | sudo -S apt update",
	}
	for _, cmd := range sensitive {
		if _, err := a.RecordCommand(RecordInput{Command: cmd, Source: "test"}); err != nil {
			t.Fatalf("写入 %q 失败: %v", cmd, err)
		}
	}
	items, err := a.ListHistory("", 0)
	if err != nil {
		t.Fatalf("读取历史失败: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("敏感命令不应写入历史，实际 %d 条: %+v", len(items), items)
	}

	// 对照：只是提到 password 的普通命令仍要记录，避免过滤过度。
	for _, cmd := range []string{"grep -i password /etc/passwd", "echo hello"} {
		if _, err := a.RecordCommand(RecordInput{Command: cmd, Source: "test"}); err != nil {
			t.Fatalf("写入普通命令 %q 失败: %v", cmd, err)
		}
	}
	items, err = a.ListHistory("", 0)
	if err != nil {
		t.Fatalf("读取历史失败: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("普通命令应被记录，实际 %d 条", len(items))
	}
}
