package wslx

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestWriteTarAndUnpackRoundTrip(t *testing.T) {
	src := t.TempDir()
	if err := os.MkdirAll(filepath.Join(src, "dir", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "dir", "sub", "b.txt"), []byte("world!"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(src, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := WriteTar(&buf, filepath.Join(src, "dir"), "dir", true); err != nil {
		t.Fatalf("WriteTar: %v", err)
	}

	dst := t.TempDir()
	if err := UnpackTar(&buf, dst); err != nil {
		t.Fatalf("UnpackTar: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dst, "dir", "sub", "b.txt"))
	if err != nil || string(got) != "world!" {
		t.Fatalf("嵌套文件内容错误: %q, %v", got, err)
	}
	if st, err := os.Stat(filepath.Join(dst, "dir")); err != nil || !st.IsDir() {
		t.Fatalf("目录条目缺失: %v", err)
	}
}

func TestWriteTarSingleFile(t *testing.T) {
	src := t.TempDir()
	file := filepath.Join(src, "a.txt")
	if err := os.WriteFile(file, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := WriteTar(&buf, file, "a.txt", true); err != nil {
		t.Fatalf("WriteTar: %v", err)
	}
	tr := tar.NewReader(&buf)
	hdr, err := tr.Next()
	if err != nil {
		t.Fatalf("读取归档失败: %v", err)
	}
	if hdr.Name != "a.txt" || hdr.Size != 5 || hdr.Mode != tarFileMode {
		t.Fatalf("文件头错误: %+v", hdr)
	}
	if _, err := tr.Next(); err != io.EOF {
		t.Fatalf("应只有一个条目: %v", err)
	}
}

func TestWriteTarDirWithoutRecursive(t *testing.T) {
	src := t.TempDir()
	var buf bytes.Buffer
	err := WriteTar(&buf, src, "x", false)
	if err == nil || !strings.Contains(err.Error(), "包含子目录") {
		t.Fatalf("非递归打包目录应报错: %v", err)
	}
}

func TestUnpackTarSkipsTraversal(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	entries := []struct {
		name string
		body string
	}{
		{"../evil.txt", "x"},
		{"..\\evil.txt", "x"},
		{"/abs.txt", "x"},
		{"ok/../../evil2.txt", "x"},
		{"C:evil.txt", "x"},
		{"good.txt", "fine"},
	}
	for _, e := range entries {
		if err := tw.WriteHeader(&tar.Header{Name: e.name, Mode: 0o644, Size: int64(len(e.body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatalf("WriteHeader(%q): %v", e.name, err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}

	parent := t.TempDir()
	dst := filepath.Join(parent, "dest")
	if err := UnpackTar(&buf, dst); err != nil {
		t.Fatalf("UnpackTar: %v", err)
	}
	if _, err := os.Stat(filepath.Join(parent, "evil.txt")); err == nil {
		t.Fatal("越界条目不应被写出")
	}
	if _, err := os.Stat(filepath.Join(dst, "..", "evil.txt")); err == nil {
		t.Fatal("越界条目不应被写出")
	}
	if _, err := os.Stat(filepath.Join(dst, "good.txt")); err != nil {
		t.Fatalf("正常条目应被写出: %v", err)
	}
}

func TestSafeJoin(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "d")
	if _, ok := safeJoin(dest, "a/b.txt"); !ok {
		t.Fatal("正常相对路径应通过")
	}
	for _, bad := range []string{"", ".", "..", "../a", "/a", "a/../../b", "a\\b", "C:evil"} {
		if _, ok := safeJoin(dest, bad); ok {
			t.Errorf("safeJoin(%q) 应被拒绝", bad)
		}
	}
}

func TestUnpackTarSymlinkBestEffort(t *testing.T) {
	if runtime.GOOS == "windows" {
		// Windows 默认未开开发者模式时创建符号链接会失败，解包应跳过而不是中断。
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{Name: "target.txt", Mode: 0o644, Size: 2, Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	_, _ = tw.Write([]byte("ok"))
	if err := tw.WriteHeader(&tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "target.txt", Mode: 0o777}); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	dst := t.TempDir()
	if err := UnpackTar(&buf, dst); err != nil {
		t.Fatalf("符号链接失败不应中断解包: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dst, "target.txt")); err != nil {
		t.Fatalf("常规文件应已解出: %v", err)
	}
}
