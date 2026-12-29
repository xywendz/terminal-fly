package wslx

import (
	"path"
	"regexp"
	"strings"
	"unicode"

	"github.com/xywendz/terminal-fly/internal/domain"
)

// wslUserPattern 限制用户名只含安全字符：与 Linux 用户名常见字符集一致，
// 同时保证以 '-' 开头（会被 wsl.exe 当作选项）的情况不可能出现。
var wslUserPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9._-]{0,31}$`)

func hasControl(s string) bool {
	for _, r := range s {
		if r == 0 || unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// ValidateDistro 校验发行版名：非空、长度受限、不含控制字符/引号、不以 '-' 开头。
func ValidateDistro(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return domain.NewError(domain.CodeInvalid, "发行版名称不能为空", nil)
	}
	if len(name) > 64 {
		return domain.NewError(domain.CodeInvalid, "发行版名称过长（最多 64 字节）", nil)
	}
	if strings.HasPrefix(name, "-") {
		return domain.NewError(domain.CodeInvalid, "发行版名称不能以 - 开头", nil)
	}
	if hasControl(name) || strings.ContainsAny(name, "\"'") {
		return domain.NewError(domain.CodeInvalid, "发行版名称包含非法字符", nil)
	}
	return nil
}

// ValidateUser 校验可选的 WSL 用户名；空表示使用发行版默认用户。
func ValidateUser(user string) error {
	user = strings.TrimSpace(user)
	if user == "" {
		return nil
	}
	if !wslUserPattern.MatchString(user) {
		return domain.NewError(domain.CodeInvalid,
			"用户名格式不正确（仅允许字母、数字、. _ -，且须以字母或下划线开头，最长 32 字符）", nil)
	}
	return nil
}

// ValidateDir 校验可选的起始目录：空、~、~/... 或绝对路径。
func ValidateDir(dir string) error {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil
	}
	if len(dir) > 1024 {
		return domain.NewError(domain.CodeInvalid, "起始目录过长（最多 1024 字符）", nil)
	}
	if hasControl(dir) {
		return domain.NewError(domain.CodeInvalid, "起始目录包含控制字符", nil)
	}
	if dir == "~" || strings.HasPrefix(dir, "~/") || strings.HasPrefix(dir, "/") {
		return nil
	}
	return domain.NewError(domain.CodeInvalid, "起始目录须以 / 或 ~ 开头", nil)
}

// ValidateLaunch 一次性校验启动会话/命令所需的三个字段。
func ValidateLaunch(distro, user, dir string) error {
	if err := ValidateDistro(distro); err != nil {
		return err
	}
	if err := ValidateUser(user); err != nil {
		return err
	}
	return ValidateDir(dir)
}

// NormalizeDir 把空目录归一为 "~"（发行版用户家目录）。
func NormalizeDir(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return "~"
	}
	return dir
}

// ValidateRemotePath 校验并归一化远端绝对路径。
//
// 要求以 "/" 开头、不含控制字符与 ".." 元素；返回 path.Clean 之后的结果。
// 相对路径一律拒绝，避免把 wsl.exe 的工作目录语义带进文件操作。
func ValidateRemotePath(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", domain.NewError(domain.CodeInvalid, "路径不能为空", nil)
	}
	if hasControl(p) {
		return "", domain.NewError(domain.CodeInvalid, "路径包含控制字符", nil)
	}
	if !strings.HasPrefix(p, "/") {
		return "", domain.NewError(domain.CodeInvalid, "路径必须是绝对路径（以 / 开头）", nil)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "", domain.NewError(domain.CodeInvalid, "路径不能包含 ..", nil)
		}
	}
	return path.Clean(p), nil
}
