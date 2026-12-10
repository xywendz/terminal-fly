package app

import (
	"sort"
	"strings"

	"github.com/xywendz/terminal-fly/internal/domain"
	"github.com/xywendz/terminal-fly/internal/platform/store"
)

// ListFavorites 返回完整的收藏文档（目录 + 命令）。
func (a *App) ListFavorites() (store.FavoritesDoc, error) {
	doc, err := a.favs.Load()
	if err != nil {
		return doc, err
	}
	sort.SliceStable(doc.Folders, func(i, j int) bool {
		if doc.Folders[i].ParentID != doc.Folders[j].ParentID {
			return doc.Folders[i].ParentID < doc.Folders[j].ParentID
		}
		if doc.Folders[i].Sort != doc.Folders[j].Sort {
			return doc.Folders[i].Sort < doc.Folders[j].Sort
		}
		return strings.ToLower(doc.Folders[i].Name) < strings.ToLower(doc.Folders[j].Name)
	})
	sort.SliceStable(doc.Commands, func(i, j int) bool {
		return doc.Commands[i].UsageCount > doc.Commands[j].UsageCount
	})
	return doc, nil
}

// CommandInput 是收藏命令的入参。
//
// 与 HostDraft 同理：不接收 CreatedAt / UpdatedAt / LastUsedAt / UsageCount，
// 这些由服务端维护。前端传空字符串的时间字段会让 Wails 的 time.Time 解码失败。
type CommandInput struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Command     string   `json:"command"`
	Description string   `json:"description"`
	FolderID    string   `json:"folder_id"`
	HostID      string   `json:"host_id"`
	Tags        []string `json:"tags"`
}

// SaveCommand 新增或更新收藏命令。
func (a *App) SaveCommand(in CommandInput) (domain.Command, error) {
	cmd := domain.Command{
		ID:          in.ID,
		Name:        strings.TrimSpace(in.Name),
		Command:     strings.TrimSpace(in.Command),
		Description: in.Description,
		FolderID:    in.FolderID,
		HostID:      in.HostID,
		Tags:        in.Tags,
	}
	if cmd.Name == "" {
		return domain.Command{}, domain.NewError(domain.CodeInvalid, "收藏名称不能为空", nil)
	}
	if cmd.Command == "" {
		return domain.Command{}, domain.NewError(domain.CodeInvalid, "命令内容不能为空", nil)
	}

	doc, err := a.favs.Load()
	if err != nil {
		return domain.Command{}, err
	}
	// 同目录内名称唯一，避免出现两个"查看磁盘"。
	for _, c := range doc.Commands {
		if c.ID != cmd.ID && c.FolderID == cmd.FolderID && strings.EqualFold(c.Name, cmd.Name) {
			return domain.Command{}, domain.Errorf(domain.CodeConflict, "该目录下已存在同名收藏: %s", cmd.Name)
		}
	}
	if cmd.FolderID != "" && !folderExists(doc.Folders, cmd.FolderID) {
		return domain.Command{}, domain.NewError(domain.CodeNotFound, "目标目录不存在", nil)
	}

	nowTime := now()
	if cmd.ID == "" {
		cmd.ID = newID("cmd")
		cmd.CreatedAt = nowTime
	} else {
		found := false
		for i := range doc.Commands {
			if doc.Commands[i].ID == cmd.ID {
				cmd.CreatedAt = doc.Commands[i].CreatedAt
				cmd.UsageCount = doc.Commands[i].UsageCount
				cmd.LastUsedAt = doc.Commands[i].LastUsedAt
				found = true
				break
			}
		}
		if !found {
			return domain.Command{}, domain.Errorf(domain.CodeNotFound, "收藏不存在: %s", cmd.ID)
		}
	}
	cmd.UpdatedAt = nowTime

	replaced := false
	for i := range doc.Commands {
		if doc.Commands[i].ID == cmd.ID {
			doc.Commands[i] = cmd
			replaced = true
			break
		}
	}
	if !replaced {
		doc.Commands = append(doc.Commands, cmd)
	}
	if err := a.saveFavorites(doc); err != nil {
		return domain.Command{}, err
	}
	return cmd, nil
}

// DeleteCommand 删除收藏命令。
func (a *App) DeleteCommand(id string) error {
	doc, err := a.favs.Load()
	if err != nil {
		return err
	}
	for i := range doc.Commands {
		if doc.Commands[i].ID == id {
			doc.Commands = append(doc.Commands[:i], doc.Commands[i+1:]...)
			a.sync.RecordDeletion(domain.SyncTombCommand, id)
			return a.saveFavorites(doc)
		}
	}
	return domain.Errorf(domain.CodeNotFound, "收藏不存在: %s", id)
}

// TouchCommand 记录一次使用（用于排序）。
func (a *App) TouchCommand(id string) error {
	doc, err := a.favs.Load()
	if err != nil {
		return err
	}
	for i := range doc.Commands {
		if doc.Commands[i].ID == id {
			doc.Commands[i].UsageCount++
			doc.Commands[i].LastUsedAt = now()
			return a.saveFavorites(doc)
		}
	}
	return nil
}

// MoveCommand 把命令移动到另一个目录（folderID 为空表示根目录）。
func (a *App) MoveCommand(id, folderID string) error {
	doc, err := a.favs.Load()
	if err != nil {
		return err
	}
	if folderID != "" && !folderExists(doc.Folders, folderID) {
		return domain.NewError(domain.CodeNotFound, "目标目录不存在", nil)
	}
	for i := range doc.Commands {
		if doc.Commands[i].ID == id {
			doc.Commands[i].FolderID = folderID
			doc.Commands[i].UpdatedAt = now()
			return a.saveFavorites(doc)
		}
	}
	return domain.Errorf(domain.CodeNotFound, "收藏不存在: %s", id)
}

// CreateFolder 创建收藏目录。
func (a *App) CreateFolder(name, parentID string) (domain.Folder, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return domain.Folder{}, domain.NewError(domain.CodeInvalid, "目录名称不能为空", nil)
	}
	doc, err := a.favs.Load()
	if err != nil {
		return domain.Folder{}, err
	}
	if parentID != "" && !folderExists(doc.Folders, parentID) {
		return domain.Folder{}, domain.NewError(domain.CodeNotFound, "上级目录不存在", nil)
	}
	for _, f := range doc.Folders {
		if f.ParentID == parentID && strings.EqualFold(f.Name, name) {
			return domain.Folder{}, domain.Errorf(domain.CodeConflict, "同级目录下已存在: %s", name)
		}
	}
	maxSort := 0
	for _, f := range doc.Folders {
		if f.ParentID == parentID && f.Sort > maxSort {
			maxSort = f.Sort
		}
	}
	folder := domain.Folder{
		ID:        newID("dir"),
		Name:      name,
		ParentID:  parentID,
		Sort:      maxSort + 1,
		CreatedAt: now(),
	}
	doc.Folders = append(doc.Folders, folder)
	if err := a.saveFavorites(doc); err != nil {
		return domain.Folder{}, err
	}
	return folder, nil
}

// RenameFolder 重命名目录。
func (a *App) RenameFolder(id, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return domain.NewError(domain.CodeInvalid, "目录名称不能为空", nil)
	}
	doc, err := a.favs.Load()
	if err != nil {
		return err
	}
	for i := range doc.Folders {
		if doc.Folders[i].ID == id {
			doc.Folders[i].Name = name
			return a.saveFavorites(doc)
		}
	}
	return domain.Errorf(domain.CodeNotFound, "目录不存在: %s", id)
}

// DeleteFolder 递归删除目录；其中的命令会被移动到根目录而不是一并删除，
// 避免误删用户长期积累的命令。
func (a *App) DeleteFolder(id string) (movedCommands int, err error) {
	doc, err := a.favs.Load()
	if err != nil {
		return 0, err
	}
	doomed := map[string]struct{}{id: {}}
	changed := true
	for changed {
		changed = false
		for _, f := range doc.Folders {
			if _, ok := doomed[f.ParentID]; ok {
				if _, self := doomed[f.ID]; !self {
					doomed[f.ID] = struct{}{}
					changed = true
				}
			}
		}
	}
	if _, ok := doomed[id]; !ok {
		return 0, domain.Errorf(domain.CodeNotFound, "目录不存在: %s", id)
	}

	kept := doc.Folders[:0]
	for _, f := range doc.Folders {
		if _, dead := doomed[f.ID]; !dead {
			kept = append(kept, f)
		}
	}
	doc.Folders = kept

	// 目录里被递归删除的每一层都要留墓碑，否则另一台设备只看到命令被移走、目录还活着。
	for id := range doomed {
		a.sync.RecordDeletion(domain.SyncTombFolder, id)
	}

	for i := range doc.Commands {
		if _, dead := doomed[doc.Commands[i].FolderID]; dead {
			doc.Commands[i].FolderID = ""
			movedCommands++
		}
	}
	if err := a.saveFavorites(doc); err != nil {
		return 0, err
	}
	return movedCommands, nil
}

func folderExists(folders []domain.Folder, id string) bool {
	for _, f := range folders {
		if f.ID == id {
			return true
		}
	}
	return false
}
