package app

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/xywendz/terminal-fly/internal/domain"
	"github.com/xywendz/terminal-fly/internal/platform/credential"
	"github.com/xywendz/terminal-fly/internal/wslx"
)

type fakeTerminalSession struct {
	mu      sync.Mutex
	written [][]byte
	resizes [][2]int
	closed  bool
}

func (f *fakeTerminalSession) Write(data []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.written = append(f.written, append([]byte(nil), data...))
	return nil
}

func (f *fakeTerminalSession) Resize(cols, rows int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.resizes = append(f.resizes, [2]int{cols, rows})
	return nil
}

func (f *fakeTerminalSession) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

func saveWSLHost(t *testing.T, a *App, distro, user, dir string) domain.Host {
	t.Helper()
	h, err := a.SaveHost(HostInput{Host: HostDraft{
		Name:      "本地 " + distro,
		Kind:      domain.HostKindWSL,
		WSLDistro: distro,
		WSLUser:   user,
		WSLDir:    dir,
	}})
	if err != nil {
		t.Fatalf("SaveHost WSL: %v", err)
	}
	return h
}

func TestSaveHostWSLValidationAndNormalization(t *testing.T) {
	a := newTestApp(t)

	cases := []struct {
		name, distro, user, dir string
	}{
		{"空发行版", "", "", ""},
		{"选项注入", "-d", "", ""},
		{"非法用户", "Ubuntu", "root; rm -rf /", ""},
		{"相对目录", "Ubuntu", "", "work"},
		{"含控制字符", "Ubuntu", "", "/home\nx"},
	}
	for _, c := range cases {
		_, err := a.SaveHost(HostInput{Host: HostDraft{
			Name: c.name, Kind: domain.HostKindWSL,
			WSLDistro: c.distro, WSLUser: c.user, WSLDir: c.dir,
		}})
		if err == nil || domain.CodeOf(err) != domain.CodeInvalid {
			t.Errorf("%s 应返回 invalid_argument，实际 %v", c.name, err)
		}
	}

	h := saveWSLHost(t, a, "Ubuntu-22.04", "dev", "~")
	if !h.IsWSL() || h.WSLDistro != "Ubuntu-22.04" || h.WSLUser != "dev" || h.WSLDir != "" {
		t.Fatalf("WSL 字段保存错误: %+v", h)
	}
	if h.Address != "" || h.Port != 0 || h.Username != "" || h.AuthMethod != "" ||
		h.ProxyCommand != "" || h.JumpHostID != "" {
		t.Fatalf("WSL 主机不应残留 SSH 字段: %+v", h)
	}
	if h.AddressString() != "wsl://Ubuntu-22.04" {
		t.Fatalf("AddressString = %q", h.AddressString())
	}
	if h.TerminalType != "xterm-256color" {
		t.Fatalf("TerminalType 默认值错误: %q", h.TerminalType)
	}

	// 新建 SSH 主机（不带 kind）应维持旧行为。
	ssh, err := a.SaveHost(HostInput{Host: HostDraft{
		Name: "prod", Address: "10.0.0.1", Port: 22, Username: "root",
	}})
	if err != nil {
		t.Fatalf("保存 SSH 主机: %v", err)
	}
	if ssh.EffectiveKind() != domain.HostKindSSH || ssh.WSLDistro != "" {
		t.Fatalf("老数据兼容错误: %+v", ssh)
	}
}

func TestSaveHostSwitchSSHToWSLClearsSecretsAndJump(t *testing.T) {
	a := newTestApp(t)
	bastion, err := a.SaveHost(HostInput{Host: HostDraft{
		Name: "bastion", Address: "10.0.0.1", Port: 22, Username: "root",
	}})
	if err != nil {
		t.Fatalf("保存跳板机: %v", err)
	}
	pw := "s3cret"
	ssh, err := a.SaveHost(HostInput{
		Host: HostDraft{
			Name: "dev", Address: "10.0.0.2", Port: 22, Username: "root",
			JumpHostID: bastion.ID,
		},
		Password: &pw,
	})
	if err != nil {
		t.Fatalf("保存 SSH 主机: %v", err)
	}
	if !ssh.HasPassword {
		t.Fatal("密码标记应存在")
	}
	// WSL 主机不能作为跳板机。
	if _, err := a.SaveHost(HostInput{Host: HostDraft{
		Name: "wsl-hop", Kind: domain.HostKindWSL, WSLDistro: "Ubuntu", JumpHostID: bastion.ID,
	}}); err == nil || domain.CodeOf(err) != domain.CodeInvalid {
		t.Fatalf("WSL 配跳板应报错，实际 %v", err)
	}
	// SSH 主机不能把 WSL 主机设为跳板。
	wsl := saveWSLHost(t, a, "Ubuntu", "", "")
	_, err = a.SaveHost(HostInput{Host: HostDraft{
		Name: "via-wsl", Address: "10.0.0.3", Port: 22, Username: "root", JumpHostID: wsl.ID,
	}})
	if err == nil || domain.CodeOf(err) != domain.CodeInvalid {
		t.Fatalf("WSL 主机作跳板应报错，实际 %v", err)
	}

	// 同一主机由 SSH 改为 WSL：清空跳板、地址与凭证。
	converted, err := a.SaveHost(HostInput{Host: HostDraft{
		ID: ssh.ID, Name: "dev", Kind: domain.HostKindWSL, WSLDistro: "Debian",
	}})
	if err != nil {
		t.Fatalf("切换为 WSL: %v", err)
	}
	if !converted.IsWSL() || converted.JumpHostID != "" || converted.Address != "" ||
		converted.HasPassword || converted.KeyHasPassphrase {
		t.Fatalf("切换后字段/凭证未清理: %+v", converted)
	}
	if _, err := a.cred.Get(credential.HostPasswordKey(ssh.ID)); err == nil {
		t.Fatal("切换为 WSL 后密码凭证应已删除")
	}
}

func TestTestHostWSLValidationAndSuccess(t *testing.T) {
	a := newTestApp(t)

	invalid := a.testWSLHost(domain.Host{WSLDistro: ""}, time.Now())
	if invalid.OK || invalid.Message == "" {
		t.Fatalf("空发行版应测试失败: %+v", invalid)
	}

	origProbe, origExists, origTest := wslProbe, wslDistroExists, wslTest
	t.Cleanup(func() { wslProbe, wslDistroExists, wslTest = origProbe, origExists, origTest })
	wslProbe = func() wslx.Status {
		return wslx.Status{Available: true, Distros: []wslx.Distro{{Name: "Ubuntu-22.04", Version: 2, IsDefault: true}}}
	}
	wslDistroExists = func(name string) (bool, error) { return name == "Ubuntu-22.04", nil }
	wslTest = func(distro, user, dir string, timeout time.Duration) error {
		if distro != "Ubuntu-22.04" || wslx.NormalizeDir(dir) != "~" {
			t.Errorf("Test 入参不符: %q %q", distro, dir)
		}
		return nil
	}
	h := domain.Host{Kind: domain.HostKindWSL, WSLDistro: "Ubuntu-22.04"}
	res := a.testWSLHost(h, time.Now())
	if !res.OK || res.ServerVersion != "WSL 2 · Ubuntu-22.04" {
		t.Fatalf("测试连接结果错误: %+v", res)
	}

	noDistro := a.testWSLHost(domain.Host{Kind: domain.HostKindWSL, WSLDistro: "NotInstalled"}, time.Now())
	if noDistro.OK {
		t.Fatal("不存在的发行版应失败")
	}
	wslTest = func(string, string, string, time.Duration) error { return errors.New("启动失败") }
	failed := a.testWSLHost(h, time.Now())
	if failed.OK || failed.Message != "启动失败" {
		t.Fatalf("Test 失败未透出: %+v", failed)
	}
}

func TestOpenWSLSessionLifecycle(t *testing.T) {
	a := newTestApp(t)
	host := saveWSLHost(t, a, "Ubuntu-22.04", "dev", "")

	fake := &fakeTerminalSession{}
	var gotOpts wslx.SessionOptions
	origExists, origNew := wslDistroExists, wslNewSession
	t.Cleanup(func() { wslDistroExists, wslNewSession = origExists, origNew })
	wslDistroExists = func(name string) (bool, error) { return name == "Ubuntu-22.04", nil }
	wslNewSession = func(id string, opts wslx.SessionOptions) (terminalSession, error) {
		gotOpts = opts
		return fake, nil
	}

	info, err := a.OpenSession(OpenSessionRequest{HostID: host.ID, Cols: 120, Rows: 40})
	if err != nil {
		t.Fatalf("OpenSession: %v", err)
	}
	if info.Kind != domain.HostKindWSL || info.Address != "wsl://Ubuntu-22.04" ||
		info.Username != "dev" || info.Status != domain.SessionActive {
		t.Fatalf("会话信息错误: %+v", info)
	}
	if gotOpts.Distro != "Ubuntu-22.04" || gotOpts.User != "dev" || gotOpts.Dir != "" ||
		gotOpts.Cols != 120 || gotOpts.Rows != 40 {
		t.Fatalf("启动参数错误: %+v", gotOpts)
	}
	if len(a.ListSessions()) != 1 {
		t.Fatal("活动会话数应为 1")
	}

	if err := a.WriteSession(info.ID, []byte("ls\r")); err != nil {
		t.Fatalf("WriteSession: %v", err)
	}
	if len(fake.written) != 1 || string(fake.written[0]) != "ls\r" {
		t.Fatalf("写入未到达终端: %q", fake.written)
	}
	if err := a.ResizeSession(info.ID, 90, 30); err != nil {
		t.Fatalf("ResizeSession: %v", err)
	}
	if len(fake.resizes) != 1 || fake.resizes[0] != [2]int{90, 30} {
		t.Fatalf("尺寸未同步: %v", fake.resizes)
	}
	// WSL 会话不实现 fileUploader（rz/sz）。
	if err := a.UploadToSession(info.ID, []string{"/tmp/a"}); err == nil ||
		domain.CodeOf(err) != domain.CodeInvalid {
		t.Fatalf("WSL 会话调 rz/sz 应报 invalid_argument，实际 %v", err)
	}

	if err := a.CloseSession(info.ID); err != nil {
		t.Fatalf("CloseSession: %v", err)
	}
	if !fake.closed || len(a.ListSessions()) != 0 {
		t.Fatal("关闭后应终止会话并从活动列表移除")
	}
}

func TestOpenWSLSessionFailurePaths(t *testing.T) {
	a := newTestApp(t)
	host := saveWSLHost(t, a, "Ubuntu", "", "")

	origExists, origNew := wslDistroExists, wslNewSession
	t.Cleanup(func() { wslDistroExists, wslNewSession = origExists, origNew })

	wslDistroExists = func(string) (bool, error) { return false, nil }
	if _, err := a.OpenSession(OpenSessionRequest{HostID: host.ID}); err == nil ||
		domain.CodeOf(err) != domain.CodeNotFound {
		t.Fatalf("发行版缺失应报 not_found，实际 %v", err)
	}
	if len(a.ListSessions()) != 0 {
		t.Fatal("失败后不应残留会话")
	}

	wslDistroExists = func(string) (bool, error) { return true, nil }
	wslNewSession = func(id string, opts wslx.SessionOptions) (terminalSession, error) {
		// 模拟 wsl.exe 在 NewSession 返回前就退出。
		opts.OnExit("退出码 1")
		return &fakeTerminalSession{}, nil
	}
	if _, err := a.OpenSession(OpenSessionRequest{HostID: host.ID}); err == nil ||
		domain.CodeOf(err) != domain.CodeNetwork {
		t.Fatalf("立即退出应报 network，实际 %v", err)
	}
	if len(a.ListSessions()) != 0 {
		t.Fatal("立即退出后不应残留会话")
	}
}

func TestRequireSSH(t *testing.T) {
	if err := requireSSH(domain.Host{Name: "prod"}, ""); err != nil {
		t.Fatalf("SSH 主机不应被拦截: %v", err)
	}
	err := requireSSH(domain.Host{Name: "Ubuntu", Kind: domain.HostKindWSL}, "自定义提示")
	if err == nil || domain.CodeOf(err) != domain.CodeInvalid || domain.MessageOf(err) != "自定义提示" {
		t.Fatalf("WSL 主机应被拦截并保留自定义提示: %v", err)
	}
}
