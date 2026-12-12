package sshx

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/xywendz/terminal-fly/internal/domain"
)

// AuthMaterial 是单个认证材料。一次连接可以携带多个，按顺序尝试。
type AuthMaterial struct {
	Password   string
	PrivateKey []byte
	Passphrase string
	UseAgent   bool
}

// DialOptions 描述一次 SSH 连接所需的全部参数。
type DialOptions struct {
	Address string
	User    string
	Auth    []AuthMaterial

	Timeout         time.Duration
	HostKeyCallback ssh.HostKeyCallback
	ProxyCommand    string
	// Dialer 可选：自定义传输层的建立方式。非 nil 时优先于 ProxyCommand 与
	// net.Dial，跳板机链路用它把上一跳的 direct-tcpip 通道接进来。
	Dialer func(ctx context.Context, address string) (net.Conn, error)
	// KeepAliveInterval 为 0 时使用默认 30s；负数表示关闭。
	KeepAliveInterval time.Duration
	BannerCallback    func(message string) error
}

// Client 包装一条已建立的 SSH 连接，可复用创建多个会话/通道。
type Client struct {
	addr string
	user string
	ssh  *ssh.Client

	stopOnce sync.Once
	stop     chan struct{}
}

// Dial 建立 SSH 连接。
func Dial(opts DialOptions) (*Client, error) {
	if opts.Timeout <= 0 {
		opts.Timeout = 15 * time.Second
	}
	methods, err := buildAuthMethods(opts.Auth)
	if err != nil {
		return nil, err
	}
	if len(methods) == 0 {
		return nil, domain.NewError(domain.CodeAuth, "没有可用的认证方式，请检查密码/密钥配置", nil)
	}

	// 记录主机指纹回调返回的具体错误，避免被 ssh 包包装后丢失错误码。
	var hkMu sync.Mutex
	var hkErr error
	hostKeyCallback := opts.HostKeyCallback
	if hostKeyCallback == nil {
		hostKeyCallback = ssh.InsecureIgnoreHostKey()
	}
	wrapped := func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		err := hostKeyCallback(hostname, remote, key)
		if err != nil {
			hkMu.Lock()
			hkErr = err
			hkMu.Unlock()
		}
		return err
	}
	lastHostKeyErr := func() error {
		hkMu.Lock()
		defer hkMu.Unlock()
		return hkErr
	}

	cfg := &ssh.ClientConfig{
		User:            opts.User,
		Auth:            methods,
		HostKeyCallback: wrapped,
		Timeout:         opts.Timeout,
		BannerCallback:  opts.BannerCallback,
	}

	conn, err := dialTransport(opts, opts.Timeout)
	if err != nil {
		return nil, err
	}

	// 跳板通道是应用层管道，没有内核级连接超时：握手阶段加一层 deadline，
	// 避免"通道已打开但对端不响应"把连接卡死；握手完成后立即清除。
	if opts.Dialer != nil {
		_ = conn.SetDeadline(time.Now().Add(opts.Timeout))
	}

	sshConn, chans, reqs, err := ssh.NewClientConn(conn, opts.Address, cfg)
	if err != nil {
		_ = conn.Close()
		if he := lastHostKeyErr(); he != nil {
			return nil, he
		}
		return nil, mapDialError(err, opts.Address)
	}
	if opts.Dialer != nil {
		_ = conn.SetDeadline(time.Time{})
	}

	c := &Client{
		addr: opts.Address,
		user: opts.User,
		ssh:  ssh.NewClient(sshConn, chans, reqs),
		stop: make(chan struct{}),
	}
	c.startKeepAlive(opts.KeepAliveInterval)
	return c, nil
}

// dialTransport 建立 TCP 连接；优先级为 Dialer > ProxyCommand > 直连。
func dialTransport(opts DialOptions, timeout time.Duration) (net.Conn, error) {
	if opts.Dialer != nil {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		conn, err := opts.Dialer(ctx, opts.Address)
		if err != nil {
			return nil, err
		}
		return conn, nil
	}
	if strings.TrimSpace(opts.ProxyCommand) != "" {
		return dialProxy(opts.ProxyCommand, opts.Address, timeout)
	}
	conn, err := net.DialTimeout("tcp", opts.Address, timeout)
	if err != nil {
		return nil, domain.NewError(domain.CodeNetwork,
			fmt.Sprintf("无法连接到 %s，请检查地址、端口与网络", opts.Address), err)
	}
	return conn, nil
}

// DialTCP 在已建立的连接上打开一条到 address 的 direct-tcpip 通道。
//
// 这正是 OpenSSH `-W` 的客户端实现：通道里传输的是裸 TCP 字节流，
// 下一跳的 SSH 握手在通道内完成，因此跳板机看不到任何明文内容。
func (c *Client) DialTCP(ctx context.Context, address string) (net.Conn, error) {
	if c == nil || c.ssh == nil {
		return nil, domain.NewError(domain.CodeNetwork, "跳板机连接已关闭，无法建立通道", nil)
	}
	conn, err := c.ssh.DialContext(ctx, "tcp", address)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, domain.NewError(domain.CodeNetwork,
				fmt.Sprintf("经跳板打开到 %s 的通道超时", address), err)
		}
		// 服务端拒绝时 x/crypto 会给出具体的 reason，直接翻译成可操作的提示。
		var oe *ssh.OpenChannelError
		if errors.As(err, &oe) {
			switch oe.Reason {
			case ssh.Prohibited:
				return nil, domain.NewError(domain.CodeNetwork,
					fmt.Sprintf("跳板机拒绝了到 %s 的通道：%s（常见原因是 sshd 设置了 AllowTcpForwarding no）",
						address, oe.Message), err)
			case ssh.ConnectionFailed:
				return nil, domain.NewError(domain.CodeNetwork,
					fmt.Sprintf("跳板机无法连接到 %s：%s", address, oe.Message), err)
			}
		}
		return nil, domain.NewError(domain.CodeNetwork,
			fmt.Sprintf("经跳板建立到 %s 的通道失败", address), err)
	}
	return conn, nil
}

// dialProxy 通过本地命令（如 nc、connect-proxy）建立连接，命令中 %h/%p 会被替换。
func dialProxy(command, address string, timeout time.Duration) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, domain.NewError(domain.CodeInvalid, "目标地址格式错误: "+address, err)
	}
	expanded := strings.NewReplacer("%h", host, "%p", port, "%r", host, "%n", host).Replace(command)

	shell, flag := "/bin/sh", "-c"
	if runtime.GOOS == "windows" {
		shell, flag = "cmd.exe", "/c"
	}
	cmd := exec.Command(shell, flag, expanded)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, domain.NewError(domain.CodeInternal, "ProxyCommand 启动失败", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, domain.NewError(domain.CodeInternal, "ProxyCommand 启动失败", err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, domain.NewError(domain.CodeInternal, "ProxyCommand 执行失败", err)
	}
	conn := &proxyConn{stdin: stdin, stdout: stdout, cmd: cmd}
	if timeout > 0 {
		_ = conn.SetDeadline(time.Now().Add(timeout))
	}
	return conn, nil
}

// proxyConn 把子进程的 stdin/stdout 适配成 net.Conn。
type proxyConn struct {
	stdin  interface{ Write([]byte) (int, error) }
	stdout interface{ Read([]byte) (int, error) }
	cmd    *exec.Cmd
}

func (p *proxyConn) Read(b []byte) (int, error)  { return p.stdout.Read(b) }
func (p *proxyConn) Write(b []byte) (int, error) { return p.stdin.Write(b) }
func (p *proxyConn) Close() error {
	_ = p.cmd.Process.Kill()
	return p.cmd.Wait()
}
func (p *proxyConn) LocalAddr() net.Addr  { return proxyAddr("local") }
func (p *proxyConn) RemoteAddr() net.Addr { return proxyAddr("remote") }
func (p *proxyConn) SetDeadline(t time.Time) error {
	// 子进程管道不支持 deadline，交给上层超时控制。
	return nil
}
func (p *proxyConn) SetReadDeadline(t time.Time) error  { return nil }
func (p *proxyConn) SetWriteDeadline(t time.Time) error { return nil }

type proxyAddr string

func (a proxyAddr) Network() string { return "proxy" }
func (a proxyAddr) String() string  { return string(a) }

// buildAuthMethods 把认证材料转换成 ssh.AuthMethod 列表。
func buildAuthMethods(mats []AuthMaterial) ([]ssh.AuthMethod, error) {
	var methods []ssh.AuthMethod
	for _, m := range mats {
		switch {
		case len(m.PrivateKey) > 0:
			signer, err := ParsePrivateKey(m.PrivateKey, m.Passphrase)
			if err != nil {
				return nil, err
			}
			methods = append(methods, ssh.PublicKeys(signer))
		case m.UseAgent:
			am, err := agentAuth()
			if err != nil {
				return nil, err
			}
			methods = append(methods, am)
		case m.Password != "":
			methods = append(methods, ssh.Password(m.Password))
			// keyboard-interactive 常见于 OTP 场景，用同一密码应答首个提示。
			pw := m.Password
			methods = append(methods, ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range answers {
					answers[i] = pw
				}
				return answers, nil
			}))
		}
	}
	return methods, nil
}

// agentAuth 使用本机 ssh-agent 认证。
func agentAuth() (ssh.AuthMethod, error) {
	sock := os.Getenv("SSH_AUTH_SOCK")
	if sock == "" {
		if runtime.GOOS == "windows" {
			return nil, domain.NewError(domain.CodeInvalid,
				"当前系统未提供 SSH Agent 套接字，请改用密钥或密码认证", nil)
		}
		return nil, domain.NewError(domain.CodeInvalid, "未找到 SSH_AUTH_SOCK，无法使用 SSH Agent", nil)
	}
	conn, err := net.Dial("unix", sock)
	if err != nil {
		return nil, domain.NewError(domain.CodeAuth, "连接 ssh-agent 失败", err)
	}
	ag := agent.NewClient(conn)
	return ssh.PublicKeysCallback(ag.Signers), nil
}

// mapDialError 把底层错误翻译成带错误码的业务错误。
func mapDialError(err error, address string) error {
	if err == nil {
		return nil
	}
	var de *domain.Error
	if errors.As(err, &de) {
		return de
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "unable to authenticate"),
		strings.Contains(msg, "no supported methods remain"),
		strings.Contains(msg, "permission denied"):
		return domain.NewError(domain.CodeAuth,
			"认证失败，请检查用户名、密码或密钥是否正确", err)
	case strings.Contains(msg, "i/o timeout"), strings.Contains(msg, "connection refused"),
		strings.Contains(msg, "no route to host"), strings.Contains(msg, "connection reset"):
		return domain.NewError(domain.CodeNetwork,
			"无法连接到 "+address+"，请检查网络与端口", err)
	case strings.Contains(msg, "handshake failed"):
		return domain.NewError(domain.CodeNetwork, "SSH 握手失败: "+msg, err)
	default:
		return domain.NewError(domain.CodeInternal, "连接失败: "+msg, err)
	}
}

// startKeepAlive 定期发送 keepalive 请求，及时发现断链。
func (c *Client) startKeepAlive(interval time.Duration) {
	if interval < 0 {
		return
	}
	if interval == 0 {
		interval = 30 * time.Second
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				if _, _, err := c.ssh.SendRequest("keepalive@openssh.com", true, nil); err != nil {
					_ = c.Close()
					return
				}
			case <-c.stop:
				return
			}
		}
	}()
}

// SSH 返回底层连接，供会话与 SFTP 复用。
func (c *Client) SSH() *ssh.Client { return c.ssh }

// Address 返回目标地址。
func (c *Client) Address() string { return c.addr }

// User 返回登录用户名。
func (c *Client) User() string { return c.user }

// Alive 探测连接是否仍可用。
func (c *Client) Alive() bool {
	if c == nil || c.ssh == nil {
		return false
	}
	_, _, err := c.ssh.SendRequest("keepalive@openssh.com", true, nil)
	return err == nil
}

// Close 关闭连接，可重复调用。
func (c *Client) Close() error {
	if c == nil {
		return nil
	}
	c.stopOnce.Do(func() {
		close(c.stop)
		if c.ssh != nil {
			_ = c.ssh.Close()
		}
	})
	return nil
}
