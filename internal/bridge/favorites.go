package bridge

import (
	"github.com/xywendz/terminal-fly/internal/app"
	"github.com/xywendz/terminal-fly/internal/domain"
	"github.com/xywendz/terminal-fly/internal/platform/store"
)

// ListFavorites 返回收藏目录树与命令。
func (b *Bridge) ListFavorites() (store.FavoritesDoc, error) {
	doc, err := b.app.ListFavorites()
	if err != nil {
		return doc, fail(err)
	}
	return doc, nil
}

// SaveCommand 新增或更新收藏命令。
func (b *Bridge) SaveCommand(in app.CommandInput) (domain.Command, error) {
	out, err := b.app.SaveCommand(in)
	if err != nil {
		return domain.Command{}, fail(err)
	}
	return out, nil
}

// DeleteCommand 删除收藏命令。
func (b *Bridge) DeleteCommand(id string) error {
	return fail(b.app.DeleteCommand(id))
}

// TouchCommand 记录一次收藏使用。
func (b *Bridge) TouchCommand(id string) error {
	return fail(b.app.TouchCommand(id))
}

// MoveCommand 把收藏移动到指定目录（folderID 为空表示根目录）。
func (b *Bridge) MoveCommand(id, folderID string) error {
	return fail(b.app.MoveCommand(id, folderID))
}

// CreateFolder 创建收藏目录。
func (b *Bridge) CreateFolder(name, parentID string) (domain.Folder, error) {
	f, err := b.app.CreateFolder(name, parentID)
	if err != nil {
		return domain.Folder{}, fail(err)
	}
	return f, nil
}

// RenameFolder 重命名收藏目录。
func (b *Bridge) RenameFolder(id, name string) error {
	return fail(b.app.RenameFolder(id, name))
}

// DeleteFolderResult 是删除目录的结果。
type DeleteFolderResult struct {
	MovedCommands int `json:"moved_commands"`
}

// DeleteFolder 递归删除目录，返回被移动到根目录的命令数。
func (b *Bridge) DeleteFolder(id string) (DeleteFolderResult, error) {
	moved, err := b.app.DeleteFolder(id)
	if err != nil {
		return DeleteFolderResult{}, fail(err)
	}
	return DeleteFolderResult{MovedCommands: moved}, nil
}

// ListHistory 返回命令历史。
func (b *Bridge) ListHistory(keyword string, limit int) ([]domain.HistoryEntry, error) {
	items, err := b.app.ListHistory(keyword, limit)
	if err != nil {
		return nil, fail(err)
	}
	return items, nil
}

// ListHistoryPage 返回一页命令历史，供前端滚动加载。
func (b *Bridge) ListHistoryPage(keyword string, offset, limit int) (app.HistoryPage, error) {
	page, err := b.app.ListHistoryPage(keyword, offset, limit)
	if err != nil {
		return app.HistoryPage{}, fail(err)
	}
	return page, nil
}

// RecordCommand 记录一条命令历史。
func (b *Bridge) RecordCommand(in app.RecordInput) (domain.HistoryEntry, error) {
	entry, err := b.app.RecordCommand(in)
	if err != nil {
		return domain.HistoryEntry{}, fail(err)
	}
	return entry, nil
}

// DeleteHistory 删除单条历史。
func (b *Bridge) DeleteHistory(id string) error {
	return fail(b.app.DeleteHistory(id))
}

// ClearHistory 清空历史。
func (b *Bridge) ClearHistory() error {
	return fail(b.app.ClearHistory())
}

// GetHistoryStats 返回历史统计。
func (b *Bridge) GetHistoryStats() (app.HistoryStats, error) {
	stats, err := b.app.GetHistoryStats()
	if err != nil {
		return stats, fail(err)
	}
	return stats, nil
}
