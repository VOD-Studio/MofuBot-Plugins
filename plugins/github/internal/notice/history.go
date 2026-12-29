package notice

import (
	"context"
	"errors"
	"net"
	"slices"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/subscription"
)

const historyLimit = 20

var histories = plugin.Collection[historyRecord]{Name: "notice_history", Scope: plugin.PerPlugin}

// History 是一条订阅的最近检查和投递结果。投递记录按时间从新到旧排列。
type History struct {
	Checked      time.Time  `json:"checked,omitzero"`
	CheckFailure string     `json:"check_failure,omitempty"`
	LastRelease  string     `json:"last_release,omitempty"`
	Deliveries   []Delivery `json:"deliveries,omitempty"`
}

// Delivery 只保留投递元数据；Sent、Total 为分片数，未统计时为零。
type Delivery struct {
	At      time.Time `json:"at"`
	Source  string    `json:"source"`
	Kind    string    `json:"kind,omitempty"`
	Tag     string    `json:"tag,omitempty"`
	Failure string    `json:"failure,omitempty"`
	Sent    int       `json:"sent,omitempty"`
	Total   int       `json:"total,omitempty"`
}

type historyRecord struct {
	History
	LastReleaseAt time.Time `json:"last_release_at,omitzero"`
}

// checkResult 记下本订阅实际收到的检查结果，跳过的类别不能单独刷新检查时间。
type checkResult struct {
	attempted bool
	skipped   bool
	failure   string
}

func (c *checkResult) record(failure string, skipped bool) {
	if skipped {
		c.skipped = true
		return
	}
	c.attempted = true
	if c.failure == "" {
		c.failure = failure
	}
}

func noteChecks(list []target, err error, skipped bool, kinds ...string) {
	failure := Failure(err)
	for i := range list {
		for _, kind := range kinds {
			if enabled(list[i].notice, kind) {
				list[i].check.record(failure, skipped)
				break
			}
		}
	}
}

// historyKey 隔离同一目标和仓库退订后重建的订阅，也隔离正在结束的旧投递。
func historyKey(v issue.Notice) string { return subscription.Key(v) + "|" + v.ID }

// History 读取已保存的通知记录；此前没有记录时返回空历史。
func (n *Notice) History(ctx context.Context, v issue.Notice) (History, error) {
	history, _, err := histories.Get(ctx, n.host, historyKey(v))
	return history.History, err
}

func (n *Notice) recordDelivery(ctx context.Context, v issue.Notice, d Delivery) error {
	if d.At.IsZero() {
		d.At = n.Desk.Now()
	}
	var next historyRecord
	next.add(d)
	return n.saveHistory(ctx, v, next)
}

func (h *historyRecord) add(d Delivery) {
	if d.Tag != "" && d.Failure == "" && d.Sent == d.Total &&
		(d.Kind == issue.OnRelease || d.Kind == issue.OnPrerelease) {
		h.LastRelease, h.LastReleaseAt = d.Tag, d.At
	}
	if len(h.Deliveries) == historyLimit {
		h.Deliveries = h.Deliveries[:historyLimit-1]
	}
	h.Deliveries = slices.Insert(h.Deliveries, 0, d)
}

// sent 只根据 ChatSend 的实际结果记账。失败时 Index 指向仍未发出的第一片；
// 已经确认的前几片不在当前出站队列里，重启后仍能从 Index 算出。
func (h *historyRecord) sent(at time.Time, parts []part, blocked map[string]bool, err error) {
	failure := Failure(err)
	next := 0
	for i, p := range parts {
		if i < next || blocked[p.Kind] {
			continue
		}
		sent := p.Index
		if failure == "" {
			if p.Index != p.Total {
				continue
			}
		} else {
			sent = max(p.Index-1, 0)
			next = i + p.Total - sent
		}
		h.add(Delivery{At: at, Source: "auto", Kind: p.Kind, Tag: p.Tag, Failure: failure, Sent: sent, Total: p.Total})
	}
}

func (n *Notice) saveHistory(ctx context.Context, v issue.Notice, next historyRecord) error {
	if next.Checked.IsZero() && len(next.Deliveries) == 0 {
		return nil
	}
	return histories.Update(ctx, n.host, historyKey(v), func(h *historyRecord) error {
		if !next.Checked.IsZero() && !next.Checked.Before(h.Checked) {
			h.Checked, h.CheckFailure = next.Checked, next.CheckFailure
		}
		if next.LastRelease != "" && !next.LastReleaseAt.Before(h.LastReleaseAt) {
			h.LastRelease, h.LastReleaseAt = next.LastRelease, next.LastReleaseAt
		}
		if len(next.Deliveries) > 0 {
			h.Deliveries = slices.Insert(h.Deliveries, 0, next.Deliveries...)
			slices.SortStableFunc(h.Deliveries, func(a, b Delivery) int { return b.At.Compare(a.At) })
			h.Deliveries = h.Deliveries[:min(len(h.Deliveries), historyLimit)]
		}
		return nil
	})
}

func (n *Notice) forgetHistory(ctx context.Context, active map[string]bool) error {
	for after := ""; ; {
		page, err := n.host.StorageList(ctx, plugin.StorageListParams{
			StorageRef: plugin.StorageRef{Scope: plugin.PerPlugin}, Collection: histories.Name, After: after,
		})
		if err != nil {
			return err
		}
		var current map[string]bool
		var deletes []plugin.StorageWrite
		for _, entry := range page.Entries {
			if active[entry.Key] {
				continue
			}
			if current == nil {
				// 轮询开始后新建的订阅也可能已有手动记录，删除前重新确认。
				set, err := n.Desk.Settings(ctx)
				if err != nil {
					return err
				}
				current = make(map[string]bool, len(set.Notices))
				for _, v := range set.Notices {
					if slices.Contains(set.Repos, v.Repo) {
						current[historyKey(v)] = true
					}
				}
			}
			if !current[entry.Key] {
				deletes = append(deletes, plugin.StorageWrite{Collection: histories.Name, Key: entry.Key})
			}
		}
		if len(deletes) > 0 {
			if err := n.host.StorageWrite(ctx, plugin.StorageWriteParams{
				StorageRef: plugin.StorageRef{Scope: plugin.PerPlugin}, Writes: deletes,
			}); err != nil {
				return err
			}
		}
		if after = page.Next; after == "" {
			return nil
		}
	}
}

// Failure 将错误归为可以安全展示和保存的固定类别，不包含原始错误文字。
func Failure(err error) string {
	if err == nil {
		return ""
	}
	for _, kind := range []struct {
		err  error
		name string
	}{
		{ErrChanged, "changed"},
		{ErrNoRelease, "no_release"},
		{gh.ErrToken, "token"},
		{gh.ErrAccess, "access"},
		{gh.ErrLimit, "limit"},
		{context.DeadlineExceeded, "timeout"},
		{gh.ErrOffline, "offline"},
		{plugin.ErrRefused, "refused"},
		{plugin.ErrUnsupported, "unsupported"},
		{plugin.ErrTooLarge, "too_large"},
	} {
		if errors.Is(err, kind.err) {
			return kind.name
		}
	}
	if timeout, ok := errors.AsType[net.Error](err); ok && timeout.Timeout() {
		return "timeout"
	}
	return "failed"
}
