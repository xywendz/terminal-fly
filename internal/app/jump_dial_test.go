package app

import (
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net"
	"strconv"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/xywendz/terminal-fly/internal/domain"
)

// 进程内 SSH 服务端：用于验证 app 层的逐跳池化与引用计数，
// 不依赖外部 sshd。bastion 实现 direct-tcpip，target 只需握手成功。

func startAppTestServer(t *testing.T, forward bool) (host string, port int) {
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
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				_, chans, reqs, err := ssh.NewServerConn(conn, cfg)
				if err != nil {
					_ = conn.Close()
					return
				}
				go ssh.DiscardRequests(reqs)
				for newCh := range chans {
					if newCh.ChannelType() != "direct-tcpip" || !forward {
						_ = newCh.Reject(ssh.Prohibited, "not allowed")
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
					dst, err := net.Dial("tcp",
						net.JoinHostPort(payload.DestAddr, strconv.Itoa(int(payload.DestPort))))
					if err != nil {
						_ = newCh.Reject(ssh.ConnectionFailed, err.Error())
						continue
					}
					ch, chReqs, err := newCh.Accept()
					if err != nil {
						_ = dst.Close()
						continue
					}
					go ssh.DiscardRequests(chReqs)
					go func() { _, _ = io.Copy(ch, dst); _ = ch.Close() }()
					go func() { _, _ = io.Copy(dst, ch); _ = dst.Close() }()
				}
			}()
		}
	}()

	h, p, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatalf("解析监听地址失败: %v", err)
	}
	port, _ = strconv.Atoi(p)
	return h, port
}

func saveHostWithPassword(t *testing.T, a *App, name, address string, port int, jumpID string) domain.Host {
	t.Helper()
	pw := "secret"
	h, err := a.SaveHost(HostInput{
		Host: HostDraft{
			Name: name, Address: address, Port: port, Username: "tester",
			AuthMethod: domain.AuthPassword, JumpHostID: jumpID,
			TerminalType: "xterm-256color",
		},
		Password: &pw,
	})
	if err != nil {
		t.Fatalf("保存主机 %s 失败: %v", name, err)
	}
	return h
}

// 同一目标多次获取连接时：目标只建一条连接，跳板也只建一条，释放后全部关闭。
func TestAcquireClientPoolsEachHop(t *testing.T) {
	targetHost, targetPort := startAppTestServer(t, false)
	bastionHost, bastionPort := startAppTestServer(t, true)

	a := newTestApp(t)
	bastion := saveHostWithPassword(t, a, "bastion", bastionHost, bastionPort, "")
	target := saveHostWithPassword(t, a, "target", targetHost, targetPort, bastion.ID)

	c1, release1, err := a.acquireClient(target)
	if err != nil {
		t.Fatalf("首次获取连接失败: %v", err)
	}
	c2, release2, err := a.acquireClient(target)
	if err != nil {
		t.Fatalf("二次获取连接失败: %v", err)
	}
	if c1 != c2 {
		t.Fatal("同一主机的多次获取应复用同一条连接")
	}

	a.mu.Lock()
	if got := len(a.clients); got != 2 {
		a.mu.Unlock()
		t.Fatalf("池中应有目标与跳板两条连接，实际 %d", got)
	}
	if pc := a.clients[bastion.ID]; pc == nil || pc.refs != 1 {
		a.mu.Unlock()
		t.Fatalf("跳板应只被引用 1 次，实际 %+v", pc)
	}
	if pc := a.clients[target.ID]; pc == nil || pc.refs != 2 {
		a.mu.Unlock()
		t.Fatalf("目标应被引用 2 次，实际 %+v", pc)
	}
	a.mu.Unlock()

	release1()
	a.mu.Lock()
	stillThere := a.clients[target.ID] != nil
	a.mu.Unlock()
	if !stillThere {
		t.Fatal("还有一个引用未释放时不应关闭连接")
	}

	release2()
	a.mu.Lock()
	left := len(a.clients)
	a.mu.Unlock()
	if left != 0 {
		t.Fatalf("全部释放后池应为空，实际剩 %d 条", left)
	}
}

// 链路失败时要回滚已获取的跳板引用，不能留下悬挂连接。
func TestAcquireClientRollsBackOnTargetFailure(t *testing.T) {
	bastionHost, bastionPort := startAppTestServer(t, true)

	a := newTestApp(t)
	bastion := saveHostWithPassword(t, a, "bastion", bastionHost, bastionPort, "")
	// 目标端口指向一个必然拒绝的地址：跳板通道会被拒绝。
	dead := saveHostWithPassword(t, a, "dead", "127.0.0.1", 1, bastion.ID)

	if _, _, err := a.acquireClient(dead); err == nil {
		t.Fatal("目标不可达时应返回错误")
	}

	a.mu.Lock()
	left := len(a.clients)
	a.mu.Unlock()
	if left != 0 {
		t.Fatalf("失败后应回滚全部引用，池中仍有 %d 条", left)
	}
}
