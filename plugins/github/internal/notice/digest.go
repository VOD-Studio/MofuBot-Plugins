package notice

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/redact"
)

const beforeFirstDigest = "-" // 初次检查时还没到点，可以在今天发。

// daily 到点取前一天的简报。已生成的简报即使错过时段，也在投递队列中保留。
func (n *Notice) daily(ctx context.Context, repo string, list []target, limited bool) error {
	now := n.Desk.Now().In(n.zone)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, n.zone)
	from := today.AddDate(0, 0, -1)
	day := from.Format(time.DateOnly)
	var due []int
	var errs []error
	for i, t := range list {
		if !enabled(t.notice, issue.OnDigest) || t.state.DigestDay == day {
			continue
		}
		hour := t.notice.Digest
		if now.Hour() < hour && t.state.DigestDay == "" {
			t.state.DigestDay = beforeFirstDigest
		} else if now.Hour() >= hour {
			enabledAt := t.notice.Since[issue.OnDigest].In(n.zone)
			slot := time.Date(today.Year(), today.Month(), today.Day(), hour, 0, 0, 0, n.zone)
			enabledInTime := t.state.DigestDay != "" || !enabledAt.IsZero() && enabledAt.Before(slot)
			if enabledInTime && now.Hour() < hour+3 {
				if limited {
					list[i].check.skipped = true
				} else {
					due = append(due, i)
				}
				continue
			}
			t.state.DigestDay = day // 停机错过时段或到点后才打开，不生成这一天的。
		} else {
			continue
		}
		if limited {
			continue
		}
		t.dirty = true
		if err := n.stage(ctx, &t, "", nil); err != nil {
			errs = append(errs, err)
		} else {
			list[i] = t
		}
	}
	if len(due) == 0 {
		return errors.Join(errs...)
	}
	text, err := n.digest(ctx, repo, from, today)
	failure := Failure(err)
	for _, i := range due {
		list[i].check.record(failure, false)
	}
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	title := fmt.Sprintf("%s · %s 简报", repo, from.Format("1 月 2 日"))
	for _, i := range due {
		t := list[i]
		t.state.DigestDay, t.dirty = day, true
		parts := appendParts(nil, title, issue.OnDigest, t.notice.Versions[issue.OnDigest], text)
		if err := n.stage(ctx, &t, title, parts); err != nil {
			errs = append(errs, err)
		} else {
			list[i] = t
		}
	}
	return errors.Join(errs...)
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
			tag, _ := r.ForChat(repo)
			tags = append(tags, tag)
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
