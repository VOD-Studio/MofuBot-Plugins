// Package notice 把仓库的新版本、新 issue、新 PR 和检查失败发到群里，并每天发一份简报。
package notice

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/subscription"
)

const (
	// ScheduleID 是定时查看仓库动态的任务。
	ScheduleID = "notice"
	every      = 5 * time.Minute
	most       = 5 // 每类最多列五条
)

// Notice 查看仓库的动态。
type Notice struct {
	Desk *issue.Desk

	host     *plugin.Host
	zone     *time.Location
	mu       sync.Mutex
	arranged bool
	checking sync.Mutex
	manual   sync.Map // 正在手动投递的订阅键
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

// Check 看一遍全部仓库，并继续投递上次未发完的消息。
func (n *Notice) Check(ctx context.Context) error {
	if !n.checking.TryLock() {
		return nil
	}
	defer n.checking.Unlock()
	set, err := n.Desk.Settings(ctx)
	if err != nil {
		return err
	}
	active := map[string]bool{}
	activeHistory := map[string]bool{}
	repos := map[string][]target{}
	var errs []error
	for _, v := range set.Notices {
		if !slices.Contains(set.Repos, v.Repo) {
			continue
		}
		key := subscription.Key(v)
		active[key], activeHistory[historyKey(v)] = true, true
		t, err := n.load(ctx, key, v)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s：%w", v.Repo, err))
			continue
		}
		repos[v.Repo] = append(repos[v.Repo], t)
	}
	// 别因一个仓库被限流就不投递其他仓库已经取到的消息。
	var limited bool
	for _, repo := range set.Repos {
		list := repos[repo]
		if len(list) == 0 {
			continue
		}
		blocked := make(map[string]bool)
		if !limited {
			err := n.news(ctx, repo, list, blocked)
			limited = errors.Is(err, gh.ErrLimit)
			dailyErr := n.daily(ctx, repo, list, limited)
			blocked[issue.OnDigest] = accessLost(dailyErr)
			limited = limited || errors.Is(dailyErr, gh.ErrLimit)
			err = errors.Join(err, dailyErr)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s：%w", repo, err))
			}
		}
		// 先前确定失去 Actions 读取权限时，要等到成功读取才继续发这一类。
		if _, watching := earliest(list, issue.OnFailure); watching && !blocked[issue.OnFailure] {
			denied, err := n.ActionsDenied(ctx, repo)
			blocked[issue.OnFailure] = denied || err != nil
			if err != nil {
				errs = append(errs, err)
			}
		}
		checked := n.Desk.Now()
		for _, t := range list {
			var history historyRecord
			if t.check.attempted {
				history.Checked, history.CheckFailure = checked, t.check.failure
				if history.CheckFailure == "" && t.check.skipped {
					history.CheckFailure = "limit"
				}
			}
			if err := n.flush(ctx, t, blocked, &history); err != nil {
				errs = append(errs, fmt.Errorf("%s → %s：%w", repo, t.notice.Name, err))
			}
			// 记录不可写不影响已发送片段的出站确认，也不阻止其他订阅投递。
			if err := n.saveHistory(ctx, t.notice, history); err != nil {
				errs = append(errs, fmt.Errorf("%s → %s：保存通知记录：%w", repo, t.notice.Name, err))
			}
		}
	}
	return errors.Join(append(errs, n.forget(ctx, active), n.forgetHistory(ctx, activeHistory))...)
}

var actionsDenied = plugin.Collection[bool]{Name: "notice_actions_denied", Scope: plugin.PerPlugin}

// ActionsDenied 表示上次检查确认不能读取仓库的 Actions。后台页面只读本地记录。
func (n *Notice) ActionsDenied(ctx context.Context, repo string) (bool, error) {
	denied, _, err := actionsDenied.Get(ctx, n.host, repo)
	return denied, err
}

func accessLost(err error) bool { return errors.Is(err, gh.ErrAccess) || errors.Is(err, gh.ErrToken) }
