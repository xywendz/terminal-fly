// Package store 是本地持久化的仓储层：每类数据一个 JSON 文件、一把锁、一套原子读写。
//
// 目录结构（默认 ~/.terminal-fly）：
//
//	config.json       偏好设置
//	hosts.json        主机列表
//	groups.json       主机分组名（含尚无主机的空分组）
//	keys.json         密钥元数据（不含私钥）
//	favorites.json    收藏目录树 + 命令
//	history.json      命令历史
//	known_hosts.json  服务端主机指纹（TOFU）
//	secrets.json      加密凭证（由 credential 包管理）
package store

import (
	"fmt"
	"os"
	"path/filepath"
)

// 文件名常量，便于测试与排查。
const (
	FileConfig     = "config.json"
	FileHosts      = "hosts.json"
	FileGroups     = "groups.json"
	FileKeys       = "keys.json"
	FileFavorites  = "favorites.json"
	FileHistory    = "history.json"
	FileKnownHosts = "known_hosts.json"
)

// DataDir 返回数据目录。优先 TERMINAL_FLY_HOME，其次 ~/.terminal-fly。
func DataDir() (string, error) {
	if custom := os.Getenv("TERMINAL_FLY_HOME"); custom != "" {
		if err := os.MkdirAll(custom, 0o700); err != nil {
			return "", fmt.Errorf("创建数据目录 %s 失败: %w", custom, err)
		}
		return custom, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("无法获取用户目录: %w", err)
	}
	dir := filepath.Join(home, ".terminal-fly")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("创建数据目录失败: %w", err)
	}
	return dir, nil
}

// Paths 汇总各数据文件的绝对路径。
type Paths struct {
	Dir        string
	Config     string
	Hosts      string
	Groups     string
	Keys       string
	Favorites  string
	History    string
	KnownHosts string
	Secrets    string
}

// ResolvePaths 计算数据目录下所有文件路径。
func ResolvePaths(dir string) (Paths, error) {
	if dir == "" {
		var err error
		if dir, err = DataDir(); err != nil {
			return Paths{}, err
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Paths{}, fmt.Errorf("创建数据目录失败: %w", err)
	}
	return Paths{
		Dir:        dir,
		Config:     filepath.Join(dir, FileConfig),
		Hosts:      filepath.Join(dir, FileHosts),
		Groups:     filepath.Join(dir, FileGroups),
		Keys:       filepath.Join(dir, FileKeys),
		Favorites:  filepath.Join(dir, FileFavorites),
		History:    filepath.Join(dir, FileHistory),
		KnownHosts: filepath.Join(dir, FileKnownHosts),
		Secrets:    filepath.Join(dir, "secrets.json"),
	}, nil
}
