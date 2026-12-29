package app

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	gh "github.com/xywendz/terminal-fly/internal/platform/github"
)

type refreshTestServers struct {
	gist      *httptest.Server
	oauth     *httptest.Server
	refreshed *int
}

func newRefreshTestServers(t *testing.T, tokenReply string) *refreshTestServers {
	t.Helper()
	refreshed := 0
	oauthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if string(b) == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		refreshed++
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, tokenReply)
	}))
	t.Cleanup(oauthSrv.Close)

	gistSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok_2" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"message":"Bad credentials","status":"401"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"v1"`)
		switch {
		case r.Method == http.MethodPatch:
			_, _ = io.WriteString(w, `{"id":"g1","etag":"v1"}`)
		case r.URL.RawQuery == "per_page=100":
			_, _ = io.WriteString(w, `[]`)
		default:
			_, _ = io.WriteString(w, `{"id":"g1","files":{"terminal-fly-sync.json":{"content":"{\"schema\":1}"}}}`)
		}
	}))
	t.Cleanup(gistSrv.Close)
	return &refreshTestServers{gist: gistSrv, oauth: oauthSrv, refreshed: &refreshed}
}

func setupRefreshApp(t *testing.T, servers *refreshTestServers, expiry time.Time) *App {
	t.Helper()
	a := newSyncTestApp(t, t.TempDir())
	a.sync.state.GistID = "g1"
	a.sync.oauth = &gh.OAuthClient{TokenURL: servers.oauth.URL + "/token"}
	a.sync.gists = &gh.GistClient{BaseURL: servers.gist.URL}
	// 新建的 GistClient 丢了构造器里装的刷新钩子，这里重新接上。
	a.sync.gists.RefreshToken = func(ctx context.Context) (string, error) {
		return a.sync.refreshAccessToken(ctx)
	}
	if err := a.cred.Put(oauthTokenKey, "tok_1"); err != nil {
		t.Fatal(err)
	}
	if err := a.cred.Put(oauthRefreshTokenKey, "rt_1"); err != nil {
		t.Fatal(err)
	}
	if !expiry.IsZero() {
		if err := a.cred.Put(oauthTokenExpiresKey, expiry.Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}
	}
	saveSyncHost(t, a, "alpha", "10.0.0.1")
	return a
}

func TestLoginPollIsIdempotentAfterSuccess(t *testing.T) {
	// newSyncTestApp 已保存 token 且没有进行中的授权，模拟"完成授权的那次轮询响应丢失"。
	a := newSyncTestApp(t, t.TempDir())
	session, err := a.SyncLoginPoll()
	if err != nil || session.Status != "success" {
		t.Fatalf("已登录时轮询应幂等返回 success: %+v %v", session, err)
	}

	// 完全未登录、也没有进行中的授权时才报 not_found。
	clean := newTestApp(t)
	if _, err := clean.SyncLoginPoll(); err == nil {
		t.Fatal("未登录且无授权流程时应返回错误")
	}
}

func TestSyncRefreshesTokenBeforeExpiry(t *testing.T) {
	s := newRefreshTestServers(t, `{"access_token":"tok_2","refresh_token":"rt_2","expires_in":28800}`)
	a := setupRefreshApp(t, s, now().Add(-time.Minute))

	if err := a.sync.tick(context.Background()); err != nil {
		t.Fatalf("到期前刷新后同步失败: %v", err)
	}
	if token, _ := a.cred.Get(oauthTokenKey); token != "tok_2" {
		t.Fatalf("access token 未轮换: %q", token)
	}
	if refresh, _ := a.cred.Get(oauthRefreshTokenKey); refresh != "rt_2" {
		t.Fatalf("refresh token 未轮换: %q", refresh)
	}
	if *s.refreshed != 1 {
		t.Fatalf("应主动刷新一次，实际 %d 次", *s.refreshed)
	}
	if a.SyncStatus().LastSuccessAt.IsZero() {
		t.Fatal("刷新后应完成同步")
	}
}

func TestSyncRefreshesTokenAfterUnauthorized(t *testing.T) {
	s := newRefreshTestServers(t, `{"access_token":"tok_2","refresh_token":"rt_2","expires_in":28800}`)
	a := setupRefreshApp(t, s, time.Time{})

	if err := a.sync.tick(context.Background()); err != nil {
		t.Fatalf("401 后刷新重试失败: %v", err)
	}
	if *s.refreshed != 1 {
		t.Fatalf("401 后应刷新一次，实际 %d 次", *s.refreshed)
	}
	if token, _ := a.cred.Get(oauthTokenKey); token != "tok_2" {
		t.Fatalf("access token 未轮换: %q", token)
	}
	if a.SyncStatus().LastSuccessAt.IsZero() {
		t.Fatal("刷新重试后应完成同步")
	}
}

func TestSyncWithLegacyTokenClearsAuthOnUnauthorized(t *testing.T) {
	s := newRefreshTestServers(t, `{"access_token":"tok_2"}`)
	a := setupRefreshApp(t, s, time.Time{})
	// 老版本客户端只保存了 access token，没有 refresh token。
	if err := a.cred.Delete(oauthRefreshTokenKey); err != nil {
		t.Fatal(err)
	}

	err := a.sync.tick(context.Background())
	if err == nil || !strings.Contains(err.Error(), "请重新登录") {
		t.Fatalf("应给出可操作的重新登录提示: %v", err)
	}
	if a.SyncStatus().LoggedIn {
		t.Fatal("无 refresh token 且 401 后应回到未登录状态")
	}
}

func TestSyncClearsAuthWhenRefreshTokenInvalid(t *testing.T) {
	s := newRefreshTestServers(t, `{"error":"bad_refresh_token","error_description":"invalid"}`)
	a := setupRefreshApp(t, s, time.Time{})

	if err := a.sync.tick(context.Background()); err == nil {
		t.Fatal("refresh token 失效时应返回错误")
	}
	if a.SyncStatus().LoggedIn {
		t.Fatal("refresh token 失效后应回到未登录状态")
	}
	if _, err := a.cred.Get(oauthTokenKey); err == nil {
		t.Fatal("失效的 access token 应被清除")
	}
}
