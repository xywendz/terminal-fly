package wslx

import (
	"bytes"
	"io/fs"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/xywendz/terminal-fly/internal/domain"
)

// parseFindOutput 解析 GNU find -printf '%y\0%m\0%s\0%T@\0%f\0' 的输出。
//
// 每条记录 5 个 NUL 结尾字段：类型、八进制权限、大小、mtime(epoch.frac)、文件名。
// ok=false 表示输出不是合法的 5 元组序列（例如 busybox find 不支持 -printf），
// 调用方应回退到 ls 降级路径。
func parseFindOutput(raw []byte, dir string) ([]domain.RemoteEntry, bool) {
	if len(raw) == 0 {
		return []domain.RemoteEntry{}, true
	}
	parts := bytes.Split(raw, []byte{0})
	// 结尾的 NUL 会切出一个空尾元素，去掉。
	if len(parts) > 0 && len(parts[len(parts)-1]) == 0 {
		parts = parts[:len(parts)-1]
	}
	if len(parts) == 0 || len(parts)%5 != 0 {
		return nil, false
	}
	entries := make([]domain.RemoteEntry, 0, len(parts)/5)
	for i := 0; i < len(parts); i += 5 {
		typ := string(parts[i])
		modeText := strings.TrimSpace(string(parts[i+1]))
		sizeText := strings.TrimSpace(string(parts[i+2]))
		mtimeText := string(parts[i+3])
		name := string(parts[i+4])
		if len(typ) != 1 || name == "" || name == "." || name == ".." {
			return nil, false
		}
		size, err := strconv.ParseInt(sizeText, 10, 64)
		if err != nil {
			return nil, false
		}
		perm, err := strconv.ParseUint(modeText, 8, 32)
		if err != nil {
			return nil, false
		}
		mtime, err := parseFindMtime(mtimeText)
		if err != nil {
			return nil, false
		}
		mode := fs.FileMode(perm & 0o7777)
		switch typ[0] {
		case 'd':
			mode |= fs.ModeDir
		case 'l':
			mode |= fs.ModeSymlink
		case 'p':
			mode |= fs.ModeNamedPipe
		case 's':
			mode |= fs.ModeSocket
		case 'b':
			mode |= fs.ModeDevice
		case 'c':
			mode |= fs.ModeDevice | fs.ModeCharDevice
		}
		entries = append(entries, domain.RemoteEntry{
			Name:    name,
			Path:    path.Join(dir, name),
			IsDir:   typ[0] == 'd',
			Size:    size,
			Mode:    mode.String(),
			ModTime: mtime,
		})
	}
	return entries, true
}

// parseFindMtime 解析 find %T@ 的 "秒.纳秒" 格式。
func parseFindMtime(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, nil
	}
	secPart, frac := s, ""
	if i := strings.IndexByte(s, '.'); i >= 0 {
		secPart, frac = s[:i], s[i+1:]
	}
	sec, err := strconv.ParseInt(secPart, 10, 64)
	if err != nil {
		return time.Time{}, err
	}
	var nsec int64
	if frac != "" {
		if len(frac) > 9 {
			frac = frac[:9]
		}
		for len(frac) < 9 {
			frac += "0"
		}
		nsec, err = strconv.ParseInt(frac, 10, 64)
		if err != nil {
			return time.Time{}, err
		}
	}
	return time.Unix(sec, nsec), nil
}

// parseLsOutput 解析 `ls -1Ap` 的输出（降级路径：只有名称与是否目录）。
// `-p` 会在目录名后追加 "/"，据此判断 IsDir。
func parseLsOutput(raw []byte, dir string) []domain.RemoteEntry {
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	entries := make([]domain.RemoteEntry, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		isDir := strings.HasSuffix(line, "/")
		name := strings.TrimSuffix(line, "/")
		if name == "" || name == "." || name == ".." {
			continue
		}
		entries = append(entries, domain.RemoteEntry{
			Name:  name,
			Path:  path.Join(dir, name),
			IsDir: isDir,
		})
	}
	return entries
}

// parseDistroNames 解析 --list --quiet 的输出（UTF-16LE 或 UTF-8，可能带 BOM 与空行）。
func parseDistroNames(raw []byte) []string {
	text := decodeWSLText(raw)
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	seen := map[string]bool{}
	for _, line := range lines {
		name := strings.TrimSpace(strings.TrimPrefix(line, "\uFEFF"))
		name = strings.Trim(name, "\x00")
		if name == "" {
			continue
		}
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, name)
	}
	return out
}

// sortEntries 目录在前，名称不区分大小写排序（与 SSH SFTP 列表一致）。
func sortEntries(items []domain.RemoteEntry) {
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].IsDir != items[j].IsDir {
			return items[i].IsDir
		}
		return strings.ToLower(items[i].Name) < strings.ToLower(items[j].Name)
	})
}
