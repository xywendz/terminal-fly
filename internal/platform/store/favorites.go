package store

import (
	"sync"

	"github.com/xywendz/terminal-fly/internal/domain"
	"github.com/xywendz/terminal-fly/internal/platform/jsonfile"
)

// FavoritesDoc 是收藏文件的根结构：目录树与命令分开存，删除目录时可保留命令。
type FavoritesDoc struct {
	Folders  []domain.Folder  `json:"folders"`
	Commands []domain.Command `json:"commands"`
}

// FavoritesStore 持久化命令收藏与目录。
type FavoritesStore struct {
	path string
	mu   sync.Mutex
}

// NewFavoritesStore 创建收藏存储。
func NewFavoritesStore(path string) *FavoritesStore {
	return &FavoritesStore{path: path}
}

// Load 读取收藏文档。
func (s *FavoritesStore) Load() (FavoritesDoc, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	doc := FavoritesDoc{Folders: []domain.Folder{}, Commands: []domain.Command{}}
	if _, err := jsonfile.Read(s.path, &doc); err != nil {
		return doc, err
	}
	if doc.Folders == nil {
		doc.Folders = []domain.Folder{}
	}
	if doc.Commands == nil {
		doc.Commands = []domain.Command{}
	}
	return doc, nil
}

// Save 写入收藏文档。
func (s *FavoritesStore) Save(doc FavoritesDoc) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if doc.Folders == nil {
		doc.Folders = []domain.Folder{}
	}
	if doc.Commands == nil {
		doc.Commands = []domain.Command{}
	}
	return jsonfile.Write(s.path, doc)
}
