// Package personal 按网站和说话人保存插件数据。聊天室的 Owner 不能用来区分群成员。
package personal

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

// Store 为每个用户保存一份独立的 JSON，未保存时返回 T 的零值。
type Store[T any] struct {
	mu  sync.RWMutex
	dir string
}

func (s *Store[T]) Init(_ context.Context, _ *plugin.Host, p plugin.InitializeParams) error {
	if p.DataDir == "" {
		return errors.New("缺少插件数据目录")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dir = p.DataDir
	return nil
}

func (s *Store[T]) read(scope plugin.Scope, value *T) (string, error) {
	if strings.TrimSpace(scope.SiteID) == "" || strings.TrimSpace(scope.Speaker) == "" {
		return "", errors.New("无法识别当前用户，请登录后再试")
	}
	if s.dir == "" {
		return "", errors.New("插件数据目录尚未就绪")
	}
	key, _ := json.Marshal([2]string{scope.SiteID, scope.Speaker})
	path := filepath.Join(s.dir, fmt.Sprintf("%x.json", sha256.Sum256(key)))
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return path, nil
	}
	if err != nil || json.Unmarshal(data, value) != nil {
		return "", errors.New("无法读取个人记录，请联系管理员检查插件数据")
	}
	return path, nil
}

func (s *Store[T]) Load(scope plugin.Scope) (T, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var value T
	_, err := s.read(scope, &value)
	return value, err
}

// Update 将读、修改和替换串行化。回调只做本地修改，返回错误则保留原记录。
func (s *Store[T]) Update(scope plugin.Scope, change func(*T) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var value T
	path, err := s.read(scope, &value)
	if err != nil {
		return err
	}
	if err := change(&value); err != nil {
		return err
	}
	data, err := json.Marshal(value)
	if err != nil {
		return errors.New("无法编码个人记录")
	}
	if os.WriteFile(path+".new", data, 0o600) != nil || os.Rename(path+".new", path) != nil {
		os.Remove(path + ".new")
		return errors.New("无法保存个人记录，请联系管理员检查插件数据目录")
	}
	return nil
}
