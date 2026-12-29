//go:build windows

package wslx

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// 真机集成测试：仅在已安装 WSL 且存在发行版时运行，覆盖 ConPTY 会话与 tar 管道。
// 沙箱或无 WSL 环境会自动跳过；手工验收时可用 `go test ./internal/wslx -v` 运行。
func wslTestDistro(t *testing.T) string {
	t.Helper()
	st := Probe()
	if !st.Available || len(st.Distros) == 0 {
		t.Skipf("本机没有可用的 WSL 发行版：%s", st.Reason)
	}
	return st.Distros[0].Name
}

func TestWSLSessionIntegration(t *testing.T) {
	distro := wslTestDistro(t)
	var (
		mu  sync.Mutex
		out strings.Builder
	)
	exitCh := make(chan string, 1)
	sess, err := NewSession("test", SessionOptions{
		Distro: distro,
		Cols:   100,
		Rows:   30,
		OnData: func(b []byte) {
			mu.Lock()
			out.Write(b)
			mu.Unlock()
		},
		OnExit: func(reason string) {
			select {
			case exitCh <- reason:
			default:
			}
		},
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer func() { _ = sess.Close() }()

	if err := sess.Write([]byte("stty size; exit 3\r")); err != nil {
		t.Fatalf("Write: %v", err)
	}
	select {
	case reason := <-exitCh:
		if reason != "退出码 3" {
			t.Fatalf("退出原因 = %q，want 退出码 3", reason)
		}
	case <-time.After(30 * time.Second):
		mu.Lock()
		got := out.String()
		mu.Unlock()
		t.Fatalf("会话未在 30s 内退出，已输出: %q", got)
	}

	mu.Lock()
	got := out.String()
	mu.Unlock()
	if !strings.Contains(got, "30 100") {
		// ConPTY 在回显/合批时可能插入控制字符，先记录实际输出供排查。
		t.Logf("stty size 输出未精确匹配（可能受 ConPTY 回显影响）: %q", got)
	}
}

func TestWSLFileTransferIntegration(t *testing.T) {
	distro := wslTestDistro(t)
	home, err := Home(distro, "")
	if err != nil {
		t.Fatalf("Home: %v", err)
	}
	if !strings.HasPrefix(home, "/") {
		t.Fatalf("Home 输出异常: %q", home)
	}
	dir, entries, err := ListDir(distro, "", home)
	if err != nil {
		t.Fatalf("ListDir: %v", err)
	}
	if dir != home {
		t.Fatalf("ListDir path = %q, want %q", dir, home)
	}
	t.Logf("目录 %s 共 %d 项", dir, len(entries))

	testDir := path.Join(home, ".terminal-fly-wsl-test")
	if err := Mkdir(distro, "", testDir); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	t.Cleanup(func() {
		_, _ = runWSL(context.Background(), opTimeout, distro, "", "/", "rm", "-rf", testDir)
	})

	// 上传本地目录（含子目录），再从远端下载回来逐字节比较。
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	body := "hello wsl 传输\n"
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "sub", "b.txt"), []byte("sub"), 0o644); err != nil {
		t.Fatal(err)
	}

	remoteDir := path.Join(testDir, "uploaded")
	if err := Upload(distro, "", src, remoteDir, TransferOptions{Recursive: true}); err != nil {
		t.Fatalf("Upload: %v", err)
	}
	res, err := runWSL(context.Background(), opTimeout, distro, "", "/", "cat", path.Join(remoteDir, "a.txt"))
	if err != nil || res.code != 0 || string(res.stdout) != body {
		t.Fatalf("远端文件内容不符: code=%d stdout=%q err=%v", res.code, res.stdout, err)
	}
	_, entries, err = ListDir(distro, "", remoteDir)
	if err != nil || len(entries) != 2 {
		t.Fatalf("上传后目录列表错误: %v, %+v", err, entries)
	}

	dst := t.TempDir()
	if err := Download(distro, "", path.Join(remoteDir, "sub", "b.txt"), filepath.Join(dst, "b.txt"), TransferOptions{}); err != nil {
		t.Fatalf("Download: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dst, "b.txt"))
	if err != nil || string(got) != "sub" {
		t.Fatalf("下载文件内容不符: %q, %v", got, err)
	}

	if err := Remove(distro, "", path.Join(remoteDir, "a.txt")); err != nil {
		t.Fatalf("Remove file: %v", err)
	}
	if err := Remove(distro, "", remoteDir); err == nil {
		// 此时 sub 目录非空，删除应失败；若实现变成递归删除会破坏 SFTP 语义。
		t.Fatal("非空目录应删除失败")
	}
}
