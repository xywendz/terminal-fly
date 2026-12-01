package app

import (
	"sort"
	"strings"

	"github.com/xywendz/terminal-fly/internal/domain"
	"github.com/xywendz/terminal-fly/internal/sshx"
)

// OpenSessionRequest 是打开终端的入参。
type OpenSessionRequest struct {
	HostID string `json:"host_id"`
	Cols   int    `json:"cols"`
	Rows   int    `json:"rows"`
	Title  string `json:"title"`
}

// terminalDataEvent 是终端输出事件载荷。
type terminalDataEvent struct {
	SessionID string `json:"session_id"`
	// Data 是 base64 编码的原始字节流。
	Data string `json:"data"`
}

// OpenSession 连接主机并打开一个交互式终端。
func (a *App) OpenSession(req OpenSessionRequest) (domain.SessionInfo, error) {
	host, err := a.GetHost(req.HostID)
	if err != nil {
		return domain.SessionInfo{}, err
	}
	prefs, _ := a.prefs.Load()

	client, release, err := a.acquireClient(host)
	if err != nil {
		return domain.SessionInfo{}, err
	}

	id := newID("sess")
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
		return domain.SessionInfo{}, domain.NewError(domain.CodeNetwork,
			"远程会话在建立后立即结束，请检查服务端是否允许交互式 Shell", nil)
	}

	a.touchHost(host.ID)
	a.emit(EventTerminalState, info)
	return info, nil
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
		sess *sshx.Session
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
	var sess *sshx.Session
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
	var sess *sshx.Session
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
func (a *App) UploadToSession(id string, paths []string) error {
	a.mu.Lock()
	entry, ok := a.sessions[id]
	var sess *sshx.Session
	if ok {
		sess = entry.sess
	}
	a.mu.Unlock()
	if !ok || sess == nil {
		return domain.Errorf(domain.CodeNotFound, "会话不存在或已关闭: %s", id)
	}
	return sess.UploadFiles(paths)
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

// acquireClient 获取某主机的连接（带引用计数）。
//
// 同一主机上的多个终端标签页与文件传输共享一条 SSH 连接：既省去重复认证，
// 也避免服务端因为连接数过多而拒绝。引用归零时自动关闭。
func (a *App) acquireClient(h domain.Host) (*sshx.Client, func(), error) {
	a.mu.Lock()
	if pc, ok := a.clients[h.ID]; ok && pc.client.Alive() {
		pc.refs++
		a.mu.Unlock()
		return pc.client, func() { a.releaseClient(h.ID) }, nil
	}
	a.mu.Unlock()

	client, err := a.dialHost(h)
	if err != nil {
		return nil, nil, err
	}

	a.mu.Lock()
	if pc, ok := a.clients[h.ID]; ok && pc.client.Alive() {
		// 并发场景下别的协程已经建立连接，丢弃自己这条，避免连接泄漏。
		pc.refs++
		a.mu.Unlock()
		_ = client.Close()
		return pc.client, func() { a.releaseClient(h.ID) }, nil
	}
	a.clients[h.ID] = &pooledClient{client: client, refs: 1}
	a.mu.Unlock()

	return client, func() { a.releaseClient(h.ID) }, nil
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
