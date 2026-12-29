package wslx

import (
	"strings"
	"testing"
	"time"
)

func TestParseFindOutput(t *testing.T) {
	raw := strings.Join([]string{
		"d", "755", "4096", "1735450000.1234567890", "docs",
		"f", "644", "123", "1735450001.0000000000", "read me.txt",
		"l", "777", "10", "1735450002.5000000000", "link",
		"", // 结尾 NUL
	}, "\x00")
	entries, ok := parseFindOutput([]byte(raw), "/home/dev")
	if !ok {
		t.Fatal("解析失败")
	}
	if len(entries) != 3 {
		t.Fatalf("条目数 = %d", len(entries))
	}
	dir := entries[0]
	if !dir.IsDir || dir.Name != "docs" || dir.Path != "/home/dev/docs" || dir.Size != 4096 {
		t.Fatalf("目录条目错误: %+v", dir)
	}
	if !strings.HasPrefix(dir.Mode, "d") || dir.Mode != "drwxr-xr-x" {
		t.Fatalf("目录权限格式错误: %q", dir.Mode)
	}
	if !dir.ModTime.Equal(time.Unix(1735450000, 123456789)) {
		t.Fatalf("mtime 错误: %v", dir.ModTime)
	}
	file := entries[1]
	if file.IsDir || file.Name != "read me.txt" || file.Size != 123 {
		t.Fatalf("文件条目错误: %+v", file)
	}
	if file.Mode != "-rw-r--r--" {
		t.Fatalf("文件权限格式错误: %q", file.Mode)
	}
	link := entries[2]
	if link.IsDir || !strings.HasPrefix(link.Mode, "L") {
		t.Fatalf("符号链接条目错误: %+v", link)
	}
}

func TestParseFindOutputMalformed(t *testing.T) {
	if _, ok := parseFindOutput([]byte("d\x00755\x004096"), "/x"); ok {
		t.Fatal("字段不足应判定为不合法")
	}
	if _, ok := parseFindOutput([]byte("d\x00zz\x004096\x001.0\x00name\x00"), "/x"); ok {
		t.Fatal("非法权限应判定为不合法")
	}
	if entries, ok := parseFindOutput(nil, "/x"); !ok || len(entries) != 0 {
		t.Fatal("空输出应是合法的空列表")
	}
}

func TestParseLsOutput(t *testing.T) {
	entries := parseLsOutput([]byte("dir1/\nfile.txt\nlink/\n\n"), "/root")
	if len(entries) != 3 {
		t.Fatalf("条目数 = %d: %+v", len(entries), entries)
	}
	if !entries[0].IsDir || entries[0].Name != "dir1" || entries[0].Path != "/root/dir1" {
		t.Fatalf("目录条目错误: %+v", entries[0])
	}
	if entries[1].IsDir || entries[1].Name != "file.txt" {
		t.Fatalf("文件条目错误: %+v", entries[1])
	}
}

func TestSortEntries(t *testing.T) {
	entries := parseLsOutput([]byte("b.txt\nA.txt\ndir/\n"), "/")
	sortEntries(entries)
	if entries[0].Name != "dir" || entries[1].Name != "A.txt" || entries[2].Name != "b.txt" {
		t.Fatalf("排序结果错误: %+v", entries)
	}
}
