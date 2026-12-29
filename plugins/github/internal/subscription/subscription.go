package subscription

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
)

var (
	// ErrRepository 表示仓库已经不在设置里。
	ErrRepository = errors.New("这个仓库已经去掉了")
	// ErrTarget 表示所选聊天室不能用来绑定或接收通知。
	ErrTarget = errors.New("不能选这个聊天室")
)

// Key 标识一个聊天室对一个仓库的订阅，不随订阅重建而改变。
func Key(v issue.Notice) string { return issue.Key(v.Room) + "|" + v.Repo }

// Find 按 Key 找出订阅。
func Find(s issue.Settings, key string) (issue.Notice, bool) {
	i := index(s.Notices, key)
	if i < 0 {
		return issue.Notice{}, false
	}
	return s.Notices[i], true
}

// Stamp 给当前订阅状态生成确认指纹，不在确认参数中带上订阅原文。
func Stamp(v issue.Notice) string {
	raw, err := json.Marshal(v) // 与已保存的内容一致，并按键排序映射。
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Save 在设置更新闭包内保存已校验的选择。绑定时只追加，不取消任何已有订阅。
func Save(s *issue.Settings, room plugin.ChatRoom, repo string, on []string, digest int, bind bool, now time.Time, version string) error {
	if !slices.Contains(s.Repos, repo) {
		return ErrRepository
	}
	if !selectable(room, bind) {
		return ErrTarget
	}

	roomKey := issue.Key(room.RoomRef)
	if bind {
		if repos := s.Rooms[roomKey]; !slices.Contains(repos, repo) {
			if s.Rooms == nil {
				s.Rooms = make(map[string][]string)
			}
			s.Rooms[roomKey] = append(repos, repo)
		}
		if len(on) == 0 && digest < 0 {
			return nil
		}
	}

	v := issue.Notice{ID: version, Room: room.RoomRef, Name: room.Name, Direct: room.Direct, Repo: repo, Digest: digest}
	previous := issue.Notice{Digest: -1}
	i := index(s.Notices, roomKey+"|"+repo)
	if i >= 0 {
		previous = s.Notices[i]
		v.ID = previous.ID
	}
	if bind {
		v.On = slices.Clip(previous.On)
		for _, kind := range on {
			if !slices.Contains(v.On, kind) {
				v.On = append(v.On, kind)
			}
		}
		if digest < 0 {
			v.Digest = previous.Digest
		}
	} else {
		v.On = slices.Clone(on)
	}

	v.Since = make(map[string]time.Time)
	v.Versions = make(map[string]string)
	record := func(kind string, wasOn bool) {
		if !wasOn {
			v.Since[kind], v.Versions[kind] = now, version
			return
		}
		if since, ok := previous.Since[kind]; ok {
			v.Since[kind] = since
		}
		if ver, ok := previous.Versions[kind]; ok {
			v.Versions[kind] = ver
		}
	}
	for _, kind := range v.On {
		record(kind, slices.Contains(previous.On, kind))
	}
	if v.Digest >= 0 {
		record(issue.OnDigest, previous.Digest >= 0)
	}
	if i >= 0 {
		s.Notices[i] = v
	} else {
		s.Notices = append(s.Notices, v)
	}
	return nil
}

// Stop 取消一个订阅，不改变聊天室已有的仓库绑定。
func Stop(s *issue.Settings, key string) {
	s.Notices = slices.DeleteFunc(s.Notices, func(v issue.Notice) bool { return Key(v) == key })
}

func index(notices []issue.Notice, key string) int {
	return slices.IndexFunc(notices, func(v issue.Notice) bool { return Key(v) == key })
}
