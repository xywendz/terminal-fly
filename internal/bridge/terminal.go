package bridge

import (
	"encoding/base64"

	"github.com/xywendz/terminal-fly/internal/app"
	"github.com/xywendz/terminal-fly/internal/domain"
)

// OpenSession 连接主机并打开终端，返回会话信息。
func (b *Bridge) OpenSession(req app.OpenSessionRequest) (domain.SessionInfo, error) {
	info, err := b.app.OpenSession(req)
	if err != nil {
		return domain.SessionInfo{}, fail(err)
	}
	return info, nil
}

// CloseSession 关闭会话。
func (b *Bridge) CloseSession(id string) error {
	return fail(b.app.CloseSession(id))
}

// WriteSession 写入键盘输入（data 为 base64 编码的字节流）。
//
// 用 base64 而非字符串，是为了让粘贴的二进制、跨块的多字节 UTF-8 序列
// 以及 Ctrl 组合键都能无损到达远端。
func (b *Bridge) WriteSession(id, data string) error {
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return fail(domain.NewError(domain.CodeInvalid, "输入数据编码错误", err))
	}
	return fail(b.app.WriteSession(id, raw))
}

// ResizeSession 同步终端尺寸。
func (b *Bridge) ResizeSession(id string, cols, rows int) error {
	return fail(b.app.ResizeSession(id, cols, rows))
}

// ListSessions 返回活动会话列表。
func (b *Bridge) ListSessions() []domain.SessionInfo {
	return b.app.ListSessions()
}

// UploadToSession 触发 rz/trz 上传。
func (b *Bridge) UploadToSession(id string, paths []string) error {
	return fail(b.app.UploadToSession(id, paths))
}

// Upload 通过 SFTP 上传本地文件到远端目录。
func (b *Bridge) Upload(req app.TransferRequest) ([]domain.TransferTask, error) {
	tasks, err := b.app.Upload(req)
	if err != nil {
		return nil, fail(err)
	}
	return tasks, nil
}

// Download 通过 SFTP 下载远端文件到本地目录。
func (b *Bridge) Download(req app.TransferRequest) ([]domain.TransferTask, error) {
	tasks, err := b.app.Download(req)
	if err != nil {
		return nil, fail(err)
	}
	return tasks, nil
}

// CancelTransfer 取消传输。
func (b *Bridge) CancelTransfer(id string) error {
	return fail(b.app.CancelTransfer(id))
}

// ListTransfers 返回传输记录。
func (b *Bridge) ListTransfers() []domain.TransferTask {
	return b.app.ListTransfers()
}

// ClearFinishedTransfers 清理已结束的传输记录。
func (b *Bridge) ClearFinishedTransfers() {
	b.app.ClearFinishedTransfers()
}

// ListRemote 浏览远端目录。
func (b *Bridge) ListRemote(req app.RemoteListRequest) (app.RemoteListResult, error) {
	res, err := b.app.ListRemote(req)
	if err != nil {
		return app.RemoteListResult{}, fail(err)
	}
	return res, nil
}

// RemoteHome 返回远端 home 目录。
func (b *Bridge) RemoteHome(sessionID, hostID string) (string, error) {
	home, err := b.app.RemoteHome(sessionID, hostID)
	if err != nil {
		return "", fail(err)
	}
	return home, nil
}

// RemoteMkdir 创建远端目录。
func (b *Bridge) RemoteMkdir(req app.RemoteListRequest) error {
	return fail(b.app.RemoteMkdir(req))
}

// RemoteRemove 删除远端文件或空目录。
func (b *Bridge) RemoteRemove(req app.RemoteListRequest) error {
	return fail(b.app.RemoteRemove(req))
}

// RunScpCommand 执行 scp 风格命令。
func (b *Bridge) RunScpCommand(command string) (app.ScpResult, error) {
	res, err := b.app.RunScpCommand(command)
	if err != nil {
		return app.ScpResult{}, fail(err)
	}
	return res, nil
}
