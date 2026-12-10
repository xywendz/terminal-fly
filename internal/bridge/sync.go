package bridge

import "github.com/xywendz/terminal-fly/internal/app"

// SyncStatus 返回登录状态、最后同步成功时间与最近错误。
func (b *Bridge) SyncStatus() app.SyncStatus { return b.app.SyncStatus() }

// SyncLoginStart 发起设备码授权，返回展示给用户的验证码与验证地址。
func (b *Bridge) SyncLoginStart() (app.LoginSession, error) {
	session, err := b.app.SyncLoginStart()
	return session, fail(err)
}

// SyncLoginPoll 推进一次设备码授权；前端按返回的验证码状态决定继续轮询或结束。
func (b *Bridge) SyncLoginPoll() (app.LoginSession, error) {
	session, err := b.app.SyncLoginPoll()
	return session, fail(err)
}

func (b *Bridge) SyncLoginCancel() { b.app.SyncLoginCancel() }

func (b *Bridge) SyncLogout() error { return fail(b.app.SyncLogout()) }

// SyncNow 立即触发一次同步；前端通过异步绑定调用，不会阻塞界面。
func (b *Bridge) SyncNow() error { return fail(b.app.SyncNow()) }

// SyncSetGistID 手动指定已有同步 Gist，用于第二台设备自动发现失败时兜底。
func (b *Bridge) SyncSetGistID(id string) error { return fail(b.app.SyncSetGistID(id)) }

// SyncSetPassword 设置/更新同步口令，用于加密上传的密码与私钥。
func (b *Bridge) SyncSetPassword(password string) error {
	return fail(b.app.SyncSetPassword(password))
}

// SyncSetOptions 控制是否同步主机密码与密钥凭证。
func (b *Bridge) SyncSetOptions(syncPasswords, syncKeys bool) error {
	return fail(b.app.SyncSetOptions(syncPasswords, syncKeys))
}

// SyncNotifyActive 声明「本地同步数据已修改」；常规改动由后端保存路径自动触发，
// 这里只供特殊场景补发。
func (b *Bridge) SyncNotifyActive() { b.app.SyncNotifyActive() }
