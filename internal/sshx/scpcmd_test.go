package sshx

import "testing"

func TestParseScpCommandUpload(t *testing.T) {
	spec, err := ParseScpCommand("scp ./dist.tar.gz deploy@10.0.0.5:/tmp/")
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if !spec.Upload {
		t.Fatal("应识别为上传")
	}
	if spec.Remote.User != "deploy" || spec.Remote.Host != "10.0.0.5" {
		t.Fatalf("远端解析错误: %+v", spec.Remote)
	}
	if spec.RemotePath != "/tmp/" {
		t.Fatalf("远端路径错误: %q", spec.RemotePath)
	}
	if len(spec.Sources) != 1 || spec.Sources[0] != "./dist.tar.gz" {
		t.Fatalf("源列表错误: %v", spec.Sources)
	}
}

func TestParseScpCommandRecursiveAndPort(t *testing.T) {
	spec, err := ParseScpCommand("scp -r -P 2222 ./html root@example.com:/var/www")
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if !spec.Recursive {
		t.Fatal("应识别 -r")
	}
	if spec.Remote.Port != 2222 {
		t.Fatalf("端口解析错误: %d", spec.Remote.Port)
	}
	if spec.RemotePath != "/var/www" {
		t.Fatalf("远端路径错误: %q", spec.RemotePath)
	}
}

func TestParseScpCommandDownload(t *testing.T) {
	spec, err := ParseScpCommand("scp root@example.com:/var/log/app.log ./logs/")
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if spec.Upload {
		t.Fatal("应识别为下载")
	}
	if spec.RemotePath != "/var/log/app.log" {
		t.Fatalf("远端源路径错误: %q", spec.RemotePath)
	}
	if spec.LocalPath != "./logs/" {
		t.Fatalf("本地目标路径错误: %q", spec.LocalPath)
	}
}

func TestParseScpCommandWindowsDriveIsLocal(t *testing.T) {
	spec, err := ParseScpCommand(`scp "C:\Users\me\a b.txt" root@example.com:/tmp`)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if !spec.Upload {
		t.Fatal("带盘符的路径不应被识别为远端")
	}
	if len(spec.Sources) != 1 || spec.Sources[0] != `C:\Users\me\a b.txt` {
		t.Fatalf("带空格路径解析错误: %v", spec.Sources)
	}
}

func TestParseScpCommandMultiSource(t *testing.T) {
	spec, err := ParseScpCommand("scp a.txt b.txt root@host:/tmp")
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if len(spec.Sources) != 2 {
		t.Fatalf("多源解析错误: %v", spec.Sources)
	}
}

func TestParseScpCommandErrors(t *testing.T) {
	cases := []string{
		"",
		"ls -l",
		"scp onlyone",
		"scp host1:/a host2:/b",
		"scp a.txt b.txt",
		"scp -Z a.txt host:/tmp",
		`scp "unclosed a.txt host:/tmp`,
	}
	for _, input := range cases {
		if _, err := ParseScpCommand(input); err == nil {
			t.Fatalf("期望报错但解析成功: %q", input)
		}
	}
}

func TestSplitRemoteSpec(t *testing.T) {
	cases := []struct {
		in     string
		ok     bool
		user   string
		host   string
		remote string
	}{
		{"/local/path", false, "", "", ""},
		{"./rel", false, "", "", ""},
		{"user@host:/tmp", true, "user", "host", "/tmp"},
		{"host:~/file", true, "", "host", "~/file"},
		{`C:\temp`, false, "", "", ""},
	}
	for _, c := range cases {
		spec, path, ok := SplitRemoteSpec(c.in)
		if ok != c.ok {
			t.Fatalf("%q 识别结果应为 %v", c.in, c.ok)
		}
		if !ok {
			continue
		}
		if spec.User != c.user || spec.Host != c.host || path != c.remote {
			t.Fatalf("%q 拆分错误: %+v %q", c.in, spec, path)
		}
	}
}
