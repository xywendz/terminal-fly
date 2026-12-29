package wslx

import (
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// decodeWSLText 解码 wsl.exe 的管理类输出。
//
// wsl.exe 自身打印的列表与错误信息是 UTF-16LE（可能带 BOM），发行版内命令经 pty
// 输出才是 UTF-8；这里两种都兼容，并清掉解码后残留的 NUL。
func decodeWSLText(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	if isUTF16LE(b) {
		if len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE {
			b = b[2:]
		}
		n := len(b) / 2
		u := make([]uint16, n)
		for i := 0; i < n; i++ {
			u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
		}
		s := string(utf16.Decode(u))
		return strings.ReplaceAll(s, "\x00", "")
	}
	if !utf8.Valid(b) {
		return strings.ReplaceAll(strings.ToValidUTF8(string(b), "\uFFFD"), "\x00", "")
	}
	return strings.ReplaceAll(string(b), "\x00", "")
}

// isUTF16LE 判断字节流是否为 UTF-16LE：带 BOM，或奇数位置出现大量零字节
// （ASCII 为主的文本编码成 UTF-16LE 后每个字符的高字节都是 0）。
func isUTF16LE(b []byte) bool {
	if len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE {
		return true
	}
	if len(b) < 2 {
		return false
	}
	limit := len(b)
	if limit > 512 {
		limit = 512
	}
	oddZeros, evenZeros := 0, 0
	for i := 0; i < limit; i++ {
		if b[i] != 0 {
			continue
		}
		if i%2 == 1 {
			oddZeros++
		} else {
			evenZeros++
		}
	}
	return oddZeros > 0 && oddZeros >= evenZeros && oddZeros*2 >= limit/2
}

// firstLine 取文本中第一个非空行并截断，用于把 wsl.exe 的错误拼进固定前缀。
func firstLine(s string) string {
	s = strings.TrimPrefix(s, "\uFEFF")
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(strings.Trim(line, "\x00"))
		if line == "" {
			continue
		}
		if len(line) > 240 {
			r := []rune(line)
			if len(r) > 120 {
				line = string(r[:120]) + "…"
			} else {
				line = line[:240]
			}
		}
		return line
	}
	return ""
}
