package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/xywendz/terminal-fly/internal/domain"
	"github.com/xywendz/terminal-fly/internal/platform/credential"
	gh "github.com/xywendz/terminal-fly/internal/platform/github"
	"github.com/xywendz/terminal-fly/internal/platform/store"
)

const (
	// oauthTokenKey 是 GitHub access token 在加密凭证库中的键。
	oauthTokenKey = "oauth/github/access_token"
	// syncPasswordKey 是同步口令在本机加密凭证库中的键。它不随 Gist 上传。
	syncPasswordKey = "sync/passphrase"

	oauthRefreshTokenKey = "oauth/github/refresh_token"
	oauthTokenExpiresKey = "oauth/github/access_token_expires_at"
	// tokenRefreshSkew 是在到期前提前刷新的余量，避免请求途中刚好过期。
	tokenRefreshSkew = 2 * time.Minute
)

// syncInitialDelay 是启动后首次检查同步的延迟：等前端订阅完 sync:state 事件再发请求，
// 否则最早那几条状态推送会丢失，界面停在「未同步」上。测试可临时改小。
var syncInitialDelay = 3 * time.Second

// SyncStatus 是前端展示所需的同步状态快照。
type SyncStatus struct {
	LoggedIn      bool      `json:"logged_in"`
	Login         string    `json:"login,omitempty"`
	State         string    `json:"state"` // disabled | login | idle | syncing | error
	LastSuccessAt time.Time `json:"last_success_at,omitzero"`
	LastError     string    `json:"last_error,omitempty"`
	GistID        string    `json:"gist_id,omitempty"`
	// RateLimitedUntil 是 GitHub API 限流的恢复时间；未限流时为零值。
	RateLimitedUntil time.Time `json:"rate_limited_until,omitzero"`

	SyncPasswords   bool `json:"sync_passwords"`
	SyncKeys        bool `json:"sync_keys"`
	HasSyncPassword bool `json:"has_sync_password"`
	// SecretsLocked 表示远端含加密凭证，但本机口令缺失或不正确。
	SecretsLocked bool `json:"secrets_locked"`
}

// LoginSession 是设备码登录过程中展示给用户的公开信息。
type LoginSession struct {
	UserCode        string    `json:"user_code"`
	VerificationURI string    `json:"verification_uri"`
	ExpiresAt       time.Time `json:"expires_at"`
	Status          string    `json:"status"` // pending | success | expired | denied
}

// SyncEvent 通过 sync:state 推送给前端，登录中时附带验证码信息。
type SyncEvent struct {
	SyncStatus
	LoginSession *LoginSession `json:"login_session,omitempty"`
}

type loginState struct {
	deviceCode string
	userCode   string
	uri        string
	interval   time.Duration
	expiresAt  time.Time
	lastPoll   time.Time
	status     string
}

// SyncManager 编排设备码登录与后台同步。
//
// 同步只在两种时机发生：软件启动时向服务端检查一次，以及本地同步数据
// （主机、分组、收藏、密钥、删除标记）真的发生改动时。不设定时轮询——
// 远端改动由下次启动或下次本地改动时的合并流程带回，需要立刻拉取时用
// 设置页的「立即同步」。本地变更检测靠内容指纹 + 内容哈希，不需要 fsnotify。
type SyncManager struct {
	a      *App
	oauth  *gh.OAuthClient
	gists  *gh.GistClient
	states *store.SyncStateStore

	mu      sync.Mutex
	state   store.SyncState
	login   *loginState
	syncing bool
	// applying 表示当前正处于「把远端数据落盘」的过程：此时的配置写入由同步自己触发，
	// 不能再反过来触发一轮同步。
	applying bool
	// localFingerprint 是上次观察到的同步相关本地数据指纹，用于区分
	// 「改了主机/收藏」与「只是改了本机偏好」这类写入。
	localFingerprint string

	workMu  sync.Mutex
	trigger chan struct{}
	ctx     context.Context
	cancel  context.CancelFunc
	// worker 跟踪后台启动检查/变更触发协程。Stop 取消后必须等它退出，
	// 否则应用关闭（或测试清理临时目录）时仍可能有写入落到磁盘上。
	worker sync.WaitGroup

	// 凭证明文/密文缓存：明文没变时复用同一个密文，避免随机 nonce 让
	// 每次同步都误判为"本地有改动"。均由 mu 保护。
	secretsPlain    domain.SyncSecrets
	secretsBlob     string
	secretsBlobHash string
}

func newSyncManager(a *App) *SyncManager {
	state, err := a.syncState.Load()
	if err != nil {
		log.Printf("读取同步状态失败，按新设备处理: %v", err)
		state = store.SyncState{}
	}
	if state.DeviceID == "" {
		state.DeviceID = "dev_" + fmt.Sprintf("%x", sha256.Sum256([]byte(now().Format(time.RFC3339Nano))))[:12]
	}
	m := &SyncManager{
		a:       a,
		oauth:   &gh.OAuthClient{},
		gists:   &gh.GistClient{},
		states:  a.syncState,
		state:   state,
		trigger: make(chan struct{}, 1),
	}
	// Gist 请求拿到 401 时自动轮换 token 并重试一次；刷新失败会清理本机授权。
	m.gists.RefreshToken = func(ctx context.Context) (string, error) {
		return m.refreshAccessToken(ctx)
	}
	return m
}

// ---------- 对外状态与操作 ----------

func (a *App) StartSync(ctx context.Context) { a.sync.Start(ctx) }
func (a *App) SyncStatus() SyncStatus        { return a.sync.Status() }
func (a *App) SyncLoginStart() (LoginSession, error) {
	return a.sync.LoginStart()
}
func (a *App) SyncLoginPoll() (LoginSession, error) { return a.sync.LoginPoll() }
func (a *App) SyncLoginCancel()                     { a.sync.LoginCancel() }
func (a *App) SyncLogout() error                    { return a.sync.Logout() }
func (a *App) SyncNow() error                       { return a.sync.SyncNow() }
func (a *App) SyncSetGistID(id string) error {
	return a.sync.SetGistID(id)
}
func (a *App) SyncSetPassword(password string) error {
	return a.sync.SetPassword(password)
}
func (a *App) SyncSetOptions(syncPasswords, syncKeys bool) error {
	return a.sync.SetOptions(syncPasswords, syncKeys)
}

// SyncNotifyActive 供外部声明「本地同步数据已修改」。
// 常规改动由保存路径自动触发，这里只供特殊场景补发。
func (a *App) SyncNotifyActive() { a.sync.NotifyLocalChange() }

func (m *SyncManager) Status() SyncStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.statusLocked()
}

func (m *SyncManager) statusLocked() SyncStatus {
	s := SyncStatus{
		LoggedIn:         strings.TrimSpace(m.state.Login) != "" || m.hasToken(),
		Login:            m.state.Login,
		State:            "idle",
		LastSuccessAt:    m.state.LastSuccessAt,
		LastError:        m.state.LastError,
		GistID:           m.state.GistID,
		RateLimitedUntil: m.activeRateLimitLocked(),
		SyncPasswords:    m.state.SyncPasswords,
		SyncKeys:         m.state.SyncKeys,
		HasSyncPassword:  m.hasSyncPassword(),
		SecretsLocked:    m.state.SecretsLocked,
	}
	if m.login != nil {
		s.State = "login"
	} else if m.syncing {
		s.State = "syncing"
	} else if !s.LoggedIn {
		s.State = "disabled"
	} else if s.LastError != "" {
		s.State = "error"
	}
	return s
}

func (m *SyncManager) hasToken() bool {
	token, err := m.a.cred.Get(oauthTokenKey)
	return err == nil && strings.TrimSpace(token) != ""
}

// activeRateLimitLocked 返回仍在生效的限流恢复时间；窗口已过则返回零值。
func (m *SyncManager) activeRateLimitLocked() time.Time {
	if m.state.RateLimitedUntil.IsZero() || now().After(m.state.RateLimitedUntil) {
		return time.Time{}
	}
	return m.state.RateLimitedUntil
}

func (m *SyncManager) rateLimitedUntil() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.activeRateLimitLocked()
}

func (m *SyncManager) token() (string, error) {
	token, err := m.a.cred.Get(oauthTokenKey)
	if err != nil || strings.TrimSpace(token) == "" {
		return "", domain.NewError(domain.CodeAuth, "尚未登录 GitHub", nil)
	}
	// 会过期的 token 在到期前主动轮换；刷新失败时保留旧 token，让 API 请求
	// 再试一次，真正的失效会由 Gist 客户端的 401 重试路径处理。
	if expiry := m.tokenExpiry(); !expiry.IsZero() && now().After(expiry.Add(-tokenRefreshSkew)) {
		if refreshed, refreshErr := m.refreshAccessToken(m.background()); refreshErr == nil {
			return refreshed, nil
		}
	}
	return token, nil
}

func (m *SyncManager) tokenExpiry() time.Time {
	raw, err := m.a.cred.Get(oauthTokenExpiresKey)
	if err != nil || strings.TrimSpace(raw) == "" {
		return time.Time{}
	}
	at, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}
	}
	return at
}

// saveTokenResponse 保存 access token、refresh token 与到期时间。
// refresh token 每次使用后立即失效，因此轮换后必须覆盖旧值。
func (m *SyncManager) saveTokenResponse(resp gh.TokenResponse) error {
	if strings.TrimSpace(resp.AccessToken) == "" {
		return errors.New("GitHub 未返回 access token")
	}
	if err := m.a.cred.Put(oauthTokenKey, resp.AccessToken); err != nil {
		return domain.NewError(domain.CodeInternal, "保存 GitHub token 失败", err)
	}
	if resp.RefreshToken != "" {
		if err := m.a.cred.Put(oauthRefreshTokenKey, resp.RefreshToken); err != nil {
			return domain.NewError(domain.CodeInternal, "保存 GitHub refresh token 失败", err)
		}
	}
	if resp.ExpiresIn > 0 {
		expiry := now().Add(time.Duration(resp.ExpiresIn) * time.Second).Format(time.RFC3339Nano)
		if err := m.a.cred.Put(oauthTokenExpiresKey, expiry); err != nil {
			return domain.NewError(domain.CodeInternal, "保存 GitHub token 有效期失败", err)
		}
	} else {
		// 长期 token 没有有效期，清掉旧值避免下次误判为即将过期。
		_ = m.a.cred.Delete(oauthTokenExpiresKey)
	}
	return nil
}

// refreshAccessToken 用本机 refresh token 换取新 token。
func (m *SyncManager) refreshAccessToken(ctx context.Context) (string, error) {
	refreshToken, err := m.a.cred.Get(oauthRefreshTokenKey)
	if err != nil || strings.TrimSpace(refreshToken) == "" {
		return "", domain.NewError(domain.CodeAuth, "GitHub 授权已过期，请重新登录", nil)
	}
	resp, err := m.oauth.Refresh(ctx, refreshToken)
	if err != nil {
		if errors.Is(err, gh.ErrBadRefreshToken) {
			m.clearExpiredAuth()
		}
		return "", domain.NewError(domain.CodeAuth, "刷新 GitHub 授权失败："+err.Error(), err)
	}
	if err := m.saveTokenResponse(resp); err != nil {
		return "", err
	}
	return resp.AccessToken, nil
}

// clearExpiredAuth 在 refresh token 失效后清理本机授权，界面回到未登录状态。
func (m *SyncManager) clearExpiredAuth() {
	_ = m.a.cred.Delete(oauthTokenKey)
	_ = m.a.cred.Delete(oauthRefreshTokenKey)
	_ = m.a.cred.Delete(oauthTokenExpiresKey)
	m.mu.Lock()
	m.state.Login = ""
	m.state.LastError = "GitHub 授权已过期，请重新登录"
	m.state.RateLimitedUntil = time.Time{}
	m.saveStateLocked()
	m.emitLocked()
	m.mu.Unlock()
}

func (m *SyncManager) hasRefreshToken() bool {
	rt, err := m.a.cred.Get(oauthRefreshTokenKey)
	return err == nil && strings.TrimSpace(rt) != ""
}

func (m *SyncManager) hasSyncPassword() bool {
	pw, err := m.a.cred.Get(syncPasswordKey)
	return err == nil && strings.TrimSpace(pw) != ""
}

func (m *SyncManager) syncPassword() (string, error) {
	pw, err := m.a.cred.Get(syncPasswordKey)
	if err != nil || strings.TrimSpace(pw) == "" {
		return "", domain.NewError(domain.CodeAuth, "尚未设置同步口令", nil)
	}
	return pw, nil
}

// SetPassword 设置或更新同步口令。更新后下次同步会用新口令重新加密凭证，
// 其他设备需要同步输入新口令才能继续解密。
func (m *SyncManager) SetPassword(password string) error {
	if strings.TrimSpace(password) == "" {
		return domain.NewError(domain.CodeInvalid, "同步口令不能为空", nil)
	}
	if err := m.a.cred.Put(syncPasswordKey, password); err != nil {
		return domain.NewError(domain.CodeInternal, "保存同步口令失败", err)
	}
	m.mu.Lock()
	m.secretsBlob = ""
	m.secretsBlobHash = ""
	m.state.SecretsLocked = false
	m.saveStateLocked()
	m.emitLocked()
	m.mu.Unlock()
	m.NotifyLocalChange()
	return nil
}

// SetOptions 控制本机是否把主机密码、密钥凭证纳入同步。
func (m *SyncManager) SetOptions(syncPasswords, syncKeys bool) error {
	if (syncPasswords || syncKeys) && !m.hasSyncPassword() {
		return domain.NewError(domain.CodeInvalid, "请先设置同步口令，再开启凭证同步", nil)
	}
	m.mu.Lock()
	m.state.SyncPasswords = syncPasswords
	m.state.SyncKeys = syncKeys
	m.secretsBlob = ""
	m.secretsBlobHash = ""
	m.saveStateLocked()
	m.emitLocked()
	m.mu.Unlock()
	m.NotifyLocalChange()
	return nil
}

func (m *SyncManager) emitLocked() {
	event := SyncEvent{SyncStatus: m.statusLocked()}
	if m.login != nil {
		event.LoginSession = &LoginSession{
			UserCode:        gh.FormatUserCode(m.login.userCode),
			VerificationURI: m.login.uri,
			ExpiresAt:       m.login.expiresAt,
			Status:          m.login.status,
		}
	}
	m.a.emit(EventSyncState, event)
}

func (m *SyncManager) saveStateLocked() {
	if err := m.states.Save(m.state); err != nil {
		log.Printf("保存同步状态失败: %v", err)
	}
}

// ---------- 设备码登录 ----------

func (m *SyncManager) LoginStart() (LoginSession, error) {
	if m.hasToken() {
		return LoginSession{}, domain.NewError(domain.CodeConflict, "已经登录 GitHub，请先退出登录", nil)
	}
	m.mu.Lock()
	if m.login != nil {
		session := m.loginSessionLocked()
		m.mu.Unlock()
		return session, nil
	}
	m.mu.Unlock()

	auth, err := m.oauth.StartDeviceFlow(m.background())
	if err != nil {
		return LoginSession{}, domain.NewError(domain.CodeAuth, err.Error(), nil)
	}
	m.mu.Lock()
	m.login = &loginState{
		deviceCode: auth.DeviceCode,
		userCode:   auth.UserCode,
		uri:        auth.VerificationURI,
		interval:   gh.PollInterval(auth.Interval),
		expiresAt:  gh.ParseExpiresIn(auth.ExpiresIn),
		status:     "pending",
	}
	session := m.loginSessionLocked()
	m.emitLocked()
	m.mu.Unlock()
	return session, nil
}

func (m *SyncManager) loginSessionLocked() LoginSession {
	if m.login == nil {
		return LoginSession{Status: "none"}
	}
	return LoginSession{
		UserCode:        gh.FormatUserCode(m.login.userCode),
		VerificationURI: m.login.uri,
		ExpiresAt:       m.login.expiresAt,
		Status:          m.login.status,
	}
}

func (m *SyncManager) LoginPoll() (LoginSession, error) {
	m.mu.Lock()
	if m.login == nil {
		m.mu.Unlock()
		// 授权已在某一次轮询里完成，但那次响应可能没送到前端（对话框关闭、
		// Wails 调用超时等）。此时本机已有 token，幂等返回 success 让界面自愈。
		if m.hasToken() {
			return LoginSession{Status: "success"}, nil
		}
		return LoginSession{}, domain.NewError(domain.CodeNotFound, "没有进行中的 GitHub 授权", nil)
	}
	if m.login.status != "pending" {
		session := m.loginSessionLocked()
		m.mu.Unlock()
		return session, nil
	}
	if now().After(m.login.expiresAt) {
		m.login.status = "expired"
		session := m.loginSessionLocked()
		m.login = nil
		m.emitLocked()
		m.mu.Unlock()
		return session, nil
	}
	if !m.login.lastPoll.IsZero() && now().Before(m.login.lastPoll.Add(m.login.interval)) {
		session := m.loginSessionLocked()
		m.mu.Unlock()
		return session, nil
	}
	m.login.lastPoll = now()
	deviceCode := m.login.deviceCode
	m.mu.Unlock()

	tokens, err := m.oauth.ExchangeToken(m.background(), deviceCode)
	switch {
	case err == nil:
		login, nameErr := m.oauth.Login(m.background(), tokens.AccessToken)
		if nameErr != nil {
			login = ""
		}
		if saveErr := m.saveTokenResponse(tokens); saveErr != nil {
			m.mu.Lock()
			m.state.LastError = saveErr.Error()
			m.saveStateLocked()
			m.emitLocked()
			m.mu.Unlock()
			return LoginSession{}, saveErr
		}
		m.mu.Lock()
		m.state.Login = login
		m.state.LastError = ""
		m.saveStateLocked()
		m.login = nil
		m.emitLocked()
		m.mu.Unlock()
		m.NotifyLocalChange()
		return LoginSession{Status: "success"}, nil

	case errors.Is(err, gh.ErrAuthorizationPending):
		return m.LoginPollStatus(), nil
	case errors.Is(err, gh.ErrSlowDown):
		m.mu.Lock()
		if m.login != nil {
			m.login.interval += 5 * time.Second
		}
		m.mu.Unlock()
		return m.LoginPollStatus(), nil
	case errors.Is(err, gh.ErrExpiredToken), errors.Is(err, gh.ErrAccessDenied):
		status := "expired"
		if errors.Is(err, gh.ErrAccessDenied) {
			status = "denied"
		}
		m.mu.Lock()
		if m.login != nil {
			m.login.status = status
		}
		session := m.loginSessionLocked()
		m.login = nil
		m.emitLocked()
		m.mu.Unlock()
		return session, nil
	default:
		m.mu.Lock()
		if m.login != nil {
			m.state.LastError = err.Error()
			m.saveStateLocked()
			m.emitLocked()
		}
		m.mu.Unlock()
		return LoginSession{}, domain.NewError(domain.CodeNetwork, "GitHub 授权请求失败", err)
	}
}

// LoginPollStatus 只读取当前会话状态，不触发网络请求。
func (m *SyncManager) LoginPollStatus() LoginSession {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.loginSessionLocked()
}

func (m *SyncManager) LoginCancel() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.login == nil {
		return
	}
	m.login = nil
	m.emitLocked()
}

func (m *SyncManager) Logout() error {
	if err := m.a.cred.Delete(oauthTokenKey); err != nil {
		return domain.NewError(domain.CodeInternal, "清除 GitHub token 失败", err)
	}
	_ = m.a.cred.Delete(oauthRefreshTokenKey)
	_ = m.a.cred.Delete(oauthTokenExpiresKey)
	m.mu.Lock()
	m.state.Login = ""
	m.state.GistID = ""
	m.state.LastETag = ""
	m.state.BaseHash = ""
	m.state.LastSuccessAt = time.Time{}
	m.state.LastError = ""
	m.state.FailedCount = 0
	m.state.RateLimitedUntil = time.Time{}
	m.state.SecretsLocked = false
	m.secretsBlob = ""
	m.secretsBlobHash = ""
	m.saveStateLocked()
	m.login = nil
	m.emitLocked()
	m.mu.Unlock()
	_ = m.states.SaveBase(domain.EmptySyncPayload())
	return nil
}

func (m *SyncManager) SetGistID(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return domain.NewError(domain.CodeInvalid, "Gist ID 不能为空", nil)
	}
	if _, err := m.token(); err != nil {
		return err
	}
	m.mu.Lock()
	m.state.GistID = id
	m.state.LastETag = ""
	m.state.BaseHash = ""
	m.state.LastError = ""
	m.saveStateLocked()
	m.emitLocked()
	m.mu.Unlock()
	m.NotifyLocalChange()
	return nil
}

// ---------- 后台循环 ----------

func (m *SyncManager) background() context.Context {
	m.mu.Lock()
	ctx := m.ctx
	m.mu.Unlock()
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func (m *SyncManager) Start(ctx context.Context) {
	m.mu.Lock()
	if m.cancel != nil {
		m.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	m.ctx = ctx
	m.cancel = cancel
	m.worker.Add(1)
	m.mu.Unlock()

	// 记下启动时的本地数据指纹：此后只有真正改动同步数据才会触发同步，
	// 改主题、改字号这类本机偏好不会白跑一次网络请求。
	m.rememberFingerprint()

	go func() {
		defer m.worker.Done()
		// 打开软件时向服务端检查一次：远端有变化就合并回本地并写回。
		timer := time.NewTimer(syncInitialDelay)
		select {
		case <-timer.C:
			_ = m.run(ctx)
		case <-ctx.Done():
			timer.Stop()
			return
		}
		timer.Stop()

		// 之后只等本地改动触发；没有轮询，也就不会在空闲时消耗 GitHub 配额。
		for {
			select {
			case <-m.trigger:
				// 合并连续触发：一次改动可能伴随多次配置保存。
				for {
					select {
					case <-m.trigger:
						continue
					default:
					}
					break
				}
				_ = m.run(ctx)
			case <-ctx.Done():
				return
			}
		}
	}()
}

func (m *SyncManager) Stop() {
	m.mu.Lock()
	cancel := m.cancel
	m.cancel = nil
	// 保留已取消的 ctx：退出后在途的手动同步也应拿到取消信号，
	// 而不是回退到 Background 继续跑网络请求。
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	// 等到后台协程真正退出：它可能正在写 sync_state.json 或合并远端数据，
	// 提前返回会让关闭进程/测试清理临时目录时撞上仍在写的文件。
	m.worker.Wait()
}

// NotifyLocalChange 由同步数据相关的设置变更调用（登录完成、指定 Gist、改同步口令等），
// 立即排一次同步。配置文件的改动请走 NotifyDataSaved，那里会先比对指纹。
func (m *SyncManager) NotifyLocalChange() {
	if !m.hasToken() {
		return
	}
	m.requestSync()
}

// NotifyDataSaved 在每次同步数据落盘后调用，判断这次保存是否动了同步数据。
// 只有主机、分组、收藏、密钥、删除标记真正变化时才触发同步；偏好与历史是本机数据。
func (m *SyncManager) NotifyDataSaved() {
	if m == nil || !m.hasToken() {
		return
	}
	fingerprint := m.syncFingerprint()
	m.mu.Lock()
	prev, applying := m.localFingerprint, m.applying
	m.localFingerprint = fingerprint
	m.mu.Unlock()
	// applying：这批写入来自远端合并本身，触发同步只会绕回自己；
	// prev == fingerprint：这次保存只改了本机数据，同步内容没变。
	if applying || prev == fingerprint {
		return
	}
	m.requestSync()
}

// requestSync 把一次同步请求投递给后台 goroutine；已有待处理请求时直接合并。
func (m *SyncManager) requestSync() {
	select {
	case m.trigger <- struct{}{}:
	default:
	}
}

// rememberFingerprint 记录当前同步数据指纹，作为后续变更判断的基准。
func (m *SyncManager) rememberFingerprint() {
	fingerprint := m.syncFingerprint()
	m.mu.Lock()
	m.localFingerprint = fingerprint
	m.mu.Unlock()
}

// syncFingerprint 只对参与同步的数据取指纹。
func (m *SyncManager) syncFingerprint() string {
	p, err := m.snapshot()
	if err != nil {
		return ""
	}
	return dataHash(p)
}

// RecordDeletion 记录一条删除标记，使删除动作能传播到其他设备。
// 它本身不触发同步，由调用方随后的数据保存统一触发，避免只同步到删除前的数据。
func (m *SyncManager) RecordDeletion(kind domain.SyncTombstoneKind, id string) {
	if m == nil || id == "" {
		return
	}
	m.mu.Lock()
	m.state.Tombstones = append(m.state.Tombstones, domain.SyncTombstone{
		Kind: kind, ID: id, DeletedAt: now(),
	})
	m.saveStateLocked()
	m.mu.Unlock()
}

// setTombstones 用合并结果替换本地删除标记。
func (m *SyncManager) setTombstones(list []domain.SyncTombstone) {
	m.mu.Lock()
	m.state.Tombstones = append([]domain.SyncTombstone{}, list...)
	m.saveStateLocked()
	m.mu.Unlock()
}

func (m *SyncManager) tombstones() []domain.SyncTombstone {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]domain.SyncTombstone{}, m.state.Tombstones...)
}

// SyncNow 立即同步一次；调用方是用户手动点击，因此等当前同步结束后再跑，不会被丢弃。
func (m *SyncManager) SyncNow() error {
	if _, err := m.token(); err != nil {
		return err
	}
	return m.run(m.background())
}

// tick 用于内部的可丢弃触发：已有同步在跑时直接放弃本次，避免重复请求。
func (m *SyncManager) tick(ctx context.Context) error {
	if !m.workMu.TryLock() {
		return nil
	}
	defer m.workMu.Unlock()
	return m.doSync(ctx)
}

// run 串行执行一次同步并等待工作锁：启动检查与本地改动触发都用它，
// 保证「刚改完就退出」这类改动不会被 TryLock 丢掉。
func (m *SyncManager) run(ctx context.Context) error {
	m.workMu.Lock()
	defer m.workMu.Unlock()
	return m.doSync(ctx)
}

func (m *SyncManager) doSync(ctx context.Context) error {
	// 限流窗口内不发起任何请求：提前重试只会继续收到 403，并把「最近错误」刷成同一条消息。
	if until := m.rateLimitedUntil(); !until.IsZero() {
		return domain.Errorf(domain.CodeRateLimited,
			"GitHub API 速率限制，%s 后自动恢复", until.Local().Format("01-02 15:04"))
	}

	token, err := m.token()
	if err != nil {
		return err
	}

	m.mu.Lock()
	m.syncing = true
	m.emitLocked()
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.syncing = false
		m.emitLocked()
		m.mu.Unlock()
	}()

	local, err := m.snapshot()
	if err != nil {
		return m.fail(err)
	}
	localPlain, err := m.buildSecrets()
	if err != nil {
		m.markSecretsLocked(err)
	} else if blob, sealErr := m.sealedSecrets(localPlain); sealErr != nil {
		m.markSecretsLocked(sealErr)
	} else {
		local.Secrets = blob
	}
	localHash := dataHash(local)

	// 首次同步：发现或创建私有 Gist。
	m.mu.Lock()
	gistID, lastETag, baseHash := m.state.GistID, m.state.LastETag, m.state.BaseHash
	m.mu.Unlock()
	localChanged := baseHash == "" || localHash != baseHash
	if gistID == "" {
		discovered, err := m.gists.Discover(ctx, token)
		if err != nil {
			return m.fail(err)
		}
		if discovered == "" {
			created, err := m.gists.Create(ctx, token, encodePayload(local))
			if err != nil {
				return m.fail(err)
			}
			discovered = created.ID
		}
		gistID = discovered
		m.mu.Lock()
		m.state.GistID = gistID
		m.saveStateLocked()
		m.mu.Unlock()
	}

	// token 可能在上一步之后被轮换，重新取一次避免把旧值带给后续请求。
	token, err = m.token()
	if err != nil {
		return m.fail(err)
	}
	// 本地无改动时走条件请求：远端没变就是一个 304，GitHub 不计入速率限制，
	// 所以「启动时检查一次」在谁都没改的情况下几乎不消耗配额。
	var remoteGist gh.Gist
	if !localChanged && lastETag != "" {
		remoteGist, err = m.gists.GetIfChanged(ctx, token, gistID, lastETag)
		if err != nil {
			return m.fail(err)
		}
		if remoteGist.NotModified {
			return nil
		}
	} else {
		remoteGist, err = m.gists.Get(ctx, token, gistID)
		if err != nil {
			return m.fail(err)
		}
	}
	remote, err := decodePayload(remoteGist.Content)
	if err != nil {
		return m.fail(err)
	}

	remoteChanged := remoteGist.ETag == "" || remoteGist.ETag != lastETag
	if !localChanged && !remoteChanged {
		return nil
	}

	base, err := m.states.LoadBase()
	if err != nil {
		return m.fail(err)
	}
	base = domain.SanitizeForSync(base)

	merged, mergedPlain, err := m.mergePayload(base, local, remote, localPlain)
	if err != nil {
		return m.fail(err)
	}
	if localChanged || remoteChanged {
		// 只有远端真的带来了变化才通知界面刷新；纯本地改动不需要打扰用户。
		if err := m.apply(merged, remoteChanged); err != nil {
			return m.fail(err)
		}
	}
	merged.DeviceID = m.deviceID()
	merged.UpdatedAt = now()

	token, err = m.token()
	if err != nil {
		return m.fail(err)
	}
	pushed, err := m.gists.Update(ctx, token, gistID, remoteGist.ETag, encodePayload(merged))
	if errors.Is(err, gh.ErrGistConflict) {
		// 另一台设备刚写过：重读 → 重新合并 → 再校验更新，最多一次。
		latest, getErr := m.gists.Get(ctx, token, gistID)
		if getErr != nil {
			return m.fail(getErr)
		}
		remote2, decodeErr := decodePayload(latest.Content)
		if decodeErr != nil {
			return m.fail(decodeErr)
		}
		local2, snapErr := m.snapshot()
		if snapErr != nil {
			return m.fail(snapErr)
		}
		local2.Secrets = merged.Secrets
		merged, mergedPlain, err = m.mergePayload(base, local2, remote2, mergedPlain)
		if err != nil {
			return m.fail(err)
		}
		if err := m.apply(merged, true); err != nil {
			return m.fail(err)
		}
		merged.DeviceID = m.deviceID()
		merged.UpdatedAt = now()
		token, err = m.token()
		if err != nil {
			return m.fail(err)
		}
		pushed, err = m.gists.Update(ctx, token, gistID, latest.ETag, encodePayload(merged))
	}
	if err != nil {
		return m.fail(err)
	}

	// 应用后本地文件可能被重新计算了凭证标记，用最终快照算哈希避免反复同步。
	finalSnapshot, err := m.snapshot()
	if err != nil {
		return m.fail(err)
	}
	// 用实际推上去的密文算哈希，避免随机 nonce 造成的哈希漂移。
	finalSnapshot.Secrets = merged.Secrets
	m.mu.Lock()
	m.state.LastSuccessAt = now()
	m.state.LastETag = pushed.ETag
	m.state.BaseHash = dataHash(finalSnapshot)
	m.state.FailedCount = 0
	m.state.LastError = ""
	m.state.RateLimitedUntil = time.Time{}
	if m.state.SecretsLocked {
		m.state.LastError = "远端包含加密凭证，请设置正确的同步口令后再试"
	}
	m.saveStateLocked()
	m.emitLocked()
	m.mu.Unlock()
	if err := m.states.SaveBase(domain.SanitizeForSync(merged)); err != nil {
		log.Printf("保存同步基准失败: %v", err)
	}
	return nil
}

func (m *SyncManager) fail(err error) error {
	// 限流不是故障：记录恢复时间，窗口内不再发请求，也不累加失败次数，
	// 避免「最近错误」被同一条 403 反复刷新，掩盖真正的问题。
	var limited *gh.RateLimitError
	if errors.As(err, &limited) {
		until := limited.RetryAt()
		m.mu.Lock()
		m.state.RateLimitedUntil = until
		m.state.FailedCount = 0
		m.state.LastError = limited.Error()
		m.saveStateLocked()
		m.emitLocked()
		m.mu.Unlock()
		return domain.Errorf(domain.CodeRateLimited, "%s", limited.Error())
	}
	if errors.Is(err, gh.ErrUnauthorized) {
		// 老版本只存了 access token，没有 refresh token：无法自动续期，
		// 直接回到未登录状态，用户点一次登录即可恢复。
		if !m.hasRefreshToken() {
			m.clearExpiredAuth()
		}
		err = domain.NewError(domain.CodeAuth, "GitHub 授权已过期，请重新登录", err)
	}
	m.mu.Lock()
	m.state.FailedCount++
	m.state.LastError = err.Error()
	m.saveStateLocked()
	m.emitLocked()
	m.mu.Unlock()
	return err
}

func (m *SyncManager) deviceID() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state.DeviceID
}

// ---------- 快照读取与落地 ----------

func (m *SyncManager) snapshot() (domain.SyncPayload, error) {
	hosts, err := m.a.hosts.Load()
	if err != nil {
		return domain.SyncPayload{}, err
	}
	groups, err := m.a.groups.Load()
	if err != nil {
		return domain.SyncPayload{}, err
	}
	favs, err := m.a.favs.Load()
	if err != nil {
		return domain.SyncPayload{}, err
	}
	keys, err := m.a.keys.Load()
	if err != nil {
		return domain.SyncPayload{}, err
	}
	p := domain.EmptySyncPayload()
	p.DeviceID = m.deviceID()
	p.UpdatedAt = now()
	p.Hosts = hosts
	p.Groups = groups
	p.Folders = favs.Folders
	p.Commands = favs.Commands
	p.Keys = keys
	p.Tombstones = m.tombstones()
	return domain.SanitizeForSync(p), nil
}

func (m *SyncManager) apply(p domain.SyncPayload, notify bool) error {
	// 落盘期间的配置写入由同步自己发起，不能再反过来触发新一轮同步。
	m.mu.Lock()
	m.applying = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.applying = false
		m.mu.Unlock()
	}()
	m.setTombstones(p.Tombstones)

	hosts := append([]domain.Host{}, p.Hosts...)
	for i := range hosts {
		hosts[i].HasPassword = credentialExists(m.a.cred.Get(credential.HostPasswordKey(hosts[i].ID)))
		hosts[i].KeyHasPassphrase = credentialExists(m.a.cred.Get(credential.HostPassphraseKey(hosts[i].ID)))
	}
	keys := append([]domain.KeyMeta{}, p.Keys...)
	missingPrivate := 0
	for i := range keys {
		if _, err := m.a.cred.Get(credential.KeyPrivateKey(keys[i].ID)); err != nil {
			missingPrivate++
		}
	}
	if err := m.a.saveHosts(hosts); err != nil {
		return err
	}
	if err := m.a.saveGroups(p.Groups); err != nil {
		return err
	}
	if err := m.a.saveFavorites(store.FavoritesDoc{Folders: p.Folders, Commands: p.Commands}); err != nil {
		return err
	}
	if err := m.a.saveKeys(keys); err != nil {
		return err
	}
	// 删除标记也在指纹里，落盘完成后重新对齐基准，避免下一次保存白跑一次同步。
	m.rememberFingerprint()
	if notify {
		m.a.emit(EventSyncApplied, map[string]any{"missing_private_keys": missingPrivate})
	}
	return nil
}

func credentialExists(_ string, err error) bool { return err == nil }

// 同步数据的统一写入口：保存成功后比对指纹，只有内容真的变了才排队同步。
// 偏好、历史等本机数据不走这里，不会被误判为「需要同步」。
func (a *App) saveHosts(hosts []domain.Host) error {
	if err := a.hosts.Save(hosts); err != nil {
		return err
	}
	a.sync.NotifyDataSaved()
	return nil
}

func (a *App) saveGroups(groups []string) error {
	if err := a.groups.Save(groups); err != nil {
		return err
	}
	a.sync.NotifyDataSaved()
	return nil
}

func (a *App) saveFavorites(doc store.FavoritesDoc) error {
	if err := a.favs.Save(doc); err != nil {
		return err
	}
	a.sync.NotifyDataSaved()
	return nil
}

func (a *App) saveKeys(keys []domain.KeyMeta) error {
	if err := a.keys.Save(keys); err != nil {
		return err
	}
	a.sync.NotifyDataSaved()
	return nil
}

// dataHash 忽略时间戳与设备 ID，只对真正的数据内容取哈希。
func dataHash(p domain.SyncPayload) string {
	q := p
	q.DeviceID = ""
	q.UpdatedAt = time.Time{}
	b, err := json.Marshal(q)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func encodePayload(p domain.SyncPayload) string {
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return "{}"
	}
	return string(b)
}

func decodePayload(content string) (domain.SyncPayload, error) {
	if strings.TrimSpace(content) == "" {
		return domain.EmptySyncPayload(), nil
	}
	var p domain.SyncPayload
	if err := json.Unmarshal([]byte(content), &p); err != nil {
		return domain.SyncPayload{}, fmt.Errorf("远端同步数据格式错误: %w", err)
	}
	if p.Schema != domain.SyncSchemaVersion {
		return domain.SyncPayload{}, fmt.Errorf("远端同步数据版本 %d 不受支持（当前版本 %d）", p.Schema, domain.SyncSchemaVersion)
	}
	return domain.SanitizeForSync(p), nil
}
