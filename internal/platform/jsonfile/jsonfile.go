// Package jsonfile 提供"小 JSON 文档 + 原子写"的通用持久化原语。
//
// 终端客户端的每类数据（主机、密钥、收藏、历史、偏好）各自独立成文件，
// 这样高频写入（历史）不会重写连接配置，单个文件损坏也不会拖垮全部数据。
package jsonfile

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Read 读取 JSON 文件到 v。文件不存在时返回 found=false 且不视为错误。
func Read(path string, v any) (found bool, err error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("读取 %s 失败: %w", filepath.Base(path), err)
	}
	if len(b) == 0 {
		return false, nil
	}
	if err := json.Unmarshal(b, v); err != nil {
		return false, fmt.Errorf("%s 格式错误: %w", filepath.Base(path), err)
	}
	return true, nil
}

// Write 以原子方式写入 JSON：先写临时文件再 rename，避免断电留下半个文件。
func Write(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("创建目录失败: %w", err)
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')

	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp*")
	if err != nil {
		return fmt.Errorf("创建临时文件失败: %w", err)
	}
	tmpName := tmp.Name()
	defer func() {
		_ = os.Remove(tmpName)
	}()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		// Windows 上 chmod 语义有限，忽略失败。
		_ = err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("写入 %s 失败: %w", filepath.Base(path), err)
	}
	return nil
}

// Exists 报告路径是否存在。
func Exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
