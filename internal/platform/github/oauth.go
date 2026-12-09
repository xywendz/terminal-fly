// Package github 只封装本项目需要的 GitHub HTTP API：设备码授权与私有 Gist。
//
// 这里不引入 oauth2 依赖：GitHub 的设备码流程用标准库即可完成，
// 也能把 pending / slow_down / expired / access_denied 这些状态原样交给上层。
package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	// DeviceCodeEndpoint 与 TokenEndpoint 使用 GitHub 官方 OAuth 地址。
	DeviceCodeEndpoint = "https://github.com/login/device/code"
	TokenEndpoint      = "https://github.com/login/oauth/access_token"
	UserEndpoint       = "https://api.github.com/user"

	// Scope 只申请 Gist 读写权限。注意 GitHub 的 gist scope 覆盖账号下所有 Gist，
	// 这一点必须在登录界面明示。
	Scope = "gist"

	// ClientIDEnv 允许开发/自构建/企业分叉时覆盖 Client ID；无需 Client Secret。
	ClientIDEnv = "TERMINAL_FLY_GITHUB_CLIENT_ID"

	// BundledClientID 是随二进制分发的 OAuth App Client ID。
	//
	// Client ID 按 OAuth 设计属于公开值，可以直接固定在源码里；Client Secret
	// 绝不能写入仓库。官方构建把 Client ID 填在这里即可，用户无需配置环境变量。
	// 留空时仍需通过 ClientIDEnv 或 -ldflags 注入。
	BundledClientID = "Ov23lifLXANXSjWiQiH1"
)

// ClientID 可由构建脚本通过 -ldflags 注入，默认取 BundledClientID；
// 运行时环境变量 ClientIDEnv 的优先级更高。
var ClientID = BundledClientID

// ClientIDValue 返回当前生效的 Client ID。
func ClientIDValue() string {
	if v := strings.TrimSpace(os.Getenv(ClientIDEnv)); v != "" {
		return v
	}
	return strings.TrimSpace(ClientID)
}

// 设备码轮询的几种非成功状态，上层据此决定等待、重试或终止。
var (
	ErrAuthorizationPending = errors.New("authorization_pending")
	ErrSlowDown             = errors.New("slow_down")
	ErrExpiredToken         = errors.New("expired_token")
	ErrAccessDenied         = errors.New("access_denied")
	ErrBadRefreshToken      = errors.New("bad_refresh_token")
)

// TokenError 是 token 端点返回的结构化错误（HTTP 状态与 error 字段）。
type TokenError struct {
	Code        string
	Description string
	Status      int
}

func (e *TokenError) Error() string {
	if e.Description != "" {
		return fmt.Sprintf("GitHub token 请求失败: %s (%s)", e.Description, e.Code)
	}
	return fmt.Sprintf("GitHub token 请求失败: %s", e.Code)
}

// DeviceAuth 是设备码授权的起始信息，展示给用户完成浏览器验证。
type DeviceAuth struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

// TokenResponse 是 token 端点的完整响应。开启"用户 access token 过期"后，
// GitHub 会额外返回 refresh_token 与两个有效期字段（单位：秒）。
type TokenResponse struct {
	AccessToken           string `json:"access_token"`
	TokenType             string `json:"token_type"`
	Scope                 string `json:"scope"`
	RefreshToken          string `json:"refresh_token"`
	ExpiresIn             int    `json:"expires_in"`
	RefreshTokenExpiresIn int    `json:"refresh_token_expires_in"`
}

// OAuthClient 实现 GitHub 设备码流程。
type OAuthClient struct {
	HTTP          *http.Client
	DeviceCodeURL string
	TokenURL      string
	UserURL       string
	ClientID      string
}

func (c *OAuthClient) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 15 * time.Second}
}

func (c *OAuthClient) clientID() string {
	if v := strings.TrimSpace(c.ClientID); v != "" {
		return v
	}
	return ClientIDValue()
}

// StartDeviceFlow 申请 device code 与用户验证码。
func (c *OAuthClient) StartDeviceFlow(ctx context.Context) (DeviceAuth, error) {
	id := c.clientID()
	if id == "" {
		return DeviceAuth{}, errors.New("未配置 GitHub OAuth Client ID：请在源码中设置 BundledClientID，或设置 " + ClientIDEnv)
	}
	form := url.Values{"client_id": {id}, "scope": {Scope}}
	var auth DeviceAuth
	if err := c.postForm(ctx, c.endpoint(c.DeviceCodeURL, DeviceCodeEndpoint), form, &auth); err != nil {
		return DeviceAuth{}, err
	}
	if auth.DeviceCode == "" || auth.UserCode == "" || auth.VerificationURI == "" {
		return DeviceAuth{}, errors.New("GitHub 返回的设备码信息不完整")
	}
	if auth.Interval <= 0 {
		auth.Interval = 5
	}
	if auth.ExpiresIn <= 0 {
		auth.ExpiresIn = 900
	}
	return auth, nil
}

// Exchange 用 device code 换取 access token（只取 token 本体，便于兼容旧调用）。
func (c *OAuthClient) Exchange(ctx context.Context, deviceCode string) (string, error) {
	tokens, err := c.ExchangeToken(ctx, deviceCode)
	if err != nil {
		return "", err
	}
	return tokens.AccessToken, nil
}

// ExchangeToken 用 device code 换取完整 token 响应，包含 refresh_token 与有效期。
// pending / slow_down 通过哨兵错误表达；expired / denied 直接终止流程。
func (c *OAuthClient) ExchangeToken(ctx context.Context, deviceCode string) (TokenResponse, error) {
	form := url.Values{
		"client_id":   {c.clientID()},
		"device_code": {deviceCode},
		"grant_type":  {"urn:ietf:params:oauth:grant-type:device_code"},
	}
	var reply struct {
		TokenResponse
		Error     string `json:"error"`
		ErrorDesc string `json:"error_description"`
	}
	if err := c.postForm(ctx, c.endpoint(c.TokenURL, TokenEndpoint), form, &reply); err != nil {
		return TokenResponse{}, tokenError(err)
	}
	if code := reply.Error; code != "" {
		return TokenResponse{}, tokenCodeError(code, reply.ErrorDesc, 0)
	}
	if reply.AccessToken == "" {
		return TokenResponse{}, errors.New("GitHub 未返回 access token")
	}
	return reply.TokenResponse, nil
}

// Refresh 用 refresh token 换取新的 access token。设备码流程签发的 token
// 不需要 client_secret；每刷新一次旧 refresh token 即失效，必须保存新值。
func (c *OAuthClient) Refresh(ctx context.Context, refreshToken string) (TokenResponse, error) {
	form := url.Values{
		"client_id":     {c.clientID()},
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
	}
	var reply struct {
		TokenResponse
		Error     string `json:"error"`
		ErrorDesc string `json:"error_description"`
	}
	if err := c.postForm(ctx, c.endpoint(c.TokenURL, TokenEndpoint), form, &reply); err != nil {
		return TokenResponse{}, tokenError(err)
	}
	if code := reply.Error; code != "" {
		return TokenResponse{}, tokenCodeError(code, reply.ErrorDesc, 0)
	}
	if reply.AccessToken == "" {
		return TokenResponse{}, errors.New("GitHub 刷新 token 后未返回 access token")
	}
	return reply.TokenResponse, nil
}

func tokenCodeError(code, desc string, status int) error {
	switch code {
	case "bad_refresh_token":
		return ErrBadRefreshToken
	case "authorization_pending":
		return ErrAuthorizationPending
	case "slow_down":
		return ErrSlowDown
	case "expired_token":
		return ErrExpiredToken
	case "access_denied":
		return ErrAccessDenied
	default:
		if status != 0 {
			return &TokenError{Code: code, Description: desc, Status: status}
		}
		return fmt.Errorf("GitHub token 请求失败: %s %s", code, desc)
	}
}

func tokenError(err error) error {
	var te *TokenError
	if errors.As(err, &te) {
		return tokenCodeError(te.Code, te.Description, te.Status)
	}
	return err
}

// Login 查询 token 对应的 GitHub 登录名，用于设置页展示。
func (c *OAuthClient) Login(ctx context.Context, token string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint(c.UserURL, UserEndpoint), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("读取 GitHub 用户信息失败: HTTP %d", resp.StatusCode)
	}
	var user struct {
		Login string `json:"login"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&user); err != nil {
		return "", fmt.Errorf("解析 GitHub 用户信息失败: %w", err)
	}
	if user.Login == "" {
		return "", errors.New("GitHub 用户信息缺少 login")
	}
	return user.Login, nil
}

func (c *OAuthClient) endpoint(custom, fallback string) string {
	if strings.TrimSpace(custom) != "" {
		return custom
	}
	return fallback
}

func (c *OAuthClient) postForm(ctx context.Context, endpoint string, form url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var structured struct {
			Error            string `json:"error"`
			ErrorDescription string `json:"error_description"`
		}
		if json.Unmarshal(body, &structured) == nil && structured.Error != "" {
			return &TokenError{Code: structured.Error, Description: structured.ErrorDescription, Status: resp.StatusCode}
		}
		return fmt.Errorf("GitHub 请求失败: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("解析 GitHub 响应失败: %w", err)
	}
	return nil
}

// PollInterval 把 GitHub 的 interval（秒）转换为等待时长，并限制上下界。
func PollInterval(seconds int) time.Duration {
	if seconds <= 0 {
		seconds = 5
	}
	if seconds > 30 {
		seconds = 30
	}
	return time.Duration(seconds) * time.Second
}

// ParseExpiresIn 便于上层从设备码响应计算过期时间。
func ParseExpiresIn(seconds int) time.Time {
	if seconds <= 0 {
		seconds = 900
	}
	return time.Now().Add(time.Duration(seconds) * time.Second)
}

// FormatUserCode 把验证码按 GitHub 展示形式分组（XXXX-XXXX），便于阅读。
func FormatUserCode(code string) string {
	code = strings.TrimSpace(code)
	if len(code) == 8 && !strings.Contains(code, "-") {
		return code[:4] + "-" + code[4:]
	}
	return code
}
