package sshx

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/xywendz/terminal-fly/internal/domain"
)

// 跳板机链路依赖 Dialer 接管传输层：必须优先于 ProxyCommand 与直连，
// 否则用户配了跳板却仍走外部命令，行为会与配置不一致。
func TestDialerTakesPrecedenceOverProxyCommand(t *testing.T) {
	sentinel := errors.New("dialer called")
	var (
		calls   int
		gotAddr string
	)
	_, err := Dial(DialOptions{
		Address:      "10.0.0.9:22",
		User:         "root",
		Auth:         []AuthMaterial{{Password: "secret"}},
		Timeout:      time.Second,
		ProxyCommand: "definitely-not-a-real-command %h %p",
		Dialer: func(_ context.Context, address string) (net.Conn, error) {
			calls++
			gotAddr = address
			return nil, sentinel
		},
	})
	if calls != 1 {
		t.Fatalf("Dialer 应被调用 1 次，实际 %d 次", calls)
	}
	if gotAddr != "10.0.0.9:22" {
		t.Fatalf("Dialer 应收到目标地址，实际 %q", gotAddr)
	}
	if !errors.Is(err, sentinel) {
		t.Fatalf("应返回 Dialer 的错误，实际 %v", err)
	}
}

func TestDialerErrorIsReturnedUnchanged(t *testing.T) {
	want := domain.NewError(domain.CodeNetwork, "跳板拒绝了通道", nil)
	_, err := Dial(DialOptions{
		Address: "10.0.0.9:22",
		User:    "root",
		Auth:    []AuthMaterial{{Password: "secret"}},
		Timeout: time.Second,
		Dialer: func(context.Context, string) (net.Conn, error) {
			return nil, want
		},
	})
	if domain.CodeOf(err) != domain.CodeNetwork {
		t.Fatalf("错误码应保持 network，实际 %s（%v）", domain.CodeOf(err), err)
	}
}

func TestDialTCPOnClosedClient(t *testing.T) {
	var c *Client
	if _, err := c.DialTCP(context.Background(), "10.0.0.9:22"); err == nil {
		t.Fatal("已关闭的连接应返回错误")
	} else if domain.CodeOf(err) != domain.CodeNetwork {
		t.Fatalf("错误码应为 network，实际 %s", domain.CodeOf(err))
	}
}
