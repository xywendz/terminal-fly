package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/xywendz/terminal-fly/internal/domain"
	"github.com/xywendz/terminal-fly/internal/platform/credential"
	gh "github.com/xywendz/terminal-fly/internal/platform/github"
)

func setupSyncDevice(t *testing.T, srvURL, password string) *App {
	t.Helper()
	a := newSyncTestApp(t, t.TempDir())
	a.sync.state.GistID = "g1"
	a.sync.gists = &gh.GistClient{BaseURL: srvURL}
	if err := a.SyncSetPassword(password); err != nil {
		t.Fatalf("设置同步口令失败: %v", err)
	}
	if err := a.SyncSetOptions(true, true); err != nil {
		t.Fatalf("开启凭证同步失败: %v", err)
	}
	return a
}

func TestSyncSecretsTwoDevices(t *testing.T) {
	srv, remoteContent := newGistServer(t)

	first := setupSyncDevice(t, srv.URL, "shared-passphrase")
	password := "host-secret"
	h, err := first.SaveHost(HostInput{
		Host: HostDraft{
			Name: "web", Address: "10.0.0.9", Port: 22, Username: "root",
			AuthMethod: domain.AuthPassword,
		},
		Password: &password,
	})
	if err != nil {
		t.Fatal(err)
	}
	key, err := first.GenerateKey(KeyInput{Name: "work", Type: domain.KeyED25519, Passphrase: "key-pass"})
	if err != nil {
		t.Fatal(err)
	}
	private, err := first.cred.Get(credential.KeyPrivateKey(key.ID))
	if err != nil {
		t.Fatal(err)
	}

	if err := first.sync.tick(context.Background()); err != nil {
		t.Fatalf("设备一同步失败: %v", err)
	}
	uploaded := remoteContent()
	if strings.Contains(uploaded, password) || strings.Contains(uploaded, private) {
		t.Fatal("Gist 载荷中出现了明文密码或私钥")
	}
	var payload domain.SyncPayload
	if err := json.Unmarshal([]byte(uploaded), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Secrets == "" {
		t.Fatal("开启凭证同步后载荷应包含加密凭证")
	}
	// 明文没变时第二次同步不应重新加密载荷（否则会陷入每轮都上传的循环）。
	if err := first.sync.tick(context.Background()); err != nil {
		t.Fatalf("重复同步失败: %v", err)
	}
	if remoteContent() != uploaded {
		t.Fatal("凭证未变化却重新加密上传，同步会空转")
	}

	second := setupSyncDevice(t, srv.URL, "shared-passphrase")
	if err := second.sync.tick(context.Background()); err != nil {
		t.Fatalf("设备二同步失败: %v", err)
	}
	gotPassword, err := second.cred.Get(credential.HostPasswordKey(h.ID))
	if err != nil || gotPassword != password {
		t.Fatalf("主机密码未同步: %q, %v", gotPassword, err)
	}
	gotPrivate, err := second.cred.Get(credential.KeyPrivateKey(key.ID))
	if err != nil || gotPrivate != private {
		t.Fatalf("私钥未同步: %v", err)
	}
	gotPass, err := second.cred.Get(credential.KeyPassphraseKey(key.ID))
	if err != nil || gotPass != "key-pass" {
		t.Fatalf("passphrase 未同步: %q, %v", gotPass, err)
	}
	if second.SyncStatus().SecretsLocked {
		t.Fatal("口令正确时不应标记为凭证锁定")
	}

	// 口令错误的设备不能解密，但也不应把远端密文清空。
	third := setupSyncDevice(t, srv.URL, "wrong-passphrase")
	if err := third.sync.tick(context.Background()); err != nil {
		t.Fatalf("设备三同步失败: %v", err)
	}
	if !third.SyncStatus().SecretsLocked {
		t.Fatal("口令错误时应提示凭证锁定")
	}
	var after struct {
		Secrets string `json:"secrets"`
	}
	if err := json.Unmarshal([]byte(remoteContent()), &after); err != nil {
		t.Fatal(err)
	}
	if after.Secrets != payload.Secrets {
		t.Fatal("口令错误时不应覆盖远端凭证密文")
	}
}
