// Package notice 把仓库的新版本、新 issue、新 PR 和检查失败发到群里，并每天发一份简报。
package notice

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/redact"
)

const (
	// ScheduleID 是定时查看仓库动态的任务。
	ScheduleID = "notice"
	every      = 5 * time.Minute
	// most 是一次每类最多列几个。
	most = 5
)

// Notice 查看仓库的动态。
type Notice struct {
	Desk *issue.Desk

	host     *plugin.Host
	zone     *time.Location
	mu       sync.Mutex
	arranged bool
}

// Init 在插件启动时调用。
func (n *Notice) Init(h *plugin.Host, zone *time.Location) { n.host, n.zone = h, zone }

// Arrange 登记定时任务，没有定时权限时返回错误。
func (n *Notice) Arrange(ctx context.Context) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.arranged {
		return nil
	}
	_, err := n.host.SetSchedule(ctx, plugin.ScheduleSpec{ID: ScheduleID, Scope: plugin.PerPlugin, Kind: plugin.ScheduleInterval, IntervalSeconds: int(every / time.Second), Misfire: plugin.MisfireRunOnce})
	n.arranged = err == nil
	return err
}

// mark 记着一个仓库看到了哪里。
type mark struct {
	Issue   time.Time `json:"issue"`
	Release time.Time `json:"release"`
	Run     time.Time `json:"run"`
	// Failing 是主分支上正失败着的检查，修好以前不再说一遍。
	Failing []string `json:"failing,omitempty"`
}

var (
	marks = plugin.Collection[mark]{Name: "marks", Scope: plugin.PerPlugin}
	// digests 记着一个地方最后发过哪一天的简报，键是 noticeKey。
	digests = plugin.Collection[string]{Name: "digests", Scope: plugin.PerPlugin}
)

func noticeKey(v issue.Notice) string { return issue.Key(v.Room) + "|" + v.Repo }

// Check 看一遍全部仓库，有新的就发。
func (n *Notice) Check(ctx context.Context) error {
	set, err := n.Desk.Settings(ctx)
	if err != nil {
		return err
	}
	repos := map[string][]issue.Notice{}
	for _, v := range set.Notices {
		if slices.Contains(set.Repos, v.Repo) {
			repos[v.Repo] = append(repos[v.Repo], v)
		}
	}
	if err := n.forget(ctx, repos); err != nil {
		return err
	}
	var errs []error
	for repo, list := range repos {
		err := n.news(ctx, repo, list)
		if err == nil {
			err = n.daily(ctx, repo, list)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s：%w", repo, err))
			if errors.Is(err, gh.ErrLimit) {
				break
			}
		}
	}
	return errors.Join(errs...)
}

// forget 去掉已经没有地方要的记录。以后再加上时从那时算起，不补发中间的。
func (n *Notice) forget(ctx context.Context, repos map[string][]issue.Notice) error {
	for after := ""; ; {
		list, next, err := marks.List(ctx, n.host, "", after)
		if err != nil {
			return err
		}
		for _, e := range list {
			if len(repos[e.Key]) == 0 {
				if err := marks.Delete(ctx, n.host, e.Key); err != nil {
					return err
				}
			}
		}
		if after = next; after == "" {
			break
		}
	}
	keep := map[string]bool{}
	for _, list := range repos {
		for _, v := range list {
			keep[noticeKey(v)] = v.Digest >= 0
		}
	}
	for after := ""; ; {
		list, next, err := digests.List(ctx, n.host, "", after)
		if err != nil {
			return err
		}
		for _, e := range list {
			if !keep[e.Key] {
				if err := digests.Delete(ctx, n.host, e.Key); err != nil {
					return err
				}
			}
		}
		if after = next; after == "" {
			return nil
		}
	}
}

// wants 表示有没有哪个地方要这一类。
func wants(list []issue.Notice, kind string) bool {
	return slices.ContainsFunc(list, func(v issue.Notice) bool { return slices.Contains(v.On, kind) })
}

func (n *Notice) news(ctx context.Context, repo string, list []issue.Notice) error {
	m, known, err := marks.Get(ctx, n.host, repo)
	if err != nil {
		return err
	}
	now := n.Desk.Now()
	if !known { // 第一次看，从最早打开的那一刻算起
		from := now
		for _, v := range list {
			for _, k := range v.On {
				if at := v.Since[k]; at.Before(from) {
					from = at
				}
			}
		}
		m = mark{Issue: from, Release: from, Run: from}
	}
	next := m
	var issues, pulls []gh.Issue
	if wants(list, issue.OnIssue) || wants(list, issue.OnPull) {
		all, _, err := n.Desk.GitHub.Newest(ctx, repo, m.Issue)
		if err != nil {
			return err
		}
		for _, v := range all {
			next.Issue = later(next.Issue, v.Created)
			if v.Pull != nil {
				pulls = append(pulls, v)
			} else {
				issues = append(issues, v)
			}
		}
	} else {
		next.Issue = now // 以后再打开时，不把这期间的都补发一遍
	}
	var releases []gh.Release
	if wants(list, issue.OnRelease) {
		all, err := n.Desk.GitHub.Releases(ctx, repo)
		if err != nil {
			return err
		}
		for _, r := range all {
			if r.Published.After(m.Release) {
				releases = append(releases, r)
				next.Release = later(next.Release, r.Published)
			}
		}
	} else {
		next.Release = now
	}
	var runs []gh.Run
	if wants(list, issue.OnFailure) {
		info, err := n.Desk.Repo(ctx, repo, false)
		if err != nil {
			return err
		}
		all, err := n.Desk.GitHub.Runs(ctx, repo, info.Branch, m.Run.Add(-24*time.Hour)) // 记的是结束的时间，跑得久的开始得更早
		if err != nil {
			return err
		}
		next.Failing = slices.Clone(m.Failing)
		for _, r := range slices.Backward(all) {
			if !r.Updated.After(m.Run) {
				continue
			}
			next.Run = later(next.Run, r.Updated)
			switch i := slices.Index(next.Failing, r.Name); {
			case r.Failed() && i < 0:
				next.Failing = append(next.Failing, r.Name)
				runs = append(runs, r)
			case r.Conclusion == "success" && i >= 0:
				next.Failing = slices.Delete(next.Failing, i, i+1)
				runs = append(runs, r)
			}
		}
	} else {
		next.Run, next.Failing = now, nil
	}
	// 先记下再发，宁可漏一次，不要重复发。
	if err := marks.Put(ctx, n.host, repo, next); err != nil {
		return err
	}
	for _, v := range list {
		if text := write(v, releases, issues, pulls, runs); text != "" {
			n.send(ctx, v, repo+"\n\n"+text)
		}
	}
	return nil
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// recent 去掉这个地方打开这一样之前的。
func recent[T any](list []T, v issue.Notice, kind string, at func(T) time.Time) []T {
	return slices.DeleteFunc(slices.Clone(list), func(one T) bool { return !at(one).After(v.Since[kind]) })
}

func write(v issue.Notice, releases []gh.Release, issues, pulls []gh.Issue, runs []gh.Run) string {
	created := func(i gh.Issue) time.Time { return i.Created }
	issues, pulls = recent(issues, v, issue.OnIssue, created), recent(pulls, v, issue.OnPull, created)
	releases = recent(releases, v, issue.OnRelease, func(r gh.Release) time.Time { return r.Published })
	runs = recent(runs, v, issue.OnFailure, func(r gh.Run) time.Time { return r.Updated })
	var parts []string
	if slices.Contains(v.On, issue.OnRelease) {
		for _, r := range releases[:min(len(releases), 3)] {
			name := "发布了 " + r.Tag
			if r.Prerelease {
				name += "（测试版）"
			}
			text := name + "\n" + r.URL
			if notes := issue.Plain(r.Body, 500); notes != "" {
				text = name + "\n" + notes + "\n" + r.URL
			}
			parts = append(parts, text)
		}
		if len(releases) > 3 {
			parts = append(parts, fmt.Sprintf("还有 %d 个版本：https://github.com/%s/releases", len(releases)-3, v.Repo))
		}
	}
	if slices.Contains(v.On, issue.OnIssue) {
		// 群里整理出来的，提交时已经在群里说过了。
		own := issues
		if !v.Direct {
			own = slices.DeleteFunc(issues, func(i gh.Issue) bool { return strings.Contains(i.Body, issue.Mark) })
		}
		parts = append(parts, lines("新 issue", own)...)
	}
	if slices.Contains(v.On, issue.OnPull) {
		parts = append(parts, lines("新 PR", pulls)...)
	}
	if slices.Contains(v.On, issue.OnFailure) && len(runs) > 0 {
		var b strings.Builder
		b.WriteString("主分支的检查")
		for _, r := range runs[:min(len(runs), most)] {
			state := "失败了"
			if !r.Failed() {
				state = "恢复了"
			}
			fmt.Fprintf(&b, "\n· %s %s：%s\n  %s", r.Name, state, issue.Clip(redact.Text(r.Title), 80), r.URL)
		}
		if len(runs) > most {
			fmt.Fprintf(&b, "\n还有 %d 个变化", len(runs)-most)
		}
		parts = append(parts, b.String())
	}
	return strings.Join(parts, "\n\n")
}

func lines(title string, list []gh.Issue) []string {
	if len(list) == 0 {
		return nil
	}
	var b strings.Builder
	b.WriteString(title)
	for _, i := range list[:min(len(list), most)] {
		fmt.Fprintf(&b, "\n· #%d %s（%s）\n  %s", i.Number, issue.Clip(redact.Text(i.Title), 100), i.User.Login, i.URL)
	}
	if len(list) > most {
		fmt.Fprintf(&b, "\n还有 %d 个", len(list)-most)
	}
	return []string{b.String()}
}

// send 发出去，一条放不下时在空行的地方分开。
func (n *Notice) send(ctx context.Context, v issue.Notice, text string) {
	now := ""
	post := func() {
		if _, err := n.host.ChatSend(ctx, plugin.ChatSendParams{Room: v.Room, Text: issue.Clip(now, 3900), ChatStyle: plugin.ChatStyle{NoPreview: true}}); err != nil {
			slog.Warn("仓库的动态没有发出去", "repo", v.Repo, "room", v.Name, "error", err)
		}
	}
	for part := range strings.SplitSeq(text, "\n\n") {
		if now != "" && len([]rune(now+part)) > 3800 {
			post()
			now = ""
		}
		if now != "" {
			now += "\n\n"
		}
		now += part
	}
	post()
}

// daily 到了时间就发前一天的简报，那天没有动静就不发。
func (n *Notice) daily(ctx context.Context, repo string, list []issue.Notice) error {
	now := n.Desk.Now().In(n.zone)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, n.zone)
	from := time.Date(now.Year(), now.Month(), now.Day()-1, 0, 0, 0, 0, n.zone)
	day := from.Format(time.DateOnly)
	var due []issue.Notice
	for _, v := range list {
		if v.Digest < 0 {
			continue
		}
		last, known, err := digests.Get(ctx, n.host, noticeKey(v))
		if err != nil {
			return err
		}
		// 刚加上，今天的点还没到，到了就发；已经过了的等明天。
		if !known && now.Hour() < v.Digest {
			last, known = "", true
			err = digests.Put(ctx, n.host, noticeKey(v), last)
		}
		if err != nil {
			return err
		}
		if last == day || now.Hour() < v.Digest {
			continue
		}
		// 停机错过好几个小时的也不补，免得半夜发出来。
		if known && now.Hour() < v.Digest+3 {
			due = append(due, v)
			continue
		}
		if err := digests.Put(ctx, n.host, noticeKey(v), day); err != nil {
			return err
		}
	}
	if len(due) == 0 {
		return nil
	}
	text, err := n.digest(ctx, repo, from, today)
	if err != nil {
		return err
	}
	for _, v := range due {
		// 写好了才记下，没有取全时过几分钟再试。
		if err := digests.Put(ctx, n.host, noticeKey(v), day); err != nil {
			return err
		}
		if text != "" {
			n.send(ctx, v, fmt.Sprintf("%s · %s 简报\n\n%s", repo, from.Format("1 月 2 日"), text))
		}
	}
	return nil
}

func (n *Notice) digest(ctx context.Context, repo string, from, to time.Time) (string, error) {
	// GitHub 的范围两头都算，减一秒免得同一条算进两天。
	span := from.Format(time.RFC3339) + ".." + to.Add(-time.Second).Format(time.RFC3339)
	var parts []string
	for _, q := range []struct{ title, filter string }{
		{"新 issue", "is:issue created:" + span},
		{"解决的 issue", "is:issue is:closed reason:completed closed:" + span},
		{"新 PR", "is:pr created:" + span},
		{"合并的 PR", "is:pr is:merged merged:" + span},
	} {
		total, list, err := n.Desk.GitHub.Count(ctx, repo, q.filter)
		if err != nil {
			return "", err
		}
		if total == 0 {
			continue
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%s %d 个", q.title, total)
		for _, i := range list[:min(len(list), most)] {
			fmt.Fprintf(&b, "\n· #%d %s", i.Number, issue.Clip(redact.Text(i.Title), 80))
		}
		if total > most {
			b.WriteString("\n· …")
		}
		parts = append(parts, b.String())
	}
	releases, err := n.Desk.GitHub.Releases(ctx, repo)
	if err != nil {
		return "", err
	}
	var tags []string
	for _, r := range releases {
		if !r.Published.Before(from) && r.Published.Before(to) {
			tags = append(tags, r.Tag)
		}
	}
	if len(tags) > 0 {
		parts = append(parts, "发布了 "+strings.Join(tags, "、"))
	}
	if len(parts) == 0 {
		return "", nil
	}
	open, _, err := n.Desk.GitHub.Count(ctx, repo, "is:issue is:open")
	if err != nil {
		return "", err
	}
	return strings.Join(append(parts, fmt.Sprintf("还有 %d 个 issue 开放中。", open)), "\n\n"), nil
}
