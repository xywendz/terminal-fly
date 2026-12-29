package wslx

import (
	"strings"
	"testing"
)

func TestQuoteWinArg(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", `""`},
		{"plain", "plain"},
		{"Ubuntu-22.04", "Ubuntu-22.04"},
		{"My Distro", `"My Distro"`},
		{`say "hi"`, `"say \"hi\""`},
		{`C:\path\`, `C:\path\`},
		{`C:\path with space\`, `"C:\path with space\\"`},
		{`a\"b`, `"a\\\"b"`},
	}
	for _, c := range cases {
		if got := quoteWinArg(c.in); got != c.want {
			t.Errorf("quoteWinArg(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestBuildCommandLine(t *testing.T) {
	exe := `C:\Windows\System32\wsl.exe`
	args, err := buildLaunchArgs("Ubuntu 22.04", "", "")
	if err != nil {
		t.Fatalf("buildLaunchArgs: %v", err)
	}
	line := buildCommandLine(exe, args)
	want := `C:\Windows\System32\wsl.exe -d "Ubuntu 22.04" --cd ~`
	if line != want {
		t.Fatalf("command line = %q, want %q", line, want)
	}
}

func TestBuildLaunchArgs(t *testing.T) {
	args, err := buildLaunchArgs("Ubuntu", "dev", "")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	joined := strings.Join(args, " ")
	if joined != "-d Ubuntu -u dev --cd ~" {
		t.Fatalf("args = %q", joined)
	}

	args, err = buildExecArgs("Ubuntu", "", "/home/dev", "tar", "-xf", "-", "-C", "/tmp/a b")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if got := strings.Join(args, "|"); got != "-d|Ubuntu|--cd|/home/dev|--exec|tar|-xf|-|-C|/tmp/a b" {
		t.Fatalf("exec args = %q", got)
	}
}

func TestBuildExecArgsRejectsInjection(t *testing.T) {
	if _, err := buildExecArgs("-d", "", "", "true"); err == nil {
		t.Fatal("发行版名以 - 开头应被拒绝")
	}
	if _, err := buildExecArgs("Ubuntu", "root; rm -rf /", "", "true"); err == nil {
		t.Fatal("非法用户名应被拒绝")
	}
	if _, err := buildExecArgs("Ubuntu", "", "relative/dir", "true"); err == nil {
		t.Fatal("相对起始目录应被拒绝")
	}
	if _, err := buildExecArgs("Ubuntu", "", "", "true", "-d"); err != nil {
		t.Fatalf("命令参数不应被字段校验影响: %v", err)
	}
	if _, err := buildExecArgs("Ubuntu", "", ""); err == nil {
		t.Fatal("缺少命令应报错")
	}
}

func TestValidateDistro(t *testing.T) {
	for _, ok := range []string{"Ubuntu", "Ubuntu-22.04", "openSUSE-Leap-15.5", "My Distro", "docker-desktop"} {
		if err := ValidateDistro(ok); err != nil {
			t.Errorf("ValidateDistro(%q) = %v, want nil", ok, err)
		}
	}
	for _, bad := range []string{"", "   ", "-Ubuntu", "a\nb", `a"b`, strings.Repeat("x", 65)} {
		if err := ValidateDistro(bad); err == nil {
			t.Errorf("ValidateDistro(%q) = nil, want error", bad)
		}
	}
}

func TestValidateUserAndDir(t *testing.T) {
	for _, ok := range []string{"", "dev", "root", "_svc", "a.b-c_d"} {
		if err := ValidateUser(ok); err != nil {
			t.Errorf("ValidateUser(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"1abc", "-root", "a b", "a;b", strings.Repeat("x", 33)} {
		if err := ValidateUser(bad); err == nil {
			t.Errorf("ValidateUser(%q) = nil, want error", bad)
		}
	}
	for _, ok := range []string{"", "~", "~/work", "/", "/home/dev", "/home/dev/a b"} {
		if err := ValidateDir(ok); err != nil {
			t.Errorf("ValidateDir(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"work", "./x", "/tmp\nx", "C:\\Users"} {
		if err := ValidateDir(bad); err == nil {
			t.Errorf("ValidateDir(%q) = nil, want error", bad)
		}
	}
	if NormalizeDir("") != "~" || NormalizeDir(" /x ") != "/x" {
		t.Fatal("NormalizeDir 结果不符合预期")
	}
}

func TestValidateRemotePath(t *testing.T) {
	got, err := ValidateRemotePath("/home/dev//a/./b")
	if err != nil || got != "/home/dev/a/b" {
		t.Fatalf("clean path = %q, %v", got, err)
	}
	for _, bad := range []string{"", "relative", "/a/../b", "/a\x00b", "/a\nb"} {
		if _, err := ValidateRemotePath(bad); err == nil {
			t.Errorf("ValidateRemotePath(%q) = nil, want error", bad)
		}
	}
}
