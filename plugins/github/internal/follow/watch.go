package follow

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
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
	// Closed 是解决的时间，Shipped 表示已经说过哪个版本带着它。
	Closed  time.Time `json:"closed,omitzero"`
	Shipped bool      `json:"shipped,omitempty"`
	Muted   bool      `json:"muted,omitempty"`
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
		if d.State == issue.Posted && d.Number > 0 && f.Desk.Now().Sub(d.Updated) < watchFor {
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

func (f *Follow) look(ctx context.Context, repo string, list []issue.Draft) error {
	marks := map[string]watch{}
	since := f.Desk.Now()
	waiting := false
	for _, d := range list {
		w, ok, err := watches.Get(ctx, f.host, d.ID)
		if err != nil {
			return err
		}
		if !ok {
			w = watch{State: "open", Since: d.Updated}
			if d.Target > 0 { // 补充到已有的，它可能早就关闭了
				v, err := f.Desk.GitHub.Get(ctx, repo, d.Number)
				if err != nil {
					return err
				}
				w.State = v.State
				if v.State == "closed" && fixed(v) {
					w.Closed = v.Closed // 带着修复的新版也告诉他
				}
			}
		}
		if w.Muted {
			continue
		}
		marks[d.ID] = w
		if w.Since.Before(since) {
			since = w.Since
		}
		waiting = waiting || f.awaits(w)
	}
	if len(marks) == 0 {
		return nil
	}
	// 到 upto 为止的变化都看过了。这次没有看完时，下次从那里接着看。
	upto := f.Desk.Now().Add(-every)
	changed, more, err := f.Desk.GitHub.Changed(ctx, repo, since)
	if err != nil {
		return err
	}
	if more {
		upto = changed[len(changed)-1].Updated.Add(-time.Second)
	}
	now := map[int]gh.Issue{}
	for _, v := range changed {
		now[v.Number] = v
	}
	news := map[string][]string{}
	for _, d := range list {
		w, ok := marks[d.ID]
		v, moved := now[d.Number]
		if !ok {
			continue
		}
		if !moved || !v.Updated.After(w.Since) {
			// 一直没有动静的也往前挪，不然每次都要从很久以前看起。
			if gap := upto.Sub(w.Since); gap > 24*time.Hour || more && gap > 0 {
				w.Since = upto
				marks[d.ID] = w
			}
			continue
		}
		lines, err := f.progress(ctx, repo, v, &w)
		if err != nil {
			return err
		}
		marks[d.ID], news[d.ID] = w, lines
		waiting = waiting || f.awaits(w)
	}
	if waiting {
		releases, err := f.Desk.GitHub.Releases(ctx, repo)
		if err != nil {
			return err
		}
		for _, d := range list {
			if w, ok := marks[d.ID]; ok && f.awaits(w) {
				if text := shipped(releases, d.Number, w.Closed); text != "" {
					w.Shipped = true
					marks[d.ID], news[d.ID] = w, append(news[d.ID], text)
				}
			}
		}
	}
	for _, d := range list {
		w, ok := marks[d.ID]
		if !ok {
			continue
		}
		// 先记下再发，宁可漏一条，不要重复打扰。
		if err := watches.Put(ctx, f.host, d.ID, w); err != nil {
			return err
		}
		if len(news[d.ID]) > 0 {
			f.tell(ctx, d, news[d.ID])
		}
	}
	return nil
}

func (f *Follow) awaits(w watch) bool {
	return !w.Shipped && !w.Closed.IsZero() && f.Desk.Now().Sub(w.Closed) < releaseFor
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
	if v.State != w.State {
		if v.State == "open" {
			lines = append(lines, "重新打开了")
			w.Closed, w.Shipped = time.Time{}, false
		} else {
			switch {
			case fixed(v):
				lines = append(lines, "已经解决，发新版时再告诉你")
				w.Closed = v.Closed
			case v.Reason == "duplicate":
				lines = append(lines, "已经关闭，和别的 issue 重复")
			default:
				lines = append(lines, "已经关闭，暂时不处理")
			}
		}
		w.State = v.State
	}
	w.Since = v.Updated
	return lines, nil
}

// fixed 表示关闭是因为解决了。很早以前关闭的没有写原因，也算。
func fixed(v gh.Issue) bool { return v.Reason != "not_planned" && v.Reason != "duplicate" }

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

// shipped 找出关闭以后的第一个版本。更新说明里写了编号时才能肯定带着修复。
func shipped(list []gh.Release, number int, closed time.Time) string {
	mention := regexp.MustCompile(`#` + strconv.Itoa(number) + `\b`)
	var first *gh.Release
	for i := range list {
		r := &list[i]
		if !r.Published.After(closed) {
			continue
		}
		if mention.MatchString(r.Body) {
			return fmt.Sprintf("%s 发布了，带着这个问题的修复：%s", r.Tag, r.URL)
		}
		if first == nil || r.Published.Before(first.Published) {
			first = r
		}
	}
	if first == nil {
		return ""
	}
	return fmt.Sprintf("%s 发布了，应该带着这个问题的修复，可以更新试试：%s", first.Tag, first.URL)
}

// tell 私聊告诉反馈的人，他没有找过机器人时在群里 @ 他。
func (f *Follow) tell(ctx context.Context, d issue.Draft, lines []string) {
	if len(d.People) <= d.Reporter {
		return
	}
	who := d.People[d.Reporter]
	text := fmt.Sprintf("你反馈的 #%d「%s」有进展：\n\n%s\n\nhttps://github.com/%s/issues/%d", d.Number, issue.Clip(d.Title, 80), strings.Join(lines, "\n\n"), d.Repo, d.Number)
	p := plugin.ChatSendParams{Room: d.Room, Person: who.ID, Text: text, Buttons: [][]plugin.ChatButton{{{Text: "不再提醒", Data: "mute:" + d.ID}}}}
	_, err := f.host.ChatSend(ctx, p)
	if errors.Is(err, plugin.ErrRefused) || errors.Is(err, plugin.ErrUnsupported) {
		p.Person, p.ReplyTo = "", d.Seed
		p.Text = "<@" + who.ID + "> " + text
		p.Mentions = []plugin.ChatPerson{{ID: who.ID, Name: who.Name, Username: who.Username}}
		_, err = f.host.ChatSend(ctx, p)
	}
	if err != nil {
		slog.Warn("没有告诉反馈的人", "issue", d.Number, "error", err)
	}
}

func (f *Follow) mute(ctx context.Context, id string, who plugin.ChatPerson) (plugin.PressResult, error) {
	d, err := f.Desk.Get(ctx, id)
	if err != nil {
		return plugin.PressResult{Toast: "这条提醒已经失效了"}, nil
	}
	if len(d.People) <= d.Reporter || d.People[d.Reporter].ID != who.ID {
		return plugin.PressResult{Toast: "只有反馈的人可以关掉"}, nil
	}
	err = watches.Update(ctx, f.host, id, func(w *watch) error { w.Muted = true; return nil })
	return plugin.PressResult{Toast: "好，这个 issue 不再提醒你"}, err
}
