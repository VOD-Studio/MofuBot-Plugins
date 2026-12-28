package bilibili

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

const (
	pollScheduleID     = "bili-poll"
	pollIntervalSec    = 1800
	maxTrackedCreators = 20
	maxPublishPerTick  = 3
)

type trackedStore struct {
	Creators map[string]followedUP `json:"creators,omitempty"`
}

func (w *Watcher) autoNotify() bool {
	return w.host != nil && w.notifyReady
}

func (w *Watcher) trackedFile() string {
	if w.dataDir == "" {
		return ""
	}
	return filepath.Join(w.dataDir, "notify_creators.json")
}

func (w *Watcher) loadTracked() (trackedStore, error) {
	path := w.trackedFile()
	if path == "" {
		return trackedStore{}, nil
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return trackedStore{Creators: map[string]followedUP{}}, nil
	}
	if err != nil {
		return trackedStore{}, err
	}
	var st trackedStore
	if err := json.Unmarshal(raw, &st); err != nil {
		return trackedStore{}, err
	}
	if st.Creators == nil {
		st.Creators = map[string]followedUP{}
	}
	return st, nil
}

func (w *Watcher) saveTracked(st trackedStore) error {
	path := w.trackedFile()
	if path == "" {
		return nil
	}
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	tmp := path + ".new"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (w *Watcher) subscribeCreator(ctx context.Context, uid string, items []dynamic, started int64) bool {
	if !w.autoNotify() {
		return false
	}
	if err := w.host.NotifySubscribe(ctx, plugin.NotifySubscribeParams{
		Topic:    "bili:" + uid,
		Category: "bili",
	}); err != nil {
		return false
	}
	w.trackMu.Lock()
	st, err := w.loadTracked()
	if err == nil {
		if _, exists := st.Creators[uid]; !exists && len(st.Creators) < maxTrackedCreators {
			st.Creators[uid] = newFollow(uid, items, started)
			_ = w.saveTracked(st)
		}
	}
	w.trackMu.Unlock()
	_, _ = w.host.SetSchedule(ctx, plugin.ScheduleSpec{
		ID:              pollScheduleID,
		Scope:           plugin.PerPlugin,
		Kind:            plugin.ScheduleInterval,
		IntervalSeconds: pollIntervalSec,
		Timezone:        "Asia/Shanghai",
		Misfire:         plugin.MisfireSkip,
	})
	return true
}

func (w *Watcher) unsubscribeCreator(ctx context.Context, uid string) {
	if !w.autoNotify() {
		return
	}
	_ = w.host.NotifyUnsubscribe(ctx, plugin.NotifyUnsubscribeParams{
		Topic: "bili:" + uid,
	})
}

// HandleSchedule 按定时计划轮询已追踪的公开 UP 主动态，并通过宿主通知主题扇出。
// 仅存放公开 UP 主 UID 与公开动态基线，绝不读取或暴露任何个人关注列表。
func (w *Watcher) HandleSchedule(ctx context.Context, in plugin.ScheduleFireParams) error {
	if in.ID != pollScheduleID || !w.autoNotify() {
		return nil
	}
	w.trackMu.Lock()
	st, err := w.loadTracked()
	w.trackMu.Unlock()
	if err != nil || len(st.Creators) == 0 {
		return err
	}
	uids := make([]string, 0, len(st.Creators))
	for uid := range st.Creators {
		uids = append(uids, uid)
	}
	slices.Sort(uids)
	changed := false
	for _, uid := range uids {
		if ctx.Err() != nil {
			break
		}
		lookupCtx, cancel := context.WithTimeout(ctx, lookupTimeout)
		items, fetchErr := w.fetch(lookupCtx, uid)
		cancel()
		if fetchErr != nil {
			continue
		}
		up := st.Creators[uid]
		before := len(up.Pending)
		up.enqueue(items)
		if len(up.Pending) == 0 {
			if before != 0 {
				st.Creators[uid] = up
				changed = true
			}
			continue
		}
		count := min(len(up.Pending), maxPublishPerTick)
		for _, entry := range up.Pending[:count] {
			var body strings.Builder
			fmt.Fprintf(&body, "关注的 B 站 UP 主 %s 发布了新动态（北京时间）", uid)
			writeDynamic(&body, entry)
			_, _ = w.host.NotifyPublish(ctx, plugin.NotifyPublishParams{
				Topic:          "bili:" + uid,
				Category:       "bili",
				IdempotencyKey: "bili:" + uid + ":" + entry.ID,
				Text:           body.String(),
			})
		}
		up.Pending = up.Pending[count:]
		st.Creators[uid] = up
		changed = true
	}
	if changed {
		w.trackMu.Lock()
		err = w.saveTracked(st)
		w.trackMu.Unlock()
		return err
	}
	return nil
}
