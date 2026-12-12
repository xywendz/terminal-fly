package sshx

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/xywendz/terminal-fly/internal/domain"
)

// 进程内 SSH 服务端：用于验证"经跳板打通道 → 通道内再握手"的完整链路，
// 不依赖外部 sshd 或容器。

type testServer struct {
	addr string
	ln   net.Listener
	once sync.Once
}

func (s *testServer) Close() { s.once.Do(func() { _ = s.ln.Close() }) }

func startTestServer(t *testing.T, handle func(*ssh.ServerConn, <-chan ssh.NewChannel)) *testServer {
	t.Helper()

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("生成主机密钥失败: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("构造 signer 失败: %v", err)
	}
	cfg := &ssh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(signer)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听失败: %v", err)
	}
	srv := &testServer{addr: ln.Addr().String(), ln: ln}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				sc, chans, reqs, err := ssh.NewServerConn(conn, cfg)
				if err != nil {
					_ = conn.Close()
					return
				}
				go ssh.DiscardRequests(reqs)
				handle(sc, chans)
			}()
		}
	}()
	t.Cleanup(srv.Close)
	return srv
}

// targetServer 接受 session 通道，对 exec 请求回一段固定输出。
func targetServer(t *testing.T) *testServer {
	return startTestServer(t, func(_ *ssh.ServerConn, chans <-chan ssh.NewChannel) {
		for newCh := range chans {
			if newCh.ChannelType() != "session" {
				_ = newCh.Reject(ssh.UnknownChannelType, "only session")
				continue
			}
			ch, reqs, err := newCh.Accept()
			if err != nil {
				continue
			}
			go func() {
				defer func() { _ = ch.Close() }()
				for req := range reqs {
					if req.Type != "exec" {
						_ = req.Reply(false, nil)
						continue
					}
					_ = req.Reply(true, nil)
					_, _ = ch.Write([]byte("hello-from-target\n"))
					_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
					return
				}
			}()
		}
	})
}

// bastionServer 实现 direct-tcpip：把通道字节流转发到目标地址。
// forward=false 时按 sshd 的 AllowTcpForwarding no 行为拒绝，用于验证错误文案。
func bastionServer(t *testing.T, forward bool) *testServer {
	return startTestServer(t, func(_ *ssh.ServerConn, chans <-chan ssh.NewChannel) {
		for newCh := range chans {
			if newCh.ChannelType() != "direct-tcpip" {
				_ = newCh.Reject(ssh.UnknownChannelType, "only direct-tcpip")
				continue
			}
			if !forward {
				_ = newCh.Reject(ssh.Prohibited, "administratively prohibited")
				continue
			}
			var payload struct {
				DestAddr string
				DestPort uint32
				OrigAddr string
				OrigPort uint32
			}
			if err := ssh.Unmarshal(newCh.ExtraData(), &payload); err != nil {
				_ = newCh.Reject(ssh.ConnectionFailed, "bad payload")
				continue
			}
			dst, err := net.Dial("tcp", net.JoinHostPort(payload.DestAddr, strconv.Itoa(int(payload.DestPort))))
			if err != nil {
				_ = newCh.Reject(ssh.ConnectionFailed, err.Error())
				continue
			}
			ch, reqs, err := newCh.Accept()
			if err != nil {
				_ = dst.Close()
				continue
			}
			go ssh.DiscardRequests(reqs)
			go func() { _, _ = io.Copy(ch, dst); _ = ch.Close() }()
			go func() { _, _ = io.Copy(dst, ch); _ = dst.Close() }()
		}
	})
}

func dialTestClient(t *testing.T, address string, parent *Client) *Client {
	t.Helper()
	opts := DialOptions{
		Address:         address,
		User:            "tester",
		Auth:            []AuthMaterial{{Password: "secret"}},
		Timeout:         5 * time.Second,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	}
	if parent != nil {
		opts.Dialer = func(ctx context.Context, addr string) (net.Conn, error) {
			return parent.DialTCP(ctx, addr)
		}
	}
	c, err := Dial(opts)
	if err != nil {
		t.Fatalf("拨号 %s 失败: %v", address, err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// 端到端验证：目标只经 bastion 可达，通道内完成第二次 SSH 握手。
func TestDialThroughJumpHost(t *testing.T) {
	target := targetServer(t)
	bastion := bastionServer(t, true)

	parent := dialTestClient(t, bastion.addr, nil)
	client := dialTestClient(t, target.addr, parent)

	sess, err := client.SSH().NewSession()
	if err != nil {
		t.Fatalf("创建会话失败: %v", err)
	}
	out, err := sess.CombinedOutput("echo hello")
	if err != nil {
		t.Fatalf("执行命令失败: %v", err)
	}
	if !strings.Contains(string(out), "hello-from-target") {
		t.Fatalf("输出不符: %q", out)
	}
}

// 跳板机禁用转发时，错误应指向 AllowTcpForwarding，而不是笼统的连接失败。
func TestDialThroughJumpHostForwardingDisabled(t *testing.T) {
	target := targetServer(t)
	bastion := bastionServer(t, false)

	parent := dialTestClient(t, bastion.addr, nil)
	_, err := Dial(DialOptions{
		Address:         target.addr,
		User:            "tester",
		Auth:            []AuthMaterial{{Password: "secret"}},
		Timeout:         5 * time.Second,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Dialer: func(ctx context.Context, addr string) (net.Conn, error) {
			return parent.DialTCP(ctx, addr)
		},
	})
	if err == nil {
		t.Fatal("禁用转发时应失败")
	}
	if domain.CodeOf(err) != domain.CodeNetwork {
		t.Fatalf("错误码应为 network，实际 %s", domain.CodeOf(err))
	}
	if !strings.Contains(domain.MessageOf(err), "AllowTcpForwarding") {
		t.Fatalf("文案应提示 AllowTcpForwarding: %s", domain.MessageOf(err))
	}
}
