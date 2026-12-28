package bilibili

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

const (
	maxFollows    = 8
	maxSeen       = 128
	latestCount   = 5
	updatesCount  = 3
	lookupTimeout = 13 * time.Second
)

var (
	chinaTime  = time.FixedZone("北京时间", 8*60*60)
	errNoWrite = errors.New("关注记录无变化")
)

type userState struct {
	Follows []followedUP `json:"follows,omitempty"`
}

type followedUP struct {
	UID     string           `json:"uid"`
	Floor   int64            `json:"floor"`
	Seen    map[string]int64 `json:"seen,omitempty"`
	Pending []dynamic        `json:"pending,omitempty"`
}

func (s userState) index(uid string) int {
	return slices.IndexFunc(s.Follows, func(up followedUP) bool { return up.UID == uid })
}

func (w *Watcher) latest(ctx context.Context, uid string, _ plugin.Scope) (plugin.Result, error) {
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	items, err := w.fetch(ctx, uid)
	if err != nil {
		return plugin.Result{}, err
	}
	var out strings.Builder
	fmt.Fprintf(&out, "UP 主 %s · 最新公开动态（北京时间）", uid)
	if len(items) == 0 {
		out.WriteString("\n当前数据源没有返回可见动态。")
	}
	for _, entry := range items[:min(len(items), latestCount)] {
		writeDynamic(&out, entry)
	}
	return plugin.Result{Text: out.String()}, nil
}

func (w *Watcher) follow(ctx context.Context, uid string, scope plugin.Scope) (plugin.Result, error) {
	release, err := w.beginPersonal(scope)
	if err != nil {
		return plugin.Result{}, err
	}
	defer release()
	state, err := w.store.Load(scope)
	if err != nil {
		return plugin.Result{}, err
	}
	if state.index(uid) >= 0 {
		return plugin.Result{Text: "你已经在插件内关注这个 UP 主，原有更新记录保持不变。"}, nil
	}
	if len(state.Follows) >= maxFollows {
		return plugin.Result{}, fmt.Errorf("最多关注 %d 位 UP 主，请先用 /bili_unfollow 移除一位", maxFollows)
	}
	lookupCtx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	started := time.Now().Unix()
	items, err := w.fetch(lookupCtx, uid)
	if err != nil {
		return plugin.Result{}, err
	}
	up := newFollow(uid, items, started)
	if err := w.store.Update(scope, func(state *userState) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		state.Follows = append(state.Follows, up)
		return nil
	}); err != nil {
		return plugin.Result{}, err
	}
	if w.subscribeCreator(ctx, uid, items, started) {
		return plugin.Result{Text: fmt.Sprintf("已在插件内关注 UP 主 %s。首次查询仅建立基线，有新动态时会自动推送提醒（随时可用 /mute 退订），也可以用 /bili_updates 手动查看。", uid)}, nil
	}
	return plugin.Result{Text: fmt.Sprintf("已在插件内关注 UP 主 %s。首次查询仅建立基线，不报告已有动态；用 /bili_updates 手动查看新增，不会主动推送。", uid)}, nil
}

func (w *Watcher) list(_ context.Context, _ string, scope plugin.Scope) (plugin.Result, error) {
	state, err := w.store.Load(scope)
	if err != nil {
		return plugin.Result{}, err
	}
	if len(state.Follows) == 0 {
		return plugin.Result{Text: "你还没有在插件内关注 UP 主。用 /bili_follow UID 添加。"}, nil
	}
	var out strings.Builder
	fmt.Fprintf(&out, "插件内关注（%d/%d）：", len(state.Follows), maxFollows)
	for _, up := range state.Follows {
		fmt.Fprintf(&out, "\n- [UP 主 %s](<https://space.bilibili.com/%s/dynamic>)", up.UID, up.UID)
	}
	return plugin.Result{Text: out.String()}, nil
}

func (w *Watcher) unfollow(ctx context.Context, uid string, scope plugin.Scope) (plugin.Result, error) {
	release, err := w.beginPersonal(scope)
	if err != nil {
		return plugin.Result{}, err
	}
	defer release()
	err = w.store.Update(scope, func(state *userState) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		i := state.index(uid)
		if i < 0 {
			return errNoWrite
		}
		state.Follows = slices.Delete(state.Follows, i, i+1)
		return nil
	})
	if errors.Is(err, errNoWrite) {
		return plugin.Result{Text: "你没有在插件内关注这个 UP 主。"}, nil
	}
	if err != nil {
		return plugin.Result{}, err
	}
	w.unsubscribeCreator(ctx, uid)
	return plugin.Result{Text: fmt.Sprintf("已取消插件内对 UP 主 %s 的关注。", uid)}, nil
}

func (w *Watcher) updates(ctx context.Context, uid string, scope plugin.Scope) (plugin.Result, error) {
	release, err := w.beginPersonal(scope)
	if err != nil {
		return plugin.Result{}, err
	}
	defer release()
	state, err := w.store.Load(scope)
	if err != nil {
		return plugin.Result{}, err
	}
	if len(state.Follows) == 0 {
		return plugin.Result{Text: "你还没有在插件内关注 UP 主。用 /bili_follow UID 添加。"}, nil
	}
	start, end := 0, len(state.Follows)
	if uid != "" {
		start = state.index(uid)
		if start < 0 {
			return plugin.Result{Text: "你没有在插件内关注这个 UP 主。"}, nil
		}
		end = start + 1
	}

	// 先读已有未读队列。队列为空的 UP 才重新联网；每条成功读取的动态可分页返回，
	// 即使随后从上游列表消失，也不会被本次输出上限吞掉。
	type lookup struct {
		items []dynamic
		err   error
	}
	var results [maxFollows]lookup
	lookupCtx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	var group sync.WaitGroup
	for i := start; i < end; i++ {
		if len(state.Follows[i].Pending) == 0 {
			group.Go(func() {
				results[i].items, results[i].err = w.fetch(lookupCtx, state.Follows[i].UID)
			})
		}
	}
	group.Wait()
	if err := ctx.Err(); err != nil {
		return plugin.Result{}, err
	}

	var out strings.Builder
	out.WriteString("动态更新（北京时间）")
	err = w.store.Update(scope, func(state *userState) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		changed := false
		for i := start; i < end; i++ {
			up := &state.Follows[i]
			result := results[i]
			fmt.Fprintf(&out, "\n\nUP 主 %s：", up.UID)
			if result.err != nil {
				if errors.Is(result.err, context.DeadlineExceeded) {
					out.WriteString("查询繁忙，请稍后再试；未更改更新记录。")
				} else {
					fmt.Fprintf(&out, "%s；未更改更新记录。", result.err)
				}
				continue
			}
			up.enqueue(result.items)
			if len(up.Pending) == 0 {
				out.WriteString("近期可见范围内没有发现新增动态。")
				continue
			}
			count := min(len(up.Pending), updatesCount)
			for _, entry := range up.Pending[:count] {
				writeDynamic(&out, entry)
			}
			up.Pending = up.Pending[count:]
			if len(up.Pending) > 0 {
				fmt.Fprintf(&out, "\n\n还有 %d 条已查到的未读动态，再用 /bili_updates %s 查看。", len(up.Pending), up.UID)
			}
			changed = true
		}
		if !changed {
			return errNoWrite
		}
		return nil
	})
	if err != nil && !errors.Is(err, errNoWrite) {
		return plugin.Result{}, err
	}
	return plugin.Result{Text: out.String()}, nil
}

func (w *Watcher) beginPersonal(scope plugin.Scope) (func(), error) {
	key := [2]string{scope.SiteID, scope.Speaker}
	w.activeMu.Lock()
	if _, exists := w.active[key]; exists {
		w.activeMu.Unlock()
		return nil, errors.New("你已有一个关注操作正在处理，请稍后再试")
	}
	if w.active == nil {
		w.active = make(map[[2]string]struct{})
	}
	w.active[key] = struct{}{}
	w.activeMu.Unlock()
	return func() {
		w.activeMu.Lock()
		delete(w.active, key)
		w.activeMu.Unlock()
	}, nil
}

func newFollow(uid string, items []dynamic, started int64) followedUP {
	up := followedUP{UID: uid, Floor: started}
	if len(items) == 0 {
		return up
	}
	// 只在首次关注设立时间基线。之后不以最后一次看到的最新时间过滤乱序动态。
	up.Floor = items[0].When
	up.Seen = make(map[string]int64, len(items))
	for _, entry := range items {
		up.Seen[entry.ID] = entry.When
	}
	return up
}

func (up *followedUP) enqueue(items []dynamic) {
	for _, entry := range slices.Backward(items) {
		if entry.When < up.Floor || up.Seen[entry.ID] != 0 {
			continue
		}
		if up.Seen == nil {
			up.Seen = make(map[string]int64)
		}
		up.Seen[entry.ID] = entry.When
		up.Pending = append(up.Pending, entry)
	}
	if len(up.Seen) > maxSeen {
		// 窗口超限时丢弃最老的时间段，而不是丢 ID 后把旧动态误报为新增。
		dates := make([]int64, 0, len(up.Seen))
		for _, date := range up.Seen {
			dates = append(dates, date)
		}
		slices.Sort(dates)
		cutoff := dates[len(dates)-maxSeen-1]
		for id, date := range up.Seen {
			if date <= cutoff {
				delete(up.Seen, id)
			}
		}
		up.Floor = max(up.Floor, cutoff+1)
	}
}

func writeDynamic(out *strings.Builder, entry dynamic) {
	if entry.Kind != "" {
		fmt.Fprintf(out, "\n\n[%s] ", entry.Kind)
	} else {
		out.WriteString("\n\n")
	}
	out.WriteString(time.Unix(entry.When, 0).In(chinaTime).Format("2006-01-02 15:04:05"))
	if entry.Title != "" {
		fmt.Fprintf(out, "\n%s", entry.Title)
	}
	if entry.Summary != "" && entry.Summary != entry.Title {
		fmt.Fprintf(out, "\n%s", entry.Summary)
	}
	fmt.Fprintf(out, "\n[查看 B 站动态](<%s%s>)", dynamicPage, entry.ID)
}
