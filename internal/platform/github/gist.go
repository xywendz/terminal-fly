package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	// SyncFileName 是私有 Gist 中保存同步载荷的文件名。
	SyncFileName = "terminal-fly-sync.json"
	// GistDescription 含固定标记，便于在多台设备间自动发现同一个 Gist。
	GistDescription = "terminal-fly sync data (v1) - do not edit manually"
	// gistMarker 用于从账号 Gist 列表中识别本项目创建的文件。
	gistMarker = "terminal-fly sync data (v1)"

	GistsEndpoint = "https://api.github.com/gists"
)

// ErrGistConflict 表示写入前校验失败：远端在读取后被其他设备改动。
var ErrGistConflict = errors.New("gist 版本冲突")

// ErrUnauthorized 表示 token 无效或已过期（HTTP 401 Bad credentials）。
var ErrUnauthorized = errors.New("GitHub 授权已过期或无效")

// Gist 是同步所需的最小信息。
type Gist struct {
	ID      string
	ETag    string
	Content string
}

// GistClient 封装 Gist 的发现、读取、创建与乐观并发更新。
type GistClient struct {
	HTTP    *http.Client
	BaseURL string
	// RefreshToken 在请求返回 401 时调用，应保存并返回新的 access token。
	// 为 nil 时不重试，直接把 ErrUnauthorized 交给上层。
	RefreshToken func(context.Context) (string, error)
}

func (c *GistClient) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 20 * time.Second}
}

func (c *GistClient) endpoint(path string) string {
	base := strings.TrimSpace(c.BaseURL)
	if base == "" {
		base = GistsEndpoint
	}
	return strings.TrimRight(base, "/") + path
}

// Discover 在用户 Gist 列表里查找本项目创建的 Gist（按 description 标记）。
// 多设备登录同一账号时可自动找到同一个 Gist，无需手工复制 ID。
func (c *GistClient) Discover(ctx context.Context, token string) (string, error) {
	resp, err := c.do(ctx, http.MethodGet, "?per_page=100", token, nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", c.statusError(resp)
	}
	var list []struct {
		ID          string `json:"id"`
		Description string `json:"description"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&list); err != nil {
		return "", fmt.Errorf("解析 Gist 列表失败: %w", err)
	}
	var found []string
	for _, g := range list {
		if strings.Contains(g.Description, gistMarker) && g.ID != "" {
			found = append(found, g.ID)
		}
	}
	if len(found) == 0 {
		return "", nil
	}
	if len(found) > 1 {
		return "", fmt.Errorf("发现 %d 个同步 Gist，请在设置页手动指定 Gist ID", len(found))
	}
	return found[0], nil
}

// Get 读取指定 Gist 中的同步文件，同时返回 ETag 供写入前并发校验使用。
func (c *GistClient) Get(ctx context.Context, token, id string) (Gist, error) {
	resp, err := c.do(ctx, http.MethodGet, "/"+id, token, nil)
	if err != nil {
		return Gist{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return Gist{}, fmt.Errorf("Gist %s 不存在或无权访问", id)
	}
	if resp.StatusCode != http.StatusOK {
		return Gist{}, c.statusError(resp)
	}
	var doc struct {
		ID    string `json:"id"`
		Files map[string]struct {
			Content string `json:"content"`
		} `json:"files"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&doc); err != nil {
		return Gist{}, fmt.Errorf("解析 Gist 失败: %w", err)
	}
	file, ok := doc.Files[SyncFileName]
	if !ok {
		return Gist{}, fmt.Errorf("Gist %s 中没有 %s", id, SyncFileName)
	}
	return Gist{ID: id, ETag: resp.Header.Get("ETag"), Content: file.Content}, nil
}

// Create 创建一个私有 Gist 并写入初始载荷。
func (c *GistClient) Create(ctx context.Context, token, content string) (Gist, error) {
	body := map[string]any{
		"description": GistDescription,
		"public":      false,
		"files": map[string]any{
			SyncFileName: map[string]string{"content": content},
		},
	}
	resp, err := c.do(ctx, http.MethodPost, "", token, body)
	if err != nil {
		return Gist{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return Gist{}, c.statusError(resp)
	}
	var doc struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&doc); err != nil {
		return Gist{}, fmt.Errorf("解析创建结果失败: %w", err)
	}
	if doc.ID == "" {
		return Gist{}, errors.New("GitHub 未返回 Gist ID")
	}
	return Gist{ID: doc.ID, ETag: resp.Header.Get("ETag"), Content: content}, nil
}

// Update 在写入前重新读取 Gist 校验 ETag，然后用普通 PATCH 更新。
//
// GitHub 的 Gist PATCH 接口不支持 If-Match 等条件请求头，直接携带会返回
// 400 "Conditional request headers are not allowed in unsafe requests"。
// 这里改为读后校验：如果 ETag 已变化，说明另一台设备刚写过，交回上层重新合并。
// 校验与 PATCH 之间仍有极小竞态窗口，但不会让 GitHub 直接拒绝请求。
func (c *GistClient) Update(ctx context.Context, token, id, expectedETag, content string) (Gist, error) {
	if expectedETag != "" {
		current, err := c.Get(ctx, token, id)
		if err != nil {
			return Gist{}, err
		}
		if current.ETag != "" && current.ETag != expectedETag {
			return Gist{}, ErrGistConflict
		}
	}

	body := map[string]any{
		"description": GistDescription,
		"files": map[string]any{
			SyncFileName: map[string]string{"content": content},
		},
	}
	resp, err := c.do(ctx, http.MethodPatch, "/"+id, token, body)
	if err != nil {
		return Gist{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusPreconditionFailed || resp.StatusCode == http.StatusConflict {
		return Gist{}, ErrGistConflict
	}
	if resp.StatusCode != http.StatusOK {
		return Gist{}, c.statusError(resp)
	}

	etag := resp.Header.Get("ETag")
	if etag == "" {
		// Some GitHub-compatible endpoints omit ETag on PATCH. Read it back so
		// the next sync can still detect remote changes reliably.
		if latest, getErr := c.Get(ctx, token, id); getErr == nil {
			etag = latest.ETag
		}
	}
	return Gist{ID: id, ETag: etag, Content: content}, nil
}

func setAuthHeaders(req *http.Request, token string) {
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
}

func (c *GistClient) do(ctx context.Context, method, path, token string, body any) (*http.Response, error) {
	buildRequest := func(tok string) (*http.Request, error) {
		var reader io.Reader
		if body != nil {
			b, err := json.Marshal(body)
			if err != nil {
				return nil, err
			}
			reader = bytes.NewReader(b)
		}
		req, err := http.NewRequestWithContext(ctx, method, c.endpoint(path), reader)
		if err != nil {
			return nil, err
		}
		setAuthHeaders(req, tok)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		// Never send conditional headers on PATCH/POST: GitHub rejects them
		// with HTTP 400 unless the endpoint explicitly supports them.
		return req, nil
	}

	req, err := buildRequest(token)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized && c.RefreshToken != nil {
		refreshed, refreshErr := c.RefreshToken(ctx)
		if refreshErr == nil && strings.TrimSpace(refreshed) != "" && refreshed != token {
			_ = resp.Body.Close()
			retryReq, buildErr := buildRequest(refreshed)
			if buildErr != nil {
				return nil, buildErr
			}
			resp, err = c.httpClient().Do(retryReq)
			if err != nil {
				return nil, err
			}
		}
	}
	return resp, nil
}

func (c *GistClient) statusError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	detail := strings.TrimSpace(string(body))
	if resp.StatusCode == http.StatusUnauthorized {
		return fmt.Errorf("%w: HTTP %d: %s", ErrUnauthorized, resp.StatusCode, detail)
	}
	return fmt.Errorf("GitHub Gist 请求失败: HTTP %d: %s", resp.StatusCode, detail)
}
