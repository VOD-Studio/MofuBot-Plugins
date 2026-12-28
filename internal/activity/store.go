// Package activity 管理自带插件的小型活动存档，每个网站的每个聊天室或用户一份。
package activity

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

// Store 由一个插件进程独占，Dir 是宿主分配给它的数据目录。
type Store[T any] struct {
	Dir string
	mu  sync.Mutex
}

// Do 串行处理读改写。未提交的改动和写盘失败的结果都不对外可见。
func (s *Store[T]) Do(scope plugin.Scope, f func(*T) (reply string, changed bool, err error)) (plugin.Result, error) {
	if scope.SiteID == "" || scope.Owner == "" {
		return plugin.Result{}, errors.New("无法确定当前网站或对话")
	}
	key, _ := json.Marshal([2]string{scope.SiteID, scope.Owner})
	file := filepath.Join(s.Dir, fmt.Sprintf("%x.json", sha256.Sum256(key)))
	s.mu.Lock()
	defer s.mu.Unlock()
	var state T
	raw, err := os.ReadFile(file)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil || json.Unmarshal(raw, &state) != nil:
		return plugin.Result{}, errors.New("读不到活动记录，请联系管理员检查存档")
	}
	reply, changed, err := f(&state)
	if err != nil {
		return plugin.Result{}, err
	}
	if changed {
		data, err := json.Marshal(&state)
		if err != nil || os.WriteFile(file+".new", data, 0o600) != nil || os.Rename(file+".new", file) != nil {
			return plugin.Result{}, errors.New("活动记录没有保存，请联系管理员检查数据目录")
		}
	}
	return plugin.Result{Text: reply}, nil
}

// Each 依次读取全部存档，只能查看。文件名是散列，看不出是哪个网站和对话；读不到的跳过。
func (s *Store[T]) Each(f func(*T)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	files, err := filepath.Glob(filepath.Join(s.Dir, "*.json"))
	for _, file := range files {
		var state T
		if raw, err := os.ReadFile(file); err == nil && json.Unmarshal(raw, &state) == nil { // #nosec G304 -- 只读插件自己的数据目录
			f(&state)
		}
	}
	return err
}
