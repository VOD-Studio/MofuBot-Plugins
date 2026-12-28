package checkin

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/VOD-Studio/mofubot-plugins/internal/activity"
	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

const defaultTimezone = "Asia/Shanghai"

type ledger struct {
	Members map[string]member `json:"members"`
}

type member struct {
	Name   string            `json:"name,omitempty"`
	Points int               `json:"points"`
	Months map[string]uint32 `json:"months"`
}

type checkin struct {
	store activity.Store[ledger]
	now   func() time.Time
	zone  *time.Location
}

func New(now func() time.Time) *plugin.Plugin {
	return newCheckin(now)
}

func newCheckin(now func() time.Time) *plugin.Plugin {
	c := &checkin{now: now}
	return &plugin.Plugin{
		Init: c.init,
		Commands: []plugin.Command{
			{CommandInfo: plugin.CommandInfo{Name: "checkin", Description: "Check in once a day for 1 point", Locales: map[string]string{"zh": "每日签到，每天积 1 分。", "ja": "毎日のチェックイン。1 日 1 ポイント"}}, Run: c.sign},
			{CommandInfo: plugin.CommandInfo{Name: "rank", Description: "Top 10 of this chat room; in private, your own points", Locales: map[string]string{"zh": "查看本群累计积分前 10 位，私聊只看自己的积分。", "ja": "このルームの上位 10 人。個別の会話では自分のポイントだけ"}}, Run: c.rank},
			{CommandInfo: plugin.CommandInfo{Name: "stamps", Description: "Your check-in calendar for a month, YYYY-MM or the current one", Locales: map[string]string{"zh": "查看自己的月签到日历。可指定 YYYY-MM，默认本月。", "ja": "自分のチェックイン帳。YYYY-MM で月を選べる。省略すると今月"}}, Run: c.stamps},
		},
		Pages: []plugin.PageHandler{{ID: "board", Open: c.board}},
	}
}

func (c *checkin) init(_ context.Context, _ *plugin.Host, params plugin.InitializeParams) error {
	name := defaultTimezone
	if value, exists := params.Config["timezone"]; exists {
		text, ok := value.(string)
		if !ok {
			return errors.New("签到时区必须是文字。")
		}
		if text = strings.TrimSpace(text); text != "" {
			name = text
		}
	}
	zone, err := time.LoadLocation(name)
	if err != nil || name == "Local" {
		return errors.New("签到时区无效，请填写 IANA 时区名称，例如 Asia/Shanghai。")
	}
	c.store.Dir, c.zone = params.DataDir, zone
	return nil
}

func (c *checkin) today() time.Time {
	year, month, day := c.now().In(c.zone).Date()
	// 使用当地日历日期，不受当地午夜跳过或夏令时切换影响。
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

func (c *checkin) withLedger(ctx context.Context, scope plugin.Scope, run func(*ledger) (string, bool)) (plugin.Result, error) {
	if strings.TrimSpace(scope.SiteID) == "" || strings.TrimSpace(scope.Owner) == "" || strings.TrimSpace(scope.Speaker) == "" || !scope.Room && scope.Speaker != scope.Owner {
		return plugin.Result{}, errors.New("无法确认签到身份，请在自己的聊天窗口或以群成员身份使用。")
	}
	if scope.Room {
		scope.Owner = "group:" + scope.Owner
	} else {
		scope.Owner = "private:" + scope.Owner
	}
	return c.store.Do(scope, func(data *ledger) (string, bool, error) {
		if err := ctx.Err(); err != nil {
			return "", false, err
		}
		text, changed := run(data)
		return text, changed, nil
	})
}

func (c *checkin) sign(ctx context.Context, args string, scope plugin.Scope) (plugin.Result, error) {
	if strings.TrimSpace(args) != "" {
		return plugin.Result{Text: "用法：/checkin（不带参数）"}, nil
	}
	today := c.today()
	return c.withLedger(ctx, scope, func(data *ledger) (string, bool) {
		person := data.Members[scope.Speaker]
		month := today.Format(monthLayout)
		day := dayMask(today.Day())
		message := "今天已签到"
		changed := person.Months[month]&day == 0
		if changed {
			message = "签到成功（+1 积分）"
			if data.Members == nil {
				data.Members = make(map[string]member)
			}
			if person.Months == nil {
				person.Months = make(map[string]uint32)
			}
			person.Months[month] |= day
			person.Points++
			if scope.Room {
				person.Name = displayName(scope)
			}
			data.Members[scope.Speaker] = person
		}
		return fmt.Sprintf("%s · %s\n连续 %d 天 · 累计 %d 积分", today.Format(time.DateOnly), message, person.streakThrough(today), person.Points), changed
	})
}

func (c *checkin) stamps(ctx context.Context, args string, scope plugin.Scope) (plugin.Result, error) {
	args = strings.TrimSpace(args)
	today := c.today()
	month := today
	if args != "" {
		var err error
		month, err = time.Parse(monthLayout, args)
		if err != nil || len(args) != len(monthLayout) || month.Year() == 0 {
			return plugin.Result{Text: "用法：/stamps [YYYY-MM]，例如 /stamps 2026-02。省略月份查看本月。"}, nil
		}
	}
	return c.withLedger(ctx, scope, func(data *ledger) (string, bool) {
		return formatCalendar(month, today, data.Members[scope.Speaker]), false
	})
}
