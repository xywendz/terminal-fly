package app

import (
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/xywendz/terminal-fly/internal/domain"
	"github.com/xywendz/terminal-fly/internal/sshx"
	"github.com/xywendz/terminal-fly/internal/wslx"
)

// progressFunc 是传输进度回调的统一签名：sshx.ProgressFunc 与 wslx.ProgressFunc
// 都是它的具名类型，未具名的值可以直接传给两者。
type progressFunc = func(done, total int64)

// TransferRequest 描述一次文件传输。
//
// 上传：LocalPaths → RemoteDir；下载：RemotePaths → LocalDir。
// 两个来源字段都支持多选，逐个文件生成独立任务，便于分别查看进度。
type TransferRequest struct {
	SessionID   string   `json:"session_id"`
	HostID      string   `json:"host_id"`
	LocalPaths  []string `json:"local_paths"`
	RemotePaths []string `json:"remote_paths"`
	RemoteDir   string   `json:"remote_dir"`
	LocalDir    string   `json:"local_dir"`
	// RemoteFile / LocalFile 用于"单文件指定目标名"的场景（scp 的改名语义）。
	// 设置后优先于目录 + 原文件名。
	RemoteFile string `json:"remote_file"`
	LocalFile  string `json:"local_file"`
	Recursive  bool   `json:"recursive"`
}

// RemoteListRequest 是远端目录浏览入参。
type RemoteListRequest struct {
	SessionID string `json:"session_id"`
	HostID    string `json:"host_id"`
	Path      string `json:"path"`
}

// RemoteListResult 是远端目录浏览结果。
type RemoteListResult struct {
	Path    string               `json:"path"`
	Entries []domain.RemoteEntry `json:"entries"`
}

// Upload 上传本地文件/目录到远端目录。
//
// SSH 主机走 SFTP，WSL 主机走 wslx 的 tar 管道；任务模型与事件流完全一致。
func (a *App) Upload(req TransferRequest) ([]domain.TransferTask, error) {
	if len(req.LocalPaths) == 0 {
		return nil, domain.NewError(domain.CodeInvalid, "请选择要上传的本地文件", nil)
	}
	remoteDir := strings.TrimSpace(req.RemoteDir)
	if remoteDir == "" {
		remoteDir = "."
	}
	host, err := a.transferHost(req.SessionID, req.HostID)
	if err != nil {
		return nil, err
	}
	run, release, err := a.transferUploader(host)
	if err != nil {
		return nil, err
	}

	var tasks []domain.TransferTask
	for _, local := range req.LocalPaths {
		local := local
		target := ""
		if req.RemoteFile != "" && len(req.LocalPaths) == 1 {
			target = req.RemoteFile
		} else {
			target = path.Join(remoteDir, filepath.Base(local))
		}
		task := domain.TransferTask{
			HostID:     req.HostID,
			SessionID:  req.SessionID,
			Direction:  domain.TransferUpload,
			LocalPath:  local,
			RemotePath: target,
			Name:       filepath.Base(local),
		}
		tasks = append(tasks, a.runTransfer(task, func(prog progressFunc, cancel <-chan struct{}) error {
			return run(local, target, req.Recursive, prog, cancel)
		}))
	}
	a.releaseWhenSettled(tasks, release)
	return tasks, nil
}

// Download 下载远端文件/目录到本地目录。
func (a *App) Download(req TransferRequest) ([]domain.TransferTask, error) {
	if len(req.RemotePaths) == 0 {
		return nil, domain.NewError(domain.CodeInvalid, "请选择要下载的远端文件", nil)
	}
	localDir := strings.TrimSpace(req.LocalDir)
	if localDir == "" && req.LocalFile == "" {
		return nil, domain.NewError(domain.CodeInvalid, "请指定本地保存目录", nil)
	}
	host, err := a.transferHost(req.SessionID, req.HostID)
	if err != nil {
		return nil, err
	}
	run, release, err := a.transferDownloader(host)
	if err != nil {
		return nil, err
	}

	var tasks []domain.TransferTask
	for _, remote := range req.RemotePaths {
		remote := remote
		target := ""
		if req.LocalFile != "" && len(req.RemotePaths) == 1 {
			target = req.LocalFile
		} else {
			target = filepath.Join(localDir, filepath.FromSlash(path.Base(remote)))
		}
		task := domain.TransferTask{
			HostID:     req.HostID,
			SessionID:  req.SessionID,
			Direction:  domain.TransferDownload,
			LocalPath:  target,
			RemotePath: remote,
			Name:       path.Base(remote),
		}
		tasks = append(tasks, a.runTransfer(task, func(prog progressFunc, cancel <-chan struct{}) error {
			return run(remote, target, req.Recursive, prog, cancel)
		}))
	}
	a.releaseWhenSettled(tasks, release)
	return tasks, nil
}

// uploadFunc / downloadFunc 是两种后端的统一执行签名。
type uploadFunc func(localPath, remotePath string, recursive bool, prog progressFunc, cancel <-chan struct{}) error
type downloadFunc func(remotePath, localPath string, recursive bool, prog progressFunc, cancel <-chan struct{}) error

// transferUploader 按主机类型返回上传执行函数与连接释放函数（WSL 无需释放）。
func (a *App) transferUploader(host domain.Host) (uploadFunc, func(), error) {
	if host.IsWSL() {
		distro, user := host.WSLDistro, host.WSLUser
		return func(localPath, remotePath string, recursive bool, prog progressFunc, cancel <-chan struct{}) error {
			return wslx.Upload(distro, user, localPath, remotePath, wslx.TransferOptions{
				Recursive: recursive,
				Progress:  prog,
				Cancel:    cancel,
			})
		}, func() {}, nil
	}
	client, release, err := a.acquireClient(host)
	if err != nil {
		return nil, nil, err
	}
	return func(localPath, remotePath string, recursive bool, prog progressFunc, cancel <-chan struct{}) error {
		cl, err := sshx.NewSFTP(client)
		if err != nil {
			return err
		}
		defer func() { _ = cl.Close() }()
		return sshx.Upload(cl, localPath, remotePath, sshx.TransferOptions{
			Recursive: recursive,
			Progress:  prog,
			Cancel:    cancel,
		})
	}, release, nil
}

// transferDownloader 按主机类型返回下载执行函数与连接释放函数。
func (a *App) transferDownloader(host domain.Host) (downloadFunc, func(), error) {
	if host.IsWSL() {
		distro, user := host.WSLDistro, host.WSLUser
		return func(remotePath, localPath string, recursive bool, prog progressFunc, cancel <-chan struct{}) error {
			return wslx.Download(distro, user, remotePath, localPath, wslx.TransferOptions{
				Recursive: recursive,
				Progress:  prog,
				Cancel:    cancel,
			})
		}, func() {}, nil
	}
	client, release, err := a.acquireClient(host)
	if err != nil {
		return nil, nil, err
	}
	return func(remotePath, localPath string, recursive bool, prog progressFunc, cancel <-chan struct{}) error {
		cl, err := sshx.NewSFTP(client)
		if err != nil {
			return err
		}
		defer func() { _ = cl.Close() }()
		return sshx.Download(cl, remotePath, localPath, sshx.TransferOptions{
			Recursive: recursive,
			Progress:  prog,
			Cancel:    cancel,
		})
	}, release, nil
}

// releaseWhenSettled 等一批任务全部结束后归还连接引用。
func (a *App) releaseWhenSettled(tasks []domain.TransferTask, release func()) {
	if release == nil {
		return
	}
	go func() {
		for {
			time.Sleep(300 * time.Millisecond)
			if a.transfersSettled(tasks) {
				release()
				return
			}
		}
	}()
}

// transfersSettled 判断一批任务是否都已结束。
func (a *App) transfersSettled(tasks []domain.TransferTask) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, t := range tasks {
		e, ok := a.transfers[t.ID]
		if !ok {
			continue
		}
		switch e.task.Status {
		case domain.TransferRunning, domain.TransferPending:
			return false
		}
	}
	return true
}

// runTransfer 启动一个异步传输任务，进度通过事件推送。
func (a *App) runTransfer(task domain.TransferTask, fn func(progressFunc, <-chan struct{}) error) domain.TransferTask {
	task.ID = newID("xfer")
	task.Status = domain.TransferRunning
	task.StartedAt = now()
	cancel := make(chan struct{})

	a.mu.Lock()
	a.transfers[task.ID] = &transferEntry{task: task, cancel: cancel}
	a.pruneTransfersLocked()
	a.mu.Unlock()
	a.emit(EventTransferTask, task)

	go func() {
		var (
			lastBytes int64
			lastTime  = time.Now()
		)
		prog := func(done, total int64) {
			a.mu.Lock()
			e := a.transfers[task.ID]
			if e == nil {
				a.mu.Unlock()
				return
			}
			e.task.Transferred = done
			if total > 0 {
				e.task.Total = total
			}
			if dt := time.Since(lastTime).Seconds(); dt > 0.25 {
				delta := done - lastBytes
				if delta >= 0 {
					e.task.Speed = int64(float64(delta) / dt)
				}
				lastBytes = done
				lastTime = time.Now()
			}
			snapshot := e.task
			a.mu.Unlock()
			a.emit(EventTransferTask, snapshot)
		}

		err := fn(prog, cancel)

		a.mu.Lock()
		e := a.transfers[task.ID]
		if e != nil {
			switch {
			case err == nil:
				e.task.Status = domain.TransferDone
				e.task.Transferred = e.task.Total
			case domain.CodeOf(err) == domain.CodeCanceled:
				e.task.Status = domain.TransferCanceled
			default:
				e.task.Status = domain.TransferFailed
				e.task.Error = domain.MessageOf(err)
			}
			e.task.FinishedAt = now()
			e.task.Speed = 0
			snapshot := e.task
			a.mu.Unlock()
			a.emit(EventTransferTask, snapshot)
			if err != nil && domain.CodeOf(err) != domain.CodeCanceled {
				a.notify("error", "传输失败: "+domain.MessageOf(err))
			}
			return
		}
		a.mu.Unlock()
	}()

	return task
}

// pruneTransfersLocked 保留最近 200 条任务记录，避免长时间运行后无限增长。
func (a *App) pruneTransfersLocked() {
	if len(a.transfers) <= 200 {
		return
	}
	type kv struct {
		id string
		at time.Time
	}
	list := make([]kv, 0, len(a.transfers))
	for id, e := range a.transfers {
		list = append(list, kv{id: id, at: e.task.StartedAt})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].at.After(list[j].at) })
	for i := 200; i < len(list); i++ {
		delete(a.transfers, list[i].id)
	}
}

// CancelTransfer 取消正在进行的传输。
func (a *App) CancelTransfer(id string) error {
	a.mu.Lock()
	e, ok := a.transfers[id]
	a.mu.Unlock()
	if !ok {
		return domain.Errorf(domain.CodeNotFound, "传输任务不存在: %s", id)
	}
	select {
	case <-e.cancel:
	default:
		close(e.cancel)
	}
	return nil
}

// ListTransfers 返回传输记录（最新在前）。
func (a *App) ListTransfers() []domain.TransferTask {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]domain.TransferTask, 0, len(a.transfers))
	for _, e := range a.transfers {
		out = append(out, e.task)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.After(out[j].StartedAt) })
	return out
}

// ClearFinishedTransfers 清理已结束的传输记录。
func (a *App) ClearFinishedTransfers() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for id, e := range a.transfers {
		switch e.task.Status {
		case domain.TransferRunning, domain.TransferPending:
		default:
			delete(a.transfers, id)
		}
	}
}

// transferHost 解析传输目标主机：优先会话所属主机，其次显式 host_id。
func (a *App) transferHost(sessionID, hostID string) (domain.Host, error) {
	host := domain.Host{}
	if sessionID != "" {
		if h, ok := a.sessionHost(sessionID); ok {
			host = h
		}
	}
	if host.ID == "" {
		if hostID == "" {
			return domain.Host{}, domain.NewError(domain.CodeInvalid, "缺少会话或主机标识", nil)
		}
		h, err := a.GetHost(hostID)
		if err != nil {
			return domain.Host{}, err
		}
		host = h
	}
	return host, nil
}

// acquireForTransfer 优先复用会话连接，否则按主机新建 SSH 连接（仅 SSH 主机）。
func (a *App) acquireForTransfer(sessionID, hostID string) (*sshx.Client, func(), error) {
	host, err := a.transferHost(sessionID, hostID)
	if err != nil {
		return nil, nil, err
	}
	if err := requireSSH(host, ""); err != nil {
		return nil, nil, err
	}
	return a.acquireClient(host)
}

// ListRemote 浏览远端目录（SSH 走 SFTP，WSL 走 wslx）。
func (a *App) ListRemote(req RemoteListRequest) (RemoteListResult, error) {
	host, err := a.transferHost(req.SessionID, req.HostID)
	if err != nil {
		return RemoteListResult{}, err
	}
	if host.IsWSL() {
		dir, entries, err := wslx.ListDir(host.WSLDistro, host.WSLUser, req.Path)
		if err != nil {
			return RemoteListResult{}, err
		}
		return RemoteListResult{Path: dir, Entries: entries}, nil
	}
	client, release, err := a.acquireClient(host)
	if err != nil {
		return RemoteListResult{}, err
	}
	defer release()

	cl, err := sshx.NewSFTP(client)
	if err != nil {
		return RemoteListResult{}, err
	}
	defer func() { _ = cl.Close() }()

	dir := req.Path
	if strings.TrimSpace(dir) == "" {
		if dir, err = sshx.HomeDir(cl); err != nil {
			return RemoteListResult{}, err
		}
	}
	entries, err := sshx.ListRemote(cl, dir)
	if err != nil {
		return RemoteListResult{}, err
	}
	return RemoteListResult{Path: dir, Entries: entries}, nil
}

// RemoteHome 返回远端 home 目录。
func (a *App) RemoteHome(sessionID, hostID string) (string, error) {
	host, err := a.transferHost(sessionID, hostID)
	if err != nil {
		return "", err
	}
	if host.IsWSL() {
		return wslx.Home(host.WSLDistro, host.WSLUser)
	}
	client, release, err := a.acquireClient(host)
	if err != nil {
		return "", err
	}
	defer release()
	cl, err := sshx.NewSFTP(client)
	if err != nil {
		return "", err
	}
	defer func() { _ = cl.Close() }()
	return sshx.HomeDir(cl)
}

// RemoteMkdir 在远端创建目录。
func (a *App) RemoteMkdir(req RemoteListRequest) error {
	host, err := a.transferHost(req.SessionID, req.HostID)
	if err != nil {
		return err
	}
	if host.IsWSL() {
		return wslx.Mkdir(host.WSLDistro, host.WSLUser, req.Path)
	}
	client, release, err := a.acquireClient(host)
	if err != nil {
		return err
	}
	defer release()
	cl, err := sshx.NewSFTP(client)
	if err != nil {
		return err
	}
	defer func() { _ = cl.Close() }()
	return sshx.MkdirRemote(cl, req.Path)
}

// RemoteRemove 删除远端文件或空目录。
func (a *App) RemoteRemove(req RemoteListRequest) error {
	host, err := a.transferHost(req.SessionID, req.HostID)
	if err != nil {
		return err
	}
	if host.IsWSL() {
		return wslx.Remove(host.WSLDistro, host.WSLUser, req.Path)
	}
	client, release, err := a.acquireClient(host)
	if err != nil {
		return err
	}
	defer release()
	cl, err := sshx.NewSFTP(client)
	if err != nil {
		return err
	}
	defer func() { _ = cl.Close() }()
	return sshx.RemoveRemote(cl, req.Path)
}

// ScpResult 是 scp 命令执行结果。
type ScpResult struct {
	Spec     string                `json:"spec"`
	HostID   string                `json:"host_id"`
	HostName string                `json:"host_name"`
	Upload   bool                  `json:"upload"`
	Tasks    []domain.TransferTask `json:"tasks"`
}

// RunScpCommand 执行一行 scp 风格命令。
//
// 支持 scp 的常用子集（-r / -P / 多源），传输底层走 SFTP：
// 与 OpenSSH 9.0 之后把 scp 切到 SFTP 的做法一致，能正确处理大文件、
// 符号链接与权限位，也不必自己实现旧的 scp 协议。
func (a *App) RunScpCommand(command string) (ScpResult, error) {
	spec, err := sshx.ParseScpCommand(command)
	if err != nil {
		return ScpResult{}, err
	}
	host, err := a.resolveScpHost(spec)
	if err != nil {
		return ScpResult{}, err
	}
	if err := requireSSH(host, "scp 命令不支持 WSL 主机，请在传输面板中操作"); err != nil {
		return ScpResult{}, err
	}

	var tasks []domain.TransferTask
	if spec.Upload {
		req := TransferRequest{
			HostID:     host.ID,
			LocalPaths: spec.Sources,
			RemoteDir:  spec.RemotePath,
			Recursive:  spec.Recursive,
		}
		// scp 的改名语义：scp a.txt host:/tmp/b.txt
		// 远端路径不是目录时，把它当作目标文件名而不是目录名。
		if len(spec.Sources) == 1 && !strings.HasSuffix(spec.RemotePath, "/") {
			if exists, isDir := a.remoteProbe(host, spec.RemotePath); exists && !isDir {
				req.RemoteFile = spec.RemotePath
				req.RemoteDir = ""
			}
		}
		tasks, err = a.Upload(req)
	} else {
		remotePaths := spec.Sources
		if spec.RemotePath != "" && len(remotePaths) == 0 {
			remotePaths = []string{spec.RemotePath}
		}
		req := TransferRequest{
			HostID:      host.ID,
			RemotePaths: remotePaths,
			LocalDir:    spec.LocalPath,
			Recursive:   spec.Recursive,
		}
		// 同理：目标不是已存在目录时按文件处理。
		if len(remotePaths) == 1 && !strings.HasSuffix(spec.LocalPath, string(filepath.Separator)) {
			if info, statErr := os.Stat(spec.LocalPath); statErr != nil || !info.IsDir() {
				req.LocalFile = spec.LocalPath
				req.LocalDir = ""
			}
		}
		tasks, err = a.Download(req)
	}
	if err != nil {
		return ScpResult{}, err
	}
	return ScpResult{
		Spec:     command,
		HostID:   host.ID,
		HostName: host.Name,
		Upload:   spec.Upload,
		Tasks:    tasks,
	}, nil
}

// remoteProbe 判断远端路径是否存在、是否为目录。任何错误都按"不存在"处理，
// 让调用方回退到默认的目录语义。
func (a *App) remoteProbe(host domain.Host, remotePath string) (exists, isDir bool) {
	client, release, err := a.acquireClient(host)
	if err != nil {
		return false, false
	}
	defer release()
	cl, err := sshx.NewSFTP(client)
	if err != nil {
		return false, false
	}
	defer func() { _ = cl.Close() }()
	info, err := cl.Stat(remotePath)
	if err != nil {
		return false, false
	}
	return true, info.IsDir()
}

// resolveScpHost 把 user@host 解析成已保存的主机。
func (a *App) resolveScpHost(spec sshx.ScpSpec) (domain.Host, error) {
	hosts, err := a.hosts.Load()
	if err != nil {
		return domain.Host{}, err
	}
	var candidates []domain.Host
	for _, h := range hosts {
		// WSL 主机没有 user@host 语义，不参与 scp 匹配。
		if h.IsWSL() || !strings.EqualFold(h.Address, spec.Remote.Host) {
			continue
		}
		if spec.Remote.User != "" && !strings.EqualFold(h.Username, spec.Remote.User) {
			continue
		}
		candidates = append(candidates, h)
	}
	switch len(candidates) {
	case 0:
		return domain.Host{}, domain.Errorf(domain.CodeNotFound,
			"没有找到地址为 %s 的主机配置，请先在主机列表中添加", spec.Remote.Host)
	case 1:
		return candidates[0], nil
	default:
		names := make([]string, 0, len(candidates))
		for _, c := range candidates {
			names = append(names, c.Name)
		}
		return domain.Host{}, domain.Errorf(domain.CodeConflict,
			"地址 %s 对应多台主机（%s），请在 scp 命令中用不同用户名区分",
			spec.Remote.Host, strings.Join(names, "、"))
	}
}
