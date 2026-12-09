package secretbox

import (
	"bytes"
	"testing"
)

func TestSealOpenRoundTrip(t *testing.T) {
	plain := []byte(`{"hosts":{"h_1":{"password":"s3cret"}}}`)
	sealed, err := Seal("correct horse battery staple", plain)
	if err != nil {
		t.Fatalf("Seal 失败: %v", err)
	}
	if bytes.Contains([]byte(sealed), []byte("s3cret")) {
		t.Fatal("密文里出现明文")
	}
	got, err := Open("correct horse battery staple", sealed)
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("解密结果不一致: %s", got)
	}
}

func TestOpenRejectsWrongPasswordAndTampering(t *testing.T) {
	sealed, err := Seal("password-a", []byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open("password-b", sealed); err == nil {
		t.Fatal("错误口令应当解密失败")
	}
	if _, err := Open("password-a", sealed[:len(sealed)-2]+"xx"); err == nil {
		t.Fatal("被篡改的密文应当解密失败")
	}
}
