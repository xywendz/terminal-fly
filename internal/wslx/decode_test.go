package wslx

import (
	"encoding/binary"
	"strings"
	"testing"
	"unicode/utf16"
)

func encodeUTF16LE(s string, bom bool) []byte {
	u := utf16.Encode([]rune(s))
	out := make([]byte, 0, len(u)*2+2)
	if bom {
		out = append(out, 0xFF, 0xFE)
	}
	for _, c := range u {
		var b [2]byte
		binary.LittleEndian.PutUint16(b[:], c)
		out = append(out, b[0], b[1])
	}
	return out
}

func TestDecodeWSLText(t *testing.T) {
	if got := decodeWSLText(encodeUTF16LE("Ubuntu-22.04\r\nDebian\r\n", true)); got != "Ubuntu-22.04\r\nDebian\r\n" {
		t.Fatalf("带 BOM UTF-16LE 解码错误: %q", got)
	}
	if got := decodeWSLText(encodeUTF16LE("Ubuntu\r\n", false)); got != "Ubuntu\r\n" {
		t.Fatalf("无 BOM UTF-16LE 解码错误: %q", got)
	}
	if got := decodeWSLText([]byte("错误：未找到发行版\n")); got != "错误：未找到发行版\n" {
		t.Fatalf("UTF-8 解码错误: %q", got)
	}
	if got := decodeWSLText([]byte{0xff, 0xfe, 0x41}); got != "" {
		t.Fatalf("奇数长度应丢弃残缺字节: %q", got)
	}
	if got := decodeWSLText([]byte("bad\xff\xfeutf8")); !strings.Contains(got, "\uFFFD") {
		t.Fatalf("非法 UTF-8 应替换: %q", got)
	}
	if decodeWSLText(nil) != "" {
		t.Fatal("空输入应返回空串")
	}
}

func TestFirstLine(t *testing.T) {
	cases := map[string]string{
		"":                         "",
		"\r\n\r\n  hello  \r\nworld": "hello",
		"\uFEFF第一行\n第二行":            "第一行",
		"x\x00y\nz":                "x\x00y",
	}
	for in, want := range cases {
		if got := firstLine(in); got != want {
			t.Errorf("firstLine(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseDistroNames(t *testing.T) {
	raw := encodeUTF16LE("\uFEFFUbuntu-22.04\r\nDebian\r\n\r\nUbuntu-22.04\r\n", true)
	names := parseDistroNames(raw)
	if len(names) != 2 || names[0] != "Ubuntu-22.04" || names[1] != "Debian" {
		t.Fatalf("names = %v", names)
	}
	if got := parseDistroNames([]byte("  \r\n")); len(got) != 0 {
		t.Fatalf("空输出应得到空列表: %v", got)
	}
	if got := parseDistroNames([]byte("docker-desktop\n")); len(got) != 1 || got[0] != "docker-desktop" {
		t.Fatalf("utf8 输入解析错误: %v", got)
	}
}
