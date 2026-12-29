package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/xywendz/terminal-fly/internal/domain"
	"github.com/xywendz/terminal-fly/internal/wslx"
)

// 测试钩子：默认指向 wslx 的真实实现，单测可替换以模拟 WSL 的各种响应。
var (
	wslProbe        = wslx.Probe
	wslDistroExists = wslx.DistroExists
	wslTest         = wslx.Test
	wslNewSession   = func(id string, opts wslx.SessionOptions) (terminalSession, error) {
		return wslx.NewSession(id, opts)
	}
)

// WSLStatus 返回本机 WSL 可用性与发行版列表（供前端下拉选择）。
func (a *App) WSLStatus() wslx.Status {
	return wslProbe()
}

// requireSSH 拦截只支持 SSH 主机的入口。
func requireSSH(host domain.Host, msg string) error {
	if !host.IsWSL() {
		return nil
	}
	if msg == "" {
		msg = "该操作仅支持 SSH 主机"
	}
	return domain.NewError(domain.CodeInvalid, msg, nil)
}

// normalizeSize 给终端尺寸兜底默认值。
func normalizeSize(cols, rows int) (int, int) {
	if cols <= 0 {
		cols = 100
	}
	if rows <= 0 {
		rows = 30
	}
	return cols, rows
}

// openWSLSession 打开一个本地 WSL 会话。
//
// 与 SSH 会话的差异：
//   - 无连接池（每个标签一个 wsl.exe 进程，WSL2 的发行版实例由 WSL 服务复用）；
//   - 无指纹校验与凭证（本机、当前 Windows 用户的 WSL 身份）；
//   - 启动前预检发行版是否存在，避免打开标签后才发现配置失效。
func (a *App) openWSLSession(host domain.Host, req OpenSessionRequest, id, logID string, log logFunc, start time.Time) (domain.SessionInfo, error) {
	cols, rows := normalizeSize(req.Cols, req.Rows)
	distro := strings.TrimSpace(host.WSLDistro)
	user := strings.TrimSpace(host.WSLUser)
	dir := strings.TrimSpace(host.WSLDir)

	logf(log, "info", fmt.Sprintf("开始连接 %s (wsl://%s)", host.Name, distro))

	exists, err := wslDistroExists(distro)
	if err != nil {
		logf(log, "error", domain.MessageOf(err))
		return domain.SessionInfo{}, err
	}
	if !exists {
		err = domain.Errorf(domain.CodeNotFound, "发行版「%s」不存在或未注册，请在主机设置中重新选择", distro)
		logf(log, "error", domain.MessageOf(err))
		return domain.SessionInfo{}, err
	}

	userLabel := user
	if userLabel == "" {
		userLabel = "默认用户"
	}
	dirLabel := dir
	if dirLabel == "" {
		dirLabel = "~"
	}
	logf(log, "info", fmt.Sprintf("正在启动 WSL 发行版 %s（用户 %s，目录 %s）", distro, userLabel, dirLabel))

	info := domain.SessionInfo{
		ID:        id,
		HostID:    host.ID,
		HostName:  host.Name,
		Kind:      domain.HostKindWSL,
		Address:   host.AddressString(),
		Username:  user,
		Title:     strings.TrimSpace(req.Title),
		Status:    domain.SessionConnecting,
		Cols:      cols,
		Rows:      rows,
		StartedAt: now(),
	}
	if info.Username == "" {
		info.Username = "default"
	}
	if info.Title == "" {
		info.Title = host.Name
	}

	// 先注册占位条目再启动：wsl.exe 可能在 NewSession 返回前就退出（发行版启动失败等），
	// 退出回调必须能找到条目，否则会话状态会残留在"连接中"。
	entry := &sessionEntry{info: info, host: host}
	a.mu.Lock()
	a.sessions[id] = entry
	a.mu.Unlock()

	term := host.TerminalType
	if term == "" {
		term = "xterm-256color"
	}
	logf(log, "info", fmt.Sprintf("正在分配伪终端（term=%s, %dx%d）", term, cols, rows))
	sess, err := wslNewSession(id, wslx.SessionOptions{
		Distro: distro,
		User:   user,
		Dir:    dir,
		Term:   term,
		Cols:   cols,
		Rows:   rows,
		OnData: func(data []byte) {
			a.emit(EventTerminalData, terminalDataEvent{SessionID: id, Data: b64(data)})
		},
		OnExit: func(reason string) {
			a.onSessionExit(id, reason)
		},
	})
	if err != nil {
		a.mu.Lock()
		delete(a.sessions, id)
		a.mu.Unlock()
		logf(log, "error", "启动 WSL 会话失败: "+domain.MessageOf(err))
		return domain.SessionInfo{}, err
	}

	a.mu.Lock()
	entry.sess = sess
	stillRegistered := a.sessions[id] == entry
	if stillRegistered {
		entry.info.Status = domain.SessionActive
	}
	info = entry.info
	a.mu.Unlock()

	if !stillRegistered {
		_ = sess.Close()
		err = domain.NewError(domain.CodeNetwork,
			"WSL 会话在启动后立即结束，请检查发行版与用户配置", nil)
		logf(log, "error", domain.MessageOf(err))
		return domain.SessionInfo{}, err
	}

	a.touchHost(host.ID)
	logf(log, "success", fmt.Sprintf("连接完成，终端已就绪（总耗时 %d ms）", now().Sub(start).Milliseconds()))
	a.emit(EventTerminalState, info)
	return info, nil
}

// testWSLHost 测试 WSL 主机：校验字段、确认发行版已注册，并实际启动一次。
func (a *App) testWSLHost(h domain.Host, start time.Time) TestHostResult {
	fail := func(msg string) TestHostResult {
		return TestHostResult{OK: false, Message: msg, DurationMs: now().Sub(start).Milliseconds()}
	}
	distro := strings.TrimSpace(h.WSLDistro)
	user := strings.TrimSpace(h.WSLUser)
	dir := strings.TrimSpace(h.WSLDir)
	if err := wslx.ValidateLaunch(distro, user, dir); err != nil {
		return fail(domain.MessageOf(err))
	}
	st := wslProbe()
	if !st.Available {
		return fail(st.Reason)
	}
	var found *wslx.Distro
	for i := range st.Distros {
		if strings.EqualFold(st.Distros[i].Name, distro) {
			found = &st.Distros[i]
			break
		}
	}
	if found == nil {
		return fail(fmt.Sprintf("发行版「%s」不存在或未注册", distro))
	}
	if err := wslTest(distro, user, dir, 30*time.Second); err != nil {
		return fail(domain.MessageOf(err))
	}
	version := found.Name
	if found.Version > 0 {
		version = fmt.Sprintf("WSL %d · %s", found.Version, found.Name)
	}
	return TestHostResult{
		OK:            true,
		Message:       "连接成功",
		ServerVersion: version,
		DurationMs:    now().Sub(start).Milliseconds(),
	}
}
