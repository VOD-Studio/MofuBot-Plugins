package notice

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/redact"
)

// earliest 找出需要读取的最早位置，同一仓库只取一次。
func earliest(list []target, kinds ...string) (time.Time, bool) {
	var at time.Time
	var found bool
	for _, t := range list {
		for _, kind := range kinds {
			if seen, ok := t.state.Seen[kind]; ok && (!found || seen.At.Before(at)) {
				at, found = seen.At, true
			}
		}
	}
	return at, found
}

func (n *Notice) news(ctx context.Context, repo string, list []target, blocked map[string]bool) error {
	var errs []error
	var releases []gh.Release
	var issues, pulls []gh.Issue
	var runs []gh.Run
	var origins map[int]plugin.RoomRef
	var limited bool
	record := func(err error, kinds ...string) {
		noteChecks(list, err, false, kinds...)
		if err == nil {
			return
		}
		errs = append(errs, err)
		limited = errors.Is(err, gh.ErrLimit)
		if accessLost(err) {
			for _, kind := range kinds {
				blocked[kind] = true
			}
		}
	}
	if since, ok := earliest(list, issue.OnIssue, issue.OnPull); ok {
		all, _, err := n.Desk.GitHub.Newest(ctx, repo, since)
		record(err, issue.OnIssue, issue.OnPull)
		if err == nil {
			for _, v := range all {
				if v.Pull == nil {
					issues = append(issues, v)
				} else {
					pulls = append(pulls, v)
				}
			}
			if _, ok := earliest(list, issue.OnIssue); ok {
				origins, err = n.receipts(ctx, repo, issues)
				if err != nil {
					noteChecks(list, err, false, issue.OnIssue)
					errs = append(errs, err)
					issues = nil // 没有核实回执，下次再整理这一类。
				}
			}
		}
	}
	if since, ok := earliest(list, issue.OnRelease, issue.OnPrerelease); ok && !limited {
		var err error
		releases, err = n.Desk.GitHub.Releases(ctx, repo)
		record(err, issue.OnRelease, issue.OnPrerelease)
		if err == nil {
			releases = slices.DeleteFunc(releases, func(r gh.Release) bool { return !r.Published.After(since) })
			// GitHub 可能置顶旧版本。恢复推送时优先展示最近发布的版本。
			slices.SortStableFunc(releases, func(a, b gh.Release) int { return b.Published.Compare(a.Published) })
		} else {
			releases = nil
		}
	} else if limited {
		noteChecks(list, nil, true, issue.OnRelease, issue.OnPrerelease)
	}
	if since, ok := earliest(list, issue.OnFailure); ok {
		if limited {
			noteChecks(list, nil, true, issue.OnFailure)
		} else {
			var err, storeErr error
			runs, err, storeErr = n.runs(ctx, repo, since)
			record(err, issue.OnFailure)
			if storeErr != nil {
				errs = append(errs, storeErr)
			}
		}
	}
	for i := range list {
		next := list[i]
		var parts []part
		if len(releases)+len(issues)+len(pulls)+len(runs) > 0 {
			next.state.Seen = maps.Clone(next.state.Seen)
			parts = next.news(releases, issues, pulls, runs, origins)
		}
		if err := n.stage(ctx, &next, repo, parts); err != nil {
			errs = append(errs, err)
			continue
		}
		list[i] = next
	}
	return errors.Join(errs...)
}

func (n *Notice) runs(ctx context.Context, repo string, since time.Time) ([]gh.Run, error, error) {
	info, err := n.Desk.GitHub.Repo(ctx, repo)
	var runs []gh.Run
	if err == nil {
		// 游标记的是结束时间，跑得久的开始得更早。
		runs, err = n.Desk.GitHub.Runs(ctx, repo, info.Branch, since.Add(-24*time.Hour))
	}
	denied, storeErr := n.ActionsDenied(ctx, repo)
	if storeErr == nil {
		switch {
		case accessLost(err) && !denied:
			storeErr = actionsDenied.Put(ctx, n.host, repo, true)
		case err == nil && denied:
			storeErr = actionsDenied.Delete(ctx, n.host, repo)
		}
	}
	if err != nil {
		if accessLost(err) {
			err = fmt.Errorf("读取 GitHub Actions（请检查令牌的 Actions 读取权限）：%w", err)
		} else {
			err = fmt.Errorf("读取 GitHub Actions：%w", err)
		}
		return nil, err, storeErr
	}
	runs = slices.DeleteFunc(runs, func(r gh.Run) bool { return !r.Updated.After(since) })
	// GitHub 按开始时间排列，但要按结束时间更新失败/恢复的状态。
	slices.Reverse(runs)
	slices.SortStableFunc(runs, func(a, b gh.Run) int { return a.Updated.Compare(b.Updated) })
	return runs, nil, storeErr
}

func (n *Notice) receipts(ctx context.Context, repo string, list []gh.Issue) (map[int]plugin.RoomRef, error) {
	var rooms map[int]plugin.RoomRef
	for _, v := range list {
		i := strings.LastIndex(v.Body, issue.Mark)
		if i < 0 {
			continue
		}
		id, _, ok := strings.Cut(v.Body[i+len(issue.Mark):], " -->")
		if !ok || id == "" || len(id) > 64 || strings.ContainsFunc(id, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
		}) {
			continue
		}
		draft, err := n.Desk.Get(ctx, id)
		if errors.Is(err, issue.ErrGone) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if draft.State == issue.Posted && draft.Receipt && draft.Target == 0 && draft.Repo == repo && draft.Number == v.Number {
			if rooms == nil {
				rooms = map[int]plugin.RoomRef{}
			}
			rooms[v.Number] = draft.Room
		}
	}
	return rooms, nil
}

// 面向用户的发行说明不包括折叠的提交记录和校验清单。
var releaseDetails = regexp.MustCompile(`(?is)<details\b[^>]*>.*?(?:</details>|\z)`)

func releaseNotes(r gh.Release, tag, link string) string {
	title := "正式版更新日志："
	if r.Prerelease {
		title = "测试版更新日志："
	}
	text := title + tag
	// 为较长的升级说明保留第二条消息，完整原文始终可从发布页查阅。
	if notes := issue.Plain(releaseDetails.ReplaceAllString(r.Body, ""), 2*messageLimit-500); notes != "" {
		text += "\n\n" + notes
	}
	if link != "" {
		text += "\n\n版本详情与下载：" + link
	}
	return text
}

func (t *target) news(releases []gh.Release, issues, pulls []gh.Issue, runs []gh.Run, origins map[int]plugin.RoomRef) []part {
	var parts []part
	add := func(kind, text string) {
		parts = appendParts(parts, t.notice.Repo, kind, t.state.Seen[kind].Version, text)
	}
	for _, kind := range []string{issue.OnRelease, issue.OnPrerelease} {
		seen, ok := t.state.Seen[kind]
		if !ok {
			continue
		}
		count := 0
		for _, r := range releases {
			if r.Prerelease != (kind == issue.OnPrerelease) || !r.Published.After(seen.At) {
				continue
			}
			t.advance(kind, r.Published)
			count++
			if count <= 3 {
				first := len(parts)
				tag, link := r.ForChat(t.notice.Repo)
				add(kind, releaseNotes(r, tag, link))
				for i := first; i < len(parts); i++ {
					parts[i].Tag = tag
				}
			}
		}
		if count > 3 {
			add(kind, fmt.Sprintf("还有 %d 个版本：https://github.com/%s/releases", count-3, t.notice.Repo))
		}
	}
	if seen, ok := t.state.Seen[issue.OnIssue]; ok {
		add(issue.OnIssue, t.issueLines(issue.OnIssue, "新 issue", seen.At, issues, origins))
	}
	if seen, ok := t.state.Seen[issue.OnPull]; ok {
		add(issue.OnPull, t.issueLines(issue.OnPull, "新 PR", seen.At, pulls, nil))
	}
	if seen, ok := t.state.Seen[issue.OnFailure]; ok {
		var b strings.Builder
		count := 0
		var copied bool
		for _, r := range runs {
			if !r.Updated.After(seen.At) {
				continue
			}
			t.advance(issue.OnFailure, r.Updated)
			i := slices.Index(t.state.Failing, r.Name)
			failed, recovered := r.Failed() && i < 0, r.Conclusion == "success" && i >= 0
			if !failed && !recovered {
				continue
			}
			if !copied {
				t.state.Failing = slices.Clone(t.state.Failing)
				copied = true
			}
			state := "失败了"
			if failed {
				t.state.Failing = append(t.state.Failing, r.Name)
			} else {
				state = "恢复了"
				t.state.Failing = slices.Delete(t.state.Failing, i, i+1)
			}
			count++
			if count == 1 {
				b.WriteString("主分支的检查")
			}
			if count <= most {
				fmt.Fprintf(&b, "\n· %s %s：%s\n  %s", r.Name, state, issue.Clip(redact.Text(r.Title), 80), r.URL)
			}
		}
		if count > most {
			fmt.Fprintf(&b, "\n还有 %d 个变化", count-most)
		}
		add(issue.OnFailure, b.String())
	}
	return parts
}

func (t *target) issueLines(kind, title string, at time.Time, list []gh.Issue, origins map[int]plugin.RoomRef) string {
	var b strings.Builder
	count := 0
	for _, i := range list {
		if !i.Created.After(at) {
			continue
		}
		t.advance(kind, i.Created)
		if origin, ok := origins[i.Number]; ok && origin == t.notice.Room && !t.notice.Direct {
			continue
		}
		count++
		if count == 1 {
			b.WriteString(title)
		}
		if count <= most {
			fmt.Fprintf(&b, "\n· #%d %s（%s）\n  %s", i.Number, issue.Clip(redact.Text(i.Title), 100), i.User.Login, i.URL)
		}
	}
	if count > most {
		fmt.Fprintf(&b, "\n还有 %d 个", count-most)
	}
	return b.String()
}
