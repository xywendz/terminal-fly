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

	syncPollInterval = 30 * time.Second
	syncInitialDelay = 3 * time.Second
)

// SyncStatus 是前端展示所需的同步状态快照。
type SyncStatus struct {
	LoggedIn      bool      `json:"logged_in"`
	Login         string    `json:"login,omitempty"`
	State         string    `json:"state"` // disabled | login | idle | syncing | error
	LastSuccessAt time.Time `json:"last_success_at,omitzero"`
	LastError     string    `json:"last_error,omitempty"`
	GistID        string    `json:"gist_id,omitempty"`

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
// 设计要点：
//   - 同步在独立 goroutine 中静默运行，成功才更新 LastSuccessAt；
//   - 用工作锁串行化，避免定时器/手动/焦点触发并发写同一份 Gist；
//   - 本地变更检测靠内容哈希，不需要 fsnotify，也不要求业务写入路径埋点。
type SyncManager struct {
	a      *App
	oauth  *gh.OAuthClient
	gists  *gh.GistClient
	states *store.SyncStateStore

	mu      sync.Mutex
	state   store.SyncState
	login   *loginState
	syncing bool

	workMu  sync.Mutex
	trigger chan struct{}
	ctx     context.Context
	cancel  context.CancelFunc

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
func (a *App) SyncNotifyActive() { a.sync.NotifyActive() }

func (m *SyncManager) Status() SyncStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.statusLocked()
}

func (m *SyncManager) statusLocked() SyncStatus {
	s := SyncStatus{
		LoggedIn:        strings.TrimSpace(m.state.Login) != "" || m.hasToken(),
		Login:           m.state.Login,
		State:           "idle",
		LastSuccessAt:   m.state.LastSuccessAt,
		LastError:       m.state.LastError,
		GistID:          m.state.GistID,
		SyncPasswords:   m.state.SyncPasswords,
		SyncKeys:        m.state.SyncKeys,
		HasSyncPassword: m.hasSyncPassword(),
		SecretsLocked:   m.state.SecretsLocked,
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
	m.NotifyActive()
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
	m.NotifyActive()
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
		m.NotifyActive()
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
	m.NotifyActive()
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
	m.mu.Unlock()

	go func() {
		timer := time.NewTimer(syncInitialDelay)
		defer timer.Stop()
		select {
		case <-timer.C:
			_ = m.tick(ctx)
		case <-ctx.Done():
			return
		}
		ticker := time.NewTicker(syncPollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				_ = m.tick(ctx)
			case <-m.trigger:
				// 合并连续触发，避免窗口频繁切换导致重复请求。
				for {
					select {
					case <-m.trigger:
						continue
					default:
						_ = m.tick(ctx)
					}
					break
				}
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
	m.ctx = nil
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (m *SyncManager) NotifyActive() {
	if !m.hasToken() {
		return
	}
	select {
	case m.trigger <- struct{}{}:
	default:
	}
}

func (m *SyncManager) SyncNow() error {
	if _, err := m.token(); err != nil {
		return err
	}
	return m.tick(m.background())
}

func (m *SyncManager) tick(ctx context.Context) error {
	if !m.workMu.TryLock() {
		return nil
	}
	defer m.workMu.Unlock()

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
	gistID := m.state.GistID
	m.mu.Unlock()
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
	remoteGist, err := m.gists.Get(ctx, token, gistID)
	if err != nil {
		return m.fail(err)
	}
	remote, err := decodePayload(remoteGist.Content)
	if err != nil {
		return m.fail(err)
	}

	m.mu.Lock()
	lastETag := m.state.LastETag
	baseHash := m.state.BaseHash
	m.mu.Unlock()
	localChanged := baseHash == "" || localHash != baseHash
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
	return domain.SanitizeForSync(p), nil
}

func (m *SyncManager) apply(p domain.SyncPayload, notify bool) error {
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
	if err := m.a.hosts.Save(hosts); err != nil {
		return err
	}
	if err := m.a.groups.Save(p.Groups); err != nil {
		return err
	}
	if err := m.a.favs.Save(store.FavoritesDoc{Folders: p.Folders, Commands: p.Commands}); err != nil {
		return err
	}
	if err := m.a.keys.Save(keys); err != nil {
		return err
	}
	if notify {
		m.a.emit(EventSyncApplied, map[string]any{"missing_private_keys": missingPrivate})
	}
	return nil
}

func credentialExists(_ string, err error) bool { return err == nil }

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
