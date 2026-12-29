// Package app 是应用服务层：把 SSH 基础设施、持久化仓储与业务规则组合成用例。
//
// 它不依赖 Wails，也不依赖任何界面概念；bridge 包只做 JSON 序列化与参数校验，
// 因此同一套用例可以被 GUI、测试或未来的 CLI 复用。
package app

import (
	"encoding/base64"
	"fmt"
	"runtime"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/xywendz/terminal-fly/internal/domain"
	"github.com/xywendz/terminal-fly/internal/platform/credential"
	"github.com/xywendz/terminal-fly/internal/platform/store"
	"github.com/xywendz/terminal-fly/internal/sshx"
)

// Emitter 把后端事件推送到前端。
type Emitter interface {
	Emit(name string, data ...any)
}

// 事件名常量，前端订阅时使用。
const (
	EventTerminalData  = "terminal:data"
	EventTerminalState = "terminal:state"
	EventSessionLog    = "session:log"
	EventTransferState = "transfer:state"
	EventTransferTask  = "transfer:task"
	EventHostKey       = "hostkey:event"
	EventNotify        = "app:notify"
	EventSyncState     = "sync:state"
	EventSyncApplied   = "sync:applied"
)

// errReadPrivateKey 在凭证密钥失配时给出可操作的提示，而不是只报"读取失败"。
const errReadPrivateKey = "读取私钥失败：凭证密钥与数据不匹配，请恢复数据目录下的 " +
	"credential.key / credential.salt，或设置 TERMINAL_FLY_MASTER_KEY 为原值"

// Options 是构造 App 所需的运行时信息。
type Options struct {
	DataDir string
	Version string
}

// App 聚合全部业务用例。
type App struct {
	paths store.Paths

	prefs *store.PreferencesStore
	hosts *store.HostStore
	// groupMu 串行化"分组清单 + 主机归属"的复合写入：两步必须一起成功，
	// 否则会出现分组改了名但主机还留在旧分组里的中间态。
	groupMu sync.Mutex
	groups  *store.GroupStore
	keys    *store.KeyStore
	favs    *store.FavoritesStore
	hist    *store.HistoryStore
	known   *store.KnownHostsStore
	cred    credential.Store
	// syncState 保存同步元数据与三方合并基准；sync 负责后台静默同步。
	syncState *store.SyncStateStore
	sync      *SyncManager

	verifier *sshx.HostKeyVerifier

	mu        sync.Mutex
	sessions  map[string]*sessionEntry
	clients   map[string]*pooledClient
	transfers map[string]*transferEntry

	emitter Emitter
	version string
}

// terminalSession 是 app 层对「一条交互式终端会话」的最小依赖。
// SSH 会话（*sshx.Session）与本地 WSL 会话（*wslx.Session）都实现它。
type terminalSession interface {
	Write(data []byte) error
	Resize(cols, rows int) error
	Close() error
}

// fileUploader 是可选能力：仅 SSH 会话实现（rz/sz 上传）。
type fileUploader interface {
	UploadFiles(paths []string) error
}

type sessionEntry struct {
	info domain.SessionInfo
	// sess 在建立完成后才赋值，读写都需持有 App.mu。
	sess    terminalSession
	host    domain.Host
	release func()
	// releaseOnce 保证连接引用只归还一次：会话可能在注册完成前就退出，
	// 此时退出回调与 OpenSession 的失败分支都会尝试归还。
	releaseOnce sync.Once
}

func (e *sessionEntry) releaseRef() {
	e.releaseOnce.Do(func() {
		if e.release != nil {
			e.release()
		}
	})
}

type pooledClient struct {
	client *sshx.Client
	refs   int
}

type transferEntry struct {
	task   domain.TransferTask
	cancel chan struct{}
}

// New 装配业务内核。dir 为空时使用默认数据目录。
func New(opts Options) (*App, error) {
	paths, err := store.ResolvePaths(opts.DataDir)
	if err != nil {
		return nil, err
	}
	cred, err := credential.New(paths.Dir)
	if err != nil {
		return nil, err
	}
	a := &App{
		paths:     paths,
		prefs:     store.NewPreferencesStore(paths.Config),
		hosts:     store.NewHostStore(paths.Hosts),
		groups:    store.NewGroupStore(paths.Groups),
		keys:      store.NewKeyStore(paths.Keys),
		favs:      store.NewFavoritesStore(paths.Favorites),
		hist:      store.NewHistoryStore(paths.History),
		known:     store.NewKnownHostsStore(paths.KnownHosts),
		cred:      cred,
		syncState: store.NewSyncStateStore(paths.SyncStatePath(), paths.SyncBasePath()),
		sessions:  make(map[string]*sessionEntry),
		clients:   make(map[string]*pooledClient),
		transfers: make(map[string]*transferEntry),
		version:   opts.Version,
	}
	a.sync = newSyncManager(a)
	a.verifier = sshx.NewHostKeyVerifier(domain.HostKeyTOFU, a.known, a.onHostKeyEvent)
	if prefs, err := a.prefs.Load(); err == nil {
		a.verifier.SetPolicy(prefs.HostKeyPolicy)
	}
	return a, nil
}

// SetEmitter 注入事件发射器（GUI 入口在创建窗口后调用）。
func (a *App) SetEmitter(e Emitter) {
	a.mu.Lock()
	a.emitter = e
	a.mu.Unlock()
}

// DataDir 返回数据目录。
func (a *App) DataDir() string { return a.paths.Dir }

// CipherName 返回凭证加密实现名，界面上展示以说明安全级别。
func (a *App) CipherName() string { return a.cred.Name() }

func (a *App) emit(name string, data ...any) {
	a.mu.Lock()
	e := a.emitter
	a.mu.Unlock()
	if e != nil {
		e.Emit(name, data...)
	}
}

func (a *App) notify(level, message string) {
	a.emit(EventNotify, map[string]string{"level": level, "message": message})
}

func (a *App) onHostKeyEvent(ev sshx.HostKeyEvent) {
	a.emit(EventHostKey, ev)
	if ev.Changed {
		a.notify("error", fmt.Sprintf("主机 %s 指纹发生变化，连接已被拒绝", ev.Address))
	}
}

// Close 释放全部会话与连接。
func (a *App) Close() {
	if a.sync != nil {
		a.sync.Stop()
	}
	a.mu.Lock()
	sessions := make([]*sessionEntry, 0, len(a.sessions))
	for _, s := range a.sessions {
		sessions = append(sessions, s)
	}
	a.sessions = make(map[string]*sessionEntry)
	clients := make([]*pooledClient, 0, len(a.clients))
	for _, c := range a.clients {
		clients = append(clients, c)
	}
	a.clients = make(map[string]*pooledClient)
	a.mu.Unlock()

	for _, s := range sessions {
		if s.sess != nil {
			_ = s.sess.Close()
		}
		s.releaseRef()
	}
	for _, c := range clients {
		_ = c.client.Close()
	}
}

// newID 生成短标识（带前缀便于日志排查）。
func newID(prefix string) string {
	return prefix + "_" + uuid.NewString()[:8]
}

// b64 把终端字节流编码为 base64。终端输出可能是任意字节（含非 UTF-8 与
// 跨块的多字节序列），走 base64 可以保证 JSON 传输不损坏数据。
func b64(data []byte) string {
	return base64.StdEncoding.EncodeToString(data)
}

// platform 返回运行平台标识。
func platform() string {
	return runtime.GOOS + "/" + runtime.GOARCH
}

// now 统一时间源，便于测试替换。
var now = time.Now
