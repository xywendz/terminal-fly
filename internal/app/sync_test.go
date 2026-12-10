package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xywendz/terminal-fly/internal/domain"
	gh "github.com/xywendz/terminal-fly/internal/platform/github"
)

type syncTestEmitter struct{}

func (syncTestEmitter) Emit(string, ...any) {}

func newSyncTestApp(t *testing.T, dir string) *App {
	t.Helper()
	core, err := New(Options{DataDir: dir, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	core.SetEmitter(syncTestEmitter{})
	if err := core.cred.Put(oauthTokenKey, "tok"); err != nil {
		t.Fatal(err)
	}
	return core
}

func newGistServer(t *testing.T) (*httptest.Server, func() string) {
	t.Helper()
	var mu sync.Mutex
	content := ""
	etag := `"v0"`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Header.Get("Authorization") != "Bearer tok":
			w.WriteHeader(http.StatusUnauthorized)
		case r.Method == http.MethodGet && r.URL.RawQuery == "per_page=100":
			_, _ = io.WriteString(w, `[]`)
		case r.Method == http.MethodGet:
			w.Header().Set("ETag", etag)
			doc := map[string]any{
				"id": "g1",
				"files": map[string]any{
					gh.SyncFileName: map[string]string{"content": content},
				},
			}
			_ = json.NewEncoder(w).Encode(doc)
		case r.Method == http.MethodPatch:
			for _, header := range []string{"If-Match", "If-None-Match", "If-Modified-Since", "If-Unmodified-Since", "If-Range"} {
				if value := r.Header.Get(header); value != "" {
					t.Errorf("PATCH 不应携带条件头 %s: %s", header, value)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
			}
			var body struct {
				Files map[string]struct {
					Content string `json:"content"`
				} `json:"files"`
			}
			b, _ := io.ReadAll(r.Body)
			if err := json.Unmarshal(b, &body); err != nil {
				t.Errorf("解析 PATCH 失败: %v", err)
			}
			content = body.Files[gh.SyncFileName].Content
			etag = `"v` + etag[2:len(etag)-1] + `x"`
			w.Header().Set("ETag", etag)
			_, _ = io.WriteString(w, `{"id":"g1"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, func() string {
		mu.Lock()
		defer mu.Unlock()
		return content
	}
}

func saveSyncHost(t *testing.T, core *App, name, address string) {
	t.Helper()
	_, err := core.SaveHost(HostInput{Host: HostDraft{
		Name:       name,
		Address:    address,
		Username:   "root",
		AuthMethod: domain.AuthPassword,
	}})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSyncManagerTwoDevicesMerge(t *testing.T) {
	srv, remoteContent := newGistServer(t)

	first := newSyncTestApp(t, t.TempDir())
	first.sync.state.GistID = "g1"
	first.sync.gists = &gh.GistClient{BaseURL: srv.URL}
	saveSyncHost(t, first, "alpha", "10.0.0.1")

	if err := first.sync.tick(context.Background()); err != nil {
		t.Fatalf("首次同步失败: %v", err)
	}
	if !strings.Contains(remoteContent(), "alpha") {
		t.Fatalf("首次同步未上传主机: %s", remoteContent())
	}
	if first.SyncStatus().LastSuccessAt.IsZero() {
		t.Fatal("同步成功后应记录时间")
	}

	second := newSyncTestApp(t, t.TempDir())
	second.sync.state.GistID = "g1"
	second.sync.gists = &gh.GistClient{BaseURL: srv.URL}
	saveSyncHost(t, second, "beta", "10.0.0.2")
	if err := second.sync.tick(context.Background()); err != nil {
		t.Fatalf("第二台设备同步失败: %v", err)
	}
	content := remoteContent()
	if !strings.Contains(content, "alpha") || !strings.Contains(content, "beta") {
		t.Fatalf("双端新增应合并: %s", content)
	}
	hosts, err := second.ListHosts()
	if err != nil || len(hosts) != 2 {
		t.Fatalf("第二台设备应看到两台主机: %+v %v", hosts, err)
	}

	// 第一台设备随后同步，应把远端变化拉回本地。
	if err := first.sync.tick(context.Background()); err != nil {
		t.Fatalf("拉取远端失败: %v", err)
	}
	hosts, err = first.ListHosts()
	if err != nil || len(hosts) != 2 {
		t.Fatalf("第一台设备应看到合并后的主机: %+v %v", hosts, err)
	}

	// 没有变化时再次同步不应报错，也不应产生新的远端写入。
	before := remoteContent()
	if err := first.sync.tick(context.Background()); err != nil {
		t.Fatalf("空闲同步失败: %v", err)
	}
	if remoteContent() != before {
		t.Fatal("无变化时的同步不应重写远端")
	}
}

func TestSyncEventJSONFieldsDoNotCollide(t *testing.T) {
	event := SyncEvent{
		SyncStatus:   SyncStatus{LoggedIn: true, Login: "octocat"},
		LoginSession: &LoginSession{UserCode: "ABCD1234", Status: "pending"},
	}
	b, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got["login"] != "octocat" {
		t.Fatalf("login 字段应是 GitHub 用户名: %s", b)
	}
	session, ok := got["login_session"].(map[string]any)
	if !ok || session["user_code"] != "ABCD1234" {
		t.Fatalf("login_session 字段应保留设备码信息: %s", b)
	}
}

func TestSyncManagerLogoutClearsState(t *testing.T) {
	core := newSyncTestApp(t, t.TempDir())
	core.sync.state.GistID = "g1"
	core.sync.state.LastSuccessAt = now()
	if err := core.SyncLogout(); err != nil {
		t.Fatal(err)
	}
	status := core.SyncStatus()
	if status.LoggedIn || status.GistID != "" || !status.LastSuccessAt.IsZero() {
		t.Fatalf("退出登录后状态应清空: %+v", status)
	}
	if core.sync.hasToken() {
		t.Fatal("退出登录应删除本地 token")
	}
}

// GitHub 配额用尽时，同步应停止发请求、记录恢复时间，并给出可读提示。
func TestSyncRateLimitBackoff(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-RateLimit-Limit", "5000")
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(now().Add(20*time.Minute).Unix(), 10))
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"message":"API rate limit exceeded for user ID 3920956.",`+
			`"documentation_url":"https://docs.github.com/rest/using-the-rest-api/rate-limits"}`)
	}))
	defer srv.Close()

	core := newSyncTestApp(t, t.TempDir())
	core.sync.state.GistID = "g1"
	core.sync.gists = &gh.GistClient{BaseURL: srv.URL}

	err := core.sync.SyncNow()
	if err == nil || !strings.Contains(err.Error(), "速率限制") {
		t.Fatalf("限流应返回可读错误: %v", err)
	}
	if strings.Contains(err.Error(), "documentation_url") || strings.Contains(err.Error(), "{") {
		t.Fatalf("错误不应包含原始 JSON: %v", err)
	}
	status := core.SyncStatus()
	if status.RateLimitedUntil.IsZero() || !status.RateLimitedUntil.After(now()) {
		t.Fatalf("应记录限流恢复时间: %+v", status)
	}
	if status.State != "error" || !strings.Contains(status.LastError, "速率限制") {
		t.Fatalf("状态应反映限流: %+v", status)
	}
	if core.sync.state.FailedCount != 0 {
		t.Fatalf("限流不应计入失败次数: %d", core.sync.state.FailedCount)
	}

	// 窗口内再次触发：不发起任何请求，只返回恢复时间提示。
	before := requests.Load()
	if err := core.sync.SyncNow(); err == nil || !strings.Contains(err.Error(), "自动恢复") {
		t.Fatalf("限流窗口内应直接返回提示: %v", err)
	}
	if err := core.sync.tick(context.Background()); err == nil {
		t.Fatal("后台触发也应被限流窗口拦住")
	}
	if requests.Load() != before {
		t.Fatalf("限流窗口内不应发起请求: %d -> %d", before, requests.Load())
	}

	// 恢复时间过后重新尝试。
	core.sync.mu.Lock()
	core.sync.state.RateLimitedUntil = now().Add(-time.Second)
	core.sync.mu.Unlock()
	if err := core.sync.SyncNow(); err == nil {
		t.Fatal("恢复后仍应返回限流错误（服务端依旧 403）")
	}
	if requests.Load() == before {
		t.Fatal("恢复后应重新发起请求")
	}
}

// 空闲检查使用条件请求：远端未变时 304 不计入配额，也不会重复写入。
func TestSyncIdleUsesConditionalGet(t *testing.T) {
	var mu sync.Mutex
	etag := `"v1"`
	content := ""
	notModified, patches := 0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodGet:
			if match := r.Header.Get("If-None-Match"); match != "" && match == etag {
				notModified++
				w.Header().Set("ETag", etag)
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", etag)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":    "g1",
				"files": map[string]any{gh.SyncFileName: map[string]string{"content": content}},
			})
		case http.MethodPatch:
			patches++
			var body struct {
				Files map[string]struct {
					Content string `json:"content"`
				} `json:"files"`
			}
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &body)
			content = body.Files[gh.SyncFileName].Content
			etag = `"v` + strconv.Itoa(patches+1) + `"`
			w.Header().Set("ETag", etag)
			_, _ = io.WriteString(w, `{"id":"g1"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	core := newSyncTestApp(t, t.TempDir())
	core.sync.state.GistID = "g1"
	core.sync.gists = &gh.GistClient{BaseURL: srv.URL}
	saveSyncHost(t, core, "alpha", "10.0.0.1")

	if err := core.sync.tick(context.Background()); err != nil {
		t.Fatalf("首次同步失败: %v", err)
	}
	mu.Lock()
	if patches != 1 {
		mu.Unlock()
		t.Fatalf("首次同步应写入远端: patches=%d", patches)
	}
	mu.Unlock()

	// 本地与远端都没有变化：条件请求命中 304 后直接返回，不再 PATCH。
	if err := core.sync.tick(context.Background()); err != nil {
		t.Fatalf("空闲同步失败: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if notModified < 2 {
		t.Fatalf("空闲检查应使用条件请求: notModified=%d", notModified)
	}
	if patches != 1 {
		t.Fatalf("304 之后不应重写远端: patches=%d", patches)
	}
}

// pendingSync 取出一次已排队的同步触发；返回 false 表示没有待处理请求。
func pendingSync(m *SyncManager) bool {
	select {
	case <-m.trigger:
		return true
	default:
		return false
	}
}

// 只有同步数据（主机/分组/收藏/密钥/删除标记）变化才触发同步，改本机偏好不算。
func TestSyncLocalChangeTriggersSync(t *testing.T) {
	core := newSyncTestApp(t, t.TempDir())
	m := core.sync
	m.rememberFingerprint()

	// 偏好设置属于本机数据，不该白跑一次网络请求。
	if _, err := core.SavePreferences(domain.Preferences{Scrollback: 3000, Theme: "light"}); err != nil {
		t.Fatalf("保存偏好失败: %v", err)
	}
	if pendingSync(m) {
		t.Fatal("只改偏好不应触发同步")
	}

	// 新增主机属于同步数据，应立即排队一次同步。
	saveSyncHost(t, core, "alpha", "10.0.0.1")
	if !pendingSync(m) {
		t.Fatal("新增主机应触发同步")
	}

	// 重复保存同样的数据不应再触发：指纹一致说明同步数据没变。
	m.NotifyDataSaved()
	if pendingSync(m) {
		t.Fatal("同步数据未变化时不应重复触发")
	}
}

// 删除主机应留下墓碑，否则其他设备下次同步会把已删主机重新合并回来。
func TestSyncDeletionRecordsTombstone(t *testing.T) {
	core := newSyncTestApp(t, t.TempDir())
	saveSyncHost(t, core, "alpha", "10.0.0.1")
	hosts, err := core.ListHosts()
	if err != nil || len(hosts) != 1 {
		t.Fatalf("准备主机失败: %+v %v", hosts, err)
	}
	if err := core.DeleteHost(hosts[0].ID); err != nil {
		t.Fatal(err)
	}
	p, err := core.sync.snapshot()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tb := range p.Tombstones {
		if tb.Kind == domain.SyncTombHost && tb.ID == hosts[0].ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("删除主机后应留下墓碑: %+v", p.Tombstones)
	}
}

// 打开软件时向服务端检查一次，之后不再定时轮询；本地改动才会再同步。
func TestSyncStartupChecksOnceThenWaitsForLocalChange(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodGet:
			w.Header().Set("ETag", `"v1"`)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":    "g1",
				"files": map[string]any{gh.SyncFileName: map[string]string{"content": ""}},
			})
		case http.MethodPatch:
			w.Header().Set("ETag", `"v2"`)
			_, _ = io.WriteString(w, `{"id":"g1"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	prevDelay := syncInitialDelay
	syncInitialDelay = 20 * time.Millisecond
	defer func() { syncInitialDelay = prevDelay }()

	core := newSyncTestApp(t, t.TempDir())
	core.sync.state.GistID = "g1"
	core.sync.gists = &gh.GistClient{BaseURL: srv.URL}
	core.StartSync(context.Background())
	defer core.Close()

	waitFor(t, func() bool { return !core.SyncStatus().LastSuccessAt.IsZero() })
	firstSuccess := core.SyncStatus().LastSuccessAt

	// 空等一段时间：没有定时轮询，也不该因为「远端数据落盘」触发新的同步。
	requests.Store(0)
	time.Sleep(150 * time.Millisecond)
	if got := requests.Load(); got != 0 {
		t.Fatalf("空闲时不应发起请求: %d", got)
	}

	// 本地改动后由后台 goroutine 自动同步，无需前端触发。等到这次同步
	// 真正完成再返回，避免关闭时仍在写文件、和临时目录清理竞争。
	saveSyncHost(t, core, "beta", "10.0.0.2")
	waitFor(t, func() bool {
		return requests.Load() > 0 && core.SyncStatus().LastSuccessAt.After(firstSuccess)
	})
}

// waitFor 轮询等待条件成立，超时即判定失败。
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := now().Add(3 * time.Second)
	for now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("等待条件超时")
}
