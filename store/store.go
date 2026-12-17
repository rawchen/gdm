package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"GDM/models"
)

// Store 负责下载任务与线程状态的持久化（JSON 文件）
type Store struct {
	mu   sync.Mutex
	path string
}

// New 创建 Store，path 为状态文件路径
func New(path string) *Store {
	return &Store{path: path}
}

// DefaultPath 返回默认状态文件路径
func DefaultPath() string {
	return filepath.Join(configDir(), "state.json")
}

func configDir() string {
	base, err := os.UserConfigDir()
	if err != nil {
		base, err = os.UserHomeDir()
		if err != nil {
			return "."
		}
	}
	return filepath.Join(base, "GDM")
}

type stateFile struct {
	Version int            `json:"version"`
	Tasks   []*models.Task `json:"tasks"`
}

// Save 原子写入任务状态
func (s *Store) Save(tasks []*models.Task) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(stateFile{Version: 1, Tasks: tasks}, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// Load 读取任务状态，文件不存在时返回空列表
func (s *Store) Load() ([]*models.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var sf stateFile
	if err := json.Unmarshal(data, &sf); err != nil {
		return nil, err
	}
	return sf.Tasks, nil
}
