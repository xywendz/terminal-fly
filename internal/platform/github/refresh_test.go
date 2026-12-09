package github

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRefreshTokenAndBadRefreshToken(t *testing.T) {
	var lastForm string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		lastForm = string(b)
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(lastForm, "bad_rt") {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":"bad_refresh_token","error_description":"Refresh token is invalid"}`)
			return
		}
		_, _ = io.WriteString(w, `{"access_token":"tok_2","refresh_token":"rt_2","expires_in":28800,"refresh_token_expires_in":15897600}`)
	}))
	defer srv.Close()

	client := &OAuthClient{ClientID: "cid", TokenURL: srv.URL}
	tokens, err := client.Refresh(context.Background(), "rt_1")
	if err != nil {
		t.Fatalf("刷新失败: %v", err)
	}
	if tokens.AccessToken != "tok_2" || tokens.RefreshToken != "rt_2" || tokens.ExpiresIn != 28800 {
		t.Fatalf("刷新响应解析异常: %+v", tokens)
	}
	for _, want := range []string{"grant_type=refresh_token", "refresh_token=rt_1", "client_id=cid"} {
		if !strings.Contains(lastForm, want) {
			t.Fatalf("刷新请求缺少 %s: %s", want, lastForm)
		}
	}
	if strings.Contains(lastForm, "client_secret") {
		t.Fatalf("设备码流程不应携带 client_secret: %s", lastForm)
	}
	if _, err := client.Refresh(context.Background(), "bad_rt"); !errors.Is(err, ErrBadRefreshToken) {
		t.Fatalf("bad_refresh_token 应返回哨兵错误，得到 %v", err)
	}
}

func TestGistClientRetriesOnceAfterUnauthorized(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok_2" {
			calls++
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"message":"Bad credentials"}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"v1"`)
		_, _ = io.WriteString(w, `{"id":"g1","files":{"terminal-fly-sync.json":{"content":"{}"}}}`)
	}))
	defer srv.Close()

	refreshed := 0
	client := &GistClient{
		BaseURL: srv.URL,
		RefreshToken: func(context.Context) (string, error) {
			refreshed++
			return "tok_2", nil
		},
	}
	gist, err := client.Get(context.Background(), "tok_1", "g1")
	if err != nil {
		t.Fatalf("401 后重试失败: %v", err)
	}
	if gist.ETag != `"v1"` || calls != 1 || refreshed != 1 {
		t.Fatalf("重试次数异常: calls=%d refreshed=%d etag=%q", calls, refreshed, gist.ETag)
	}
}
