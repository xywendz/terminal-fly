package app

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/xywendz/terminal-fly/internal/domain"
	"github.com/xywendz/terminal-fly/internal/sshx"
)

// OpenSessionRequest 是打开终端的入参。
type OpenSessionRequest struct {
	HostID string `json:"host_id"`
	Cols   int    `json:"cols"`
	Rows   int    `json:"rows"`
	Title  string `json:"title"`
	// LogID 由前端生成，用于在会话 ID 产生之前就关联连接日志事件；
	// 留空时退化为会话 ID。
	LogID string `json:"log_id"`
}

// sessionLogEvent 是连接日志事件载荷。
type sessionLogEvent struct {
	// LogID 关联前端打开的占位标签页；SessionID 在会话建立后才有值。
	LogID     string `json:"log_id"`
	SessionID string `json:"session_id"`
	Time      string `json:"time"`
	Level     string `json:"level"`
	Message   string `json:"message"`
}

// logFunc 是连接过程的日志回调；nil 时静默。
type logFunc func(level, message string)

// terminalDataEvent 是终端输出事件载荷。
type terminalDataEvent struct {
	SessionID string `json:"session_id"`
	// Data 是 base64 编码的原始字节流。
	Data string `json:"data"`
}

// OpenSession 连接主机并打开一个交互式终端。
//
// 连接过程通过 session:log 事件逐步上报（拨号 / 认证 / Shell），
// 前端用 log_id 关联"连接日志"占位标签页，让用户在等待期间有反馈可看。
func (a *App) OpenSession(req OpenSessionRequest) (domain.SessionInfo, error) {
	start := now()
	host, err := a.GetHost(req.HostID)
	if err != nil {
		return domain.SessionInfo{}, err
	}
	prefs, _ := a.prefs.Load()

	id := newID("sess")
	logID := strings.TrimSpace(req.LogID)
	if logID == "" {
		logID = id
	}
	log := func(level, message string) {
		a.emit(EventSessionLog, sessionLogEvent{
			LogID:     logID,
			SessionID: id,
			Time:      now().Format("15:04:05"),
			Level:     level,
			Message:   message,
		})
	}

	if host.IsWSL() {
		return a.openWSLSession(host, req, id, logID, log, start)
	}

	log("info", fmt.Sprintf("开始连接 %s (%s@%s)", host.Name, host.Username, host.AddressString()))

	client, release, chain, err := a.acquireClientChain(host, log, start)
	if err != nil {
		return domain.SessionInfo{}, err
	}

	cols, rows := req.Cols, req.Rows
	if cols <= 0 {
		cols = 100
	}
	if rows <= 0 {
		rows = 30
	}

	info := domain.SessionInfo{
		ID:        id,
		HostID:    host.ID,
		HostName:  host.Name,
		Address:   host.AddressString(),
		Username:  host.Username,
		Title:     strings.TrimSpace(req.Title),
		Status:    domain.SessionConnecting,
		Cols:      cols,
		Rows:      rows,
		StartedAt: now(),
		JumpHosts: jumpNames(jumpChainOf(chain)),
	}
	if info.Title == "" {
		info.Title = host.Name
	}

	// 先注册占位条目，再建立 Shell。
	// 远端 Shell 有可能在 NewShell 返回之前就退出（例如服务端禁止登录 Shell），
	// 若等 NewShell 之后再注册，退出回调会找不到条目，导致连接引用泄漏。
	entry := &sessionEntry{info: info, host: host, release: release}
	a.mu.Lock()
	a.sessions[id] = entry
	a.mu.Unlock()

	log("info", fmt.Sprintf("正在打开交互式 Shell（term=%s, %dx%d）", host.TerminalType, cols, rows))
	sess, err := client.NewShell(id, sshx.ShellOptions{
		Term:        host.TerminalType,
		Cols:        cols,
		Rows:        rows,
		DownloadDir: prefs.DownloadDir,
		UploadDir:   prefs.UploadDir,
		OnData: func(data []byte) {
			a.emit(EventTerminalData, terminalDataEvent{SessionID: id, Data: b64(data)})
		},
		OnExit: func(reason string) {
			a.onSessionExit(id, reason)
		},
		OnTransfer: func(transferring bool) {
			a.mu.Lock()
			if s, ok := a.sessions[id]; ok {
				s.info.Transferring = transferring
			}
			a.mu.Unlock()
			a.emit(EventTransferState, map[string]any{
				"session_id":   id,
				"transferring": transferring,
			})
		},
	})
	if err != nil {
		a.mu.Lock()
		delete(a.sessions, id)
		a.mu.Unlock()
		entry.releaseRef()
		log("error", "建立 Shell 失败: "+domain.MessageOf(err))
		return domain.SessionInfo{}, err
	}

	a.mu.Lock()
	entry.sess = sess
	// 会话可能在注册与赋值之间就已退出，此时条目已被移除。
	stillRegistered := a.sessions[id] == entry
	if stillRegistered {
		entry.info.Status = domain.SessionActive
	}
	info = entry.info
	a.mu.Unlock()

	if !stillRegistered {
		_ = sess.Close()
		log("error", "远程会话在建立后立即结束，请检查服务端是否允许交互式 Shell")
		return domain.SessionInfo{}, domain.NewError(domain.CodeNetwork,
			"远程会话在建立后立即结束，请检查服务端是否允许交互式 Shell", nil)
	}

	a.touchHost(host.ID)
	log("success", fmt.Sprintf("连接完成，终端已就绪（总耗时 %d ms）", now().Sub(start).Milliseconds()))
	a.emit(EventTerminalState, info)
	return info, nil
}

// acquireClientChain 是唯一的连接获取入口：解析跳板机链路后逐跳"命中池则复用、
// 否则拨号"，返回目标主机客户端、释放函数，以及本次实际使用的链路（含目标）。
//
// 释放函数按获取的逆序归还每一跳的引用：先放目标，再逐跳放跳板。任一跳失败都会
// 立即回滚已获取的前序跳，不留悬挂引用。
func (a *App) acquireClientChain(h domain.Host, log logFunc, start time.Time) (*sshx.Client, func(), []domain.Host, error) {
	if h.IsWSL() {
		return nil, nil, nil, domain.NewError(domain.CodeInvalid, "该操作仅支持 SSH 主机", nil)
	}
	// 快路径：目标连接已在池中。此时链路早已建立好，既不需要再解析配置，
	// 也不该去给跳板加引用——否则每开一个标签页都会给跳板多记一次引用。
	// 链路配置即使已被改坏，也不影响复用一条活着的连接。
	if client, release, ok := a.poolAcquire(h.ID); ok {
		logf(log, "info", "复用该主机已有的 SSH 连接")
		chain, _ := a.resolveChain(h)
		return client, release, chain, nil
	}

	chain, err := a.resolveChain(h)
	if err != nil {
		return nil, nil, nil, err
	}
	total := len(chain)
	if total > 1 {
		logf(log, "info", "跳板链路："+chainLabel(chain))
	}

	var (
		parent   *sshx.Client
		releases = make([]func(), 0, total)
	)
	fail := func(err error) (*sshx.Client, func(), []domain.Host, error) {
		releaseAll(releases)
		return nil, nil, nil, err
	}

	deadline := start.Add(chainBudget)
	for i, hop := range chain {
		last := i == total-1
		// 整链预算逐跳递减：5 段链路若每跳各等 20s，用户会以为程序卡死。
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return fail(domain.NewError(domain.CodeNetwork,
				fmt.Sprintf("跳板链路总耗时超过 %s，请检查网络或减少跳板层级", chainBudget), nil))
		}
		timeout := hopTimeout
		if remaining < timeout {
			timeout = remaining
		}

		if log != nil && total > 1 {
			if last {
				logf(log, "info", fmt.Sprintf("第 %d/%d 跳：连接目标 %s", i+1, total, hop.AddressString()))
			} else {
				logf(log, "info", fmt.Sprintf("第 %d/%d 跳：连接跳板 %s (%s@%s)",
					i+1, total, hop.Name, hop.Username, hop.AddressString()))
			}
		}
		if total == 1 {
			// 单跳（直连）保持原有日志形态，用户在等待期间能确认"正在认证"。
			logf(log, "info", fmt.Sprintf("正在建立 SSH 连接（认证方式 %s，超时 %s）…",
				hop.AuthMethod, timeout.Round(time.Second)))
		}

		hopStart := now()
		client, release, reused, err := a.acquireHop(hop, parent, timeout, log)
		if err != nil {
			if total > 1 {
				err = wrapHopError(err, i, hop, total)
			}
			logf(log, "error", domain.MessageOf(err))
			return fail(err)
		}
		if total == 1 {
			logf(log, "info", fmt.Sprintf("SSH 连接已建立（耗时 %d ms）", now().Sub(start).Milliseconds()))
		} else if !reused {
			logf(log, "info", fmt.Sprintf("第 %d/%d 跳：已建立（耗时 %d ms）",
				i+1, total, now().Sub(hopStart).Milliseconds()))
		}
		releases = append(releases, release)
		parent = client
	}

	return parent, func() { releaseAll(releases) }, chain, nil
}

// poolAcquire 尝试从池中取一条活着的连接并加一次引用。
func (a *App) poolAcquire(hostID string) (*sshx.Client, func(), bool) {
	if hostID == "" {
		return nil, nil, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	pc, ok := a.clients[hostID]
	if !ok || !pc.client.Alive() {
		return nil, nil, false
	}
	pc.refs++
	return pc.client, func() { a.releaseClient(hostID) }, true
}

// acquireHop 获取单跳连接：池内可用则复用，否则以 parent 为传输层拨号后入池。
// reused 表示是否复用了池中已有连接，调用方据此决定是否上报"已建立"。
func (a *App) acquireHop(h domain.Host, parent *sshx.Client, timeout time.Duration, log logFunc) (*sshx.Client, func(), bool, error) {
	if client, release, ok := a.poolAcquire(h.ID); ok {
		logf(log, "info", "复用该主机已有的 SSH 连接")
		return client, release, true, nil
	}

	client, err := a.dialHostOver(h, HostInput{}, parent, timeout)
	if err != nil {
		return nil, nil, false, err
	}

	a.mu.Lock()
	if pc, ok := a.clients[h.ID]; ok && pc.client.Alive() {
		// 并发场景下别的协程已经建立连接，丢弃自己这条，避免连接泄漏。
		pc.refs++
		a.mu.Unlock()
		_ = client.Close()
		logf(log, "info", "复用并发建立的 SSH 连接")
		return pc.client, func() { a.releaseClient(h.ID) }, true, nil
	}
	a.clients[h.ID] = &pooledClient{client: client, refs: 1}
	a.mu.Unlock()

	return client, func() { a.releaseClient(h.ID) }, false, nil
}

// acquireClient 获取某主机的连接（带引用计数）。
//
// 同一主机上的多个终端标签页与文件传输共享一条 SSH 连接：既省去重复认证，
// 也避免服务端因为连接数过多而拒绝。引用归零时自动关闭。
func (a *App) acquireClient(h domain.Host) (*sshx.Client, func(), error) {
	client, release, _, err := a.acquireClientChain(h, nil, now())
	return client, release, err
}

func (a *App) releaseClient(hostID string) {
	a.mu.Lock()
	pc, ok := a.clients[hostID]
	if !ok {
		a.mu.Unlock()
		return
	}
	pc.refs--
	if pc.refs > 0 {
		a.mu.Unlock()
		return
	}
	delete(a.clients, hostID)
	a.mu.Unlock()
	_ = pc.client.Close()
}

// logf 在未启用连接日志时静默，避免每个调用点都判空。
func logf(log logFunc, level, message string) {
	if log != nil {
		log(level, message)
	}
}

// releaseAll 按逆序归还引用（与获取顺序相反）。
func releaseAll(releases []func()) {
	for i := len(releases) - 1; i >= 0; i-- {
		releases[i]()
	}
}

// wrapHopError 给逐跳失败补上"第几跳、哪台机器"，否则用户只看到一句笼统的连接失败。
func wrapHopError(err error, idx int, hop domain.Host, total int) error {
	msg := domain.MessageOf(err)
	if idx == total-1 {
		return domain.NewError(domain.CodeOf(err),
			fmt.Sprintf("经跳板连接目标 %s (%s) 失败：%s", hop.Name, hop.AddressString(), msg), err)
	}
	return domain.NewError(domain.CodeOf(err),
		fmt.Sprintf("第 %d/%d 跳（跳板 %s %s）连接失败：%s",
			idx+1, total, hop.Name, hop.AddressString(), msg), err)
}

// onSessionExit 在远端会话结束时清理状态并通知前端。
func (a *App) onSessionExit(id, reason string) {
	a.mu.Lock()
	entry, ok := a.sessions[id]
	if ok {
		delete(a.sessions, id)
	}
	var info domain.SessionInfo
	if ok {
		info = entry.info
	}
	a.mu.Unlock()
	if !ok {
		return
	}
	entry.releaseRef()
	info.Status = domain.SessionClosed
	info.ExitReason = reason
	info.EndedAt = now()
	a.emit(EventTerminalState, info)
}

// CloseSession 主动关闭会话。
func (a *App) CloseSession(id string) error {
	a.mu.Lock()
	entry, ok := a.sessions[id]
	if ok {
		delete(a.sessions, id)
	}
	var (
		info domain.SessionInfo
		sess terminalSession
	)
	if ok {
		info = entry.info
		sess = entry.sess
	}
	a.mu.Unlock()
	if !ok {
		return nil
	}
	if sess != nil {
		_ = sess.Close()
	}
	entry.releaseRef()

	info.Status = domain.SessionClosed
	info.ExitReason = "已手动断开"
	info.EndedAt = now()
	a.emit(EventTerminalState, info)
	return nil
}

// closeSessionsOfHost 关闭某主机上的全部会话（删除主机时调用）。
func (a *App) closeSessionsOfHost(hostID string) {
	a.mu.Lock()
	var ids []string
	for id, s := range a.sessions {
		if s.info.HostID == hostID {
			ids = append(ids, id)
		}
	}
	a.mu.Unlock()
	for _, id := range ids {
		_ = a.CloseSession(id)
	}
}

// WriteSession 把键盘输入写入会话。
func (a *App) WriteSession(id string, data []byte) error {
	a.mu.Lock()
	entry, ok := a.sessions[id]
	var sess terminalSession
	if ok {
		sess = entry.sess
	}
	a.mu.Unlock()
	if !ok || sess == nil {
		return domain.Errorf(domain.CodeNotFound, "会话不存在或已关闭: %s", id)
	}
	return sess.Write(data)
}

// ResizeSession 同步终端尺寸。
func (a *App) ResizeSession(id string, cols, rows int) error {
	a.mu.Lock()
	entry, ok := a.sessions[id]
	var sess terminalSession
	if ok {
		entry.info.Cols, entry.info.Rows = cols, rows
		sess = entry.sess
	}
	a.mu.Unlock()
	if !ok || sess == nil {
		return nil
	}
	return sess.Resize(cols, rows)
}

// ListSessions 返回当前活动会话。
func (a *App) ListSessions() []domain.SessionInfo {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]domain.SessionInfo, 0, len(a.sessions))
	for _, s := range a.sessions {
		out = append(out, s.info)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].StartedAt.Before(out[j].StartedAt)
	})
	return out
}

// UploadToSession 触发一次 rz/trz 上传（远端需已进入接收状态）。
//
// 仅 SSH 会话支持；WSL 会话不实现 fileUploader，返回明确提示。
func (a *App) UploadToSession(id string, paths []string) error {
	a.mu.Lock()
	entry, ok := a.sessions[id]
	var sess terminalSession
	if ok {
		sess = entry.sess
	}
	a.mu.Unlock()
	if !ok || sess == nil {
		return domain.Errorf(domain.CodeNotFound, "会话不存在或已关闭: %s", id)
	}
	uploader, ok := sess.(fileUploader)
	if !ok {
		return domain.NewError(domain.CodeInvalid,
			"当前会话不支持 rz/sz 传输（WSL 会话请使用传输面板，或直接在终端内使用 cp）", nil)
	}
	return uploader.UploadFiles(paths)
}

// SessionHost 返回会话对应的主机（供传输面板复用连接）。
func (a *App) sessionHost(id string) (domain.Host, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if s, ok := a.sessions[id]; ok {
		return s.host, true
	}
	return domain.Host{}, false
}
