package follow

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
)

const (
	// ScheduleID 是定时查看进展的任务。
	ScheduleID = "follow"
	every      = 10 * time.Minute
	// watchFor 是提交以后跟多久，releaseFor 是关闭以后等新版多久。
	watchFor, releaseFor = 180 * 24 * time.Hour, 60 * 24 * time.Hour
)

// watch 记着一份提交过的 issue 看到了哪里，键是草稿的编号。
type watch struct {
	State string    `json:"state"`
	Since time.Time `json:"since"`
	// Closed 是解决的时间。旧记录可能把未知原因的关闭当成解决；没有 Reason 不据此找修复版。
	Closed  time.Time `json:"closed,omitzero"`
	Reason  string    `json:"reason,omitempty"`
	Shipped bool      `json:"shipped,omitempty"`
	Muted   bool      `json:"muted,omitempty"`
	Pending *delivery `json:"pending,omitempty"`
}

var watches = plugin.Collection[watch]{Name: "watches", Scope: plugin.PerPlugin}

// Arrange 登记定时任务，启动后只登记一次。没有定时权限时返回错误。
func (f *Follow) Arrange(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.arranged {
		return nil
	}
	_, err := f.host.SetSchedule(ctx, plugin.ScheduleSpec{ID: ScheduleID, Scope: plugin.PerPlugin, Kind: plugin.ScheduleInterval, IntervalSeconds: int(every / time.Second), Misfire: plugin.MisfireRunOnce})
	f.arranged = err == nil
	return err
}

// Check 看一遍提交过的 issue 有没有进展，告诉反馈的人。
func (f *Follow) Check(ctx context.Context) error {
	if !f.poll.TryLock() {
		return nil
	}
	defer f.poll.Unlock()
	if err := f.sweep(ctx); err != nil {
		return err
	}
	set, err := f.Desk.Settings(ctx)
	if err != nil || set.Silent {
		return err
	}
	all, err := f.Desk.All(ctx)
	if err != nil {
		return err
	}
	repos := map[string][]issue.Draft{}
	for _, d := range all {
		if watching(set, d) && f.Desk.Now().Sub(d.Updated) < watchFor {
			repos[d.Repo] = append(repos[d.Repo], d)
		}
	}
	var errs []error
	for repo, list := range repos {
		if err := f.look(ctx, repo, list); err != nil {
			errs = append(errs, fmt.Errorf("%s：%w", repo, err))
			if errors.Is(err, gh.ErrLimit) {
				break
			}
		}
	}
	return errors.Join(errs...)
}

// sweep 删掉不能再点的卡片。
func (f *Follow) sweep(ctx context.Context) error {
	for after := ""; ; {
		list, next, err := views.List(ctx, f.host, "", after)
		if err != nil {
			return err
		}
		for _, e := range list {
			if !f.stale(e.Value) {
				continue
			}
			if err := errors.Join(cards.Delete(ctx, f.host, cardKey(e.Value.Room, e.Value.Card)), views.Delete(ctx, f.host, e.Key)); err != nil {
				return err
			}
		}
		if after = next; after == "" {
			return nil
		}
	}
}

func watching(set issue.Settings, d issue.Draft) bool {
	return !set.Silent && d.State == issue.Posted && d.Number > 0 && reporter(d) != "" &&
		slices.Contains(set.Repos, d.Repo) && shared(set, view{Room: d.Room, Repo: d.Repo})
}

func reporter(d issue.Draft) string {
	if d.Reporter < 0 || d.Reporter >= len(d.People) {
		return ""
	}
	return d.People[d.Reporter].ID
}

func (f *Follow) look(ctx context.Context, repo string, list []issue.Draft) error {
	var errs []error
	type checkpoint struct {
		watch
		stored bool
	}
	marks := map[string]checkpoint{}
	since := f.Desk.Now()
	for _, d := range list {
		set, err := f.Desk.Settings(ctx)
		if err != nil {
			return errors.Join(append(errs, err)...)
		}
		if !watching(set, d) {
			continue
		}
		w, ok, err := watches.Get(ctx, f.host, d.ID)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if w.Muted {
			continue
		}
		if w.Pending != nil {
			// 先投上一批，失败只暂停这一份；已经送达的其他反馈不跟着重试。
			if err := f.deliver(ctx, d, &w); err != nil {
				errs = append(errs, err)
				continue
			}
		}
		if !ok {
			w = watch{State: "open", Since: d.Updated}
			if d.Target > 0 { // 补充到已有的，它可能早就关闭了
				v, err := f.Desk.GitHub.Get(ctx, repo, d.Number)
				if err != nil {
					errs = append(errs, err)
					continue
				}
				w.status(v)
			}
		}
		marks[d.ID] = checkpoint{w, ok}
		if w.Since.Before(since) {
			since = w.Since
		}
	}
	if len(marks) == 0 {
		return errors.Join(errs...)
	}
	stillWatching := func() (bool, error) {
		set, err := f.Desk.Settings(ctx)
		return err == nil && slices.ContainsFunc(list, func(d issue.Draft) bool {
			_, ok := marks[d.ID]
			return ok && watching(set, d)
		}), err
	}
	if active, err := stillWatching(); err != nil {
		return errors.Join(append(errs, err)...)
	} else if !active {
		return errors.Join(errs...)
	}
	public, err := f.Desk.GitHub.Public(ctx, repo)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	if active, err := stillWatching(); err != nil {
		return errors.Join(append(errs, err)...)
	} else if !active {
		return errors.Join(errs...)
	}
	// 到 upto 为止的变化都看过了。这次没有看完时，下次从那里接着看。
	upto := f.Desk.Now().Add(-every)
	changed, more, err := f.Desk.GitHub.Changed(ctx, repo, since)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	if more {
		upto = changed[len(changed)-1].Updated.Add(-time.Second)
	}
	now := map[int]gh.Issue{}
	for _, v := range changed {
		now[v.Number] = v
	}
	var releases []gh.Release
	var lookedForReleases bool
	for _, d := range list {
		mark, ok := marks[d.ID]
		if !ok {
			continue
		}
		set, err := f.Desk.Settings(ctx)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !watching(set, d) {
			continue
		}
		w := mark.watch
		var lines []string
		if v, moved := now[d.Number]; moved && v.Updated.After(w.Since) {
			lines, err = f.progress(ctx, repo, v, &w)
			if err != nil {
				errs = append(errs, err)
				continue
			}
		} else if gap := upto.Sub(w.Since); gap > 24*time.Hour || more && gap > 0 {
			// 一直没有动静的也往前挪，不然每次都要从很久以前看起。
			w.Since = upto
		}
		// 没看完仓库的变动时，先不按可能已经过时的关闭状态查发版。
		if !more && f.awaits(w) {
			if !lookedForReleases {
				if active, err := stillWatching(); err != nil {
					errs = append(errs, err)
				} else if active {
					lookedForReleases = true
					releases, err = f.Desk.GitHub.Releases(ctx, repo)
					if err != nil {
						errs = append(errs, err)
					}
				}
			}
			if text := shipped(releases, repo, d.Number, w.Closed, f.Desk.Now()); text != "" {
				w.Shipped = true
				lines = append(lines, text)
			}
		}
		if len(lines) > 0 {
			w.Pending = &delivery{Person: reporter(d), Private: !public || d.Private, Lines: lines}
		}
		if mark.stored && mark.watch == w {
			continue
		}
		if err := f.saveWatch(ctx, d.ID, &w); err != nil {
			errs = append(errs, err)
			continue
		}
		if w.Pending != nil {
			if err := f.deliver(ctx, d, &w); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

func (f *Follow) awaits(w watch) bool {
	return !w.Shipped && w.State == "closed" && w.Reason == "completed" && !w.Closed.IsZero() &&
		f.Desk.Now().Sub(w.Closed) < releaseFor
}

// progress 写出一个 issue 从上次以后的变化。
func (f *Follow) progress(ctx context.Context, repo string, v gh.Issue, w *watch) ([]string, error) {
	var lines []string
	if v.Comments > 0 {
		list, err := f.Desk.GitHub.Comments(ctx, repo, v.Number, w.Since)
		if err != nil {
			return nil, err
		}
		me := f.self(ctx)
		n := 0
		for _, c := range list {
			// 机器人自己发的，和自动回复的，都不算进展。
			if !c.Created.After(w.Since) || c.User.Type == "Bot" || c.User.Login == me || strings.Contains(c.Body, "<!-- mofubot-") {
				continue
			}
			if n++; n <= 3 {
				lines = append(lines, c.User.Login+" 说："+issue.Plain(c.Body, 200))
			}
		}
		if n > 3 {
			lines = append(lines, fmt.Sprintf("还有 %d 条回复，请到 GitHub 上看", n-3))
		}
	}
	if w.status(v) {
		switch {
		case v.State == "open":
			lines = append(lines, "重新打开了")
		case v.State == "closed":
			switch v.Reason {
			case "completed":
				if w.Closed.IsZero() {
					lines = append(lines, "已标记为解决")
				} else {
					lines = append(lines, "已经解决，有明确的修复版本时再告诉你")
				}
			case "duplicate":
				lines = append(lines, "已经关闭，和别的 issue 重复")
			case "not_planned":
				lines = append(lines, "已经关闭，暂时不处理")
			default:
				lines = append(lines, "已经关闭，GitHub 未说明是否已解决")
			}
		}
	}
	w.Since = v.Updated
	return lines, nil
}

// status 只在明确标为解决时记录修复时间。重新打开或再次解决时重新等新版。
func (w *watch) status(v gh.Issue) bool {
	var closed time.Time
	if v.State == "closed" && v.Reason == "completed" {
		closed = v.Closed
	}
	if w.State == v.State && w.Reason == v.Reason && w.Closed.Equal(closed) {
		return false
	}
	w.State, w.Reason, w.Closed, w.Shipped = v.State, v.Reason, closed, false
	return true
}

// self 是令牌的账号，取不到时为空。
func (f *Follow) self(ctx context.Context) string {
	f.mu.Lock()
	me := f.me
	f.mu.Unlock()
	if me == "" {
		if u, err := f.Desk.GitHub.Me(ctx); err == nil {
			me = u.Login
			f.mu.Lock()
			f.me = me
			f.mu.Unlock()
		}
	}
	return me
}
