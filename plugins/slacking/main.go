package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/internal/dates"
)

const (
	defaultClosingTime = "18:00"
	clockFormat        = "15:04"
)

func main() {
	var closingTime time.Time
	(&plugin.Plugin{
		Init: func(_ context.Context, _ *plugin.Host, p plugin.InitializeParams) error {
			var err error
			closingTime, err = parseClosingTime(p.Config["off_time"])
			return err
		},
		Commands: []plugin.Command{{
			CommandInfo: plugin.CommandInfo{Name: "slacking", Aliases: []string{"摸鱼"}, Description: "查看下班、周末和节假日倒计时。"},
			Run: func(_ context.Context, args string, _ plugin.Scope) (plugin.Result, error) {
				if strings.TrimSpace(args) != "" {
					return plugin.Result{}, errors.New("用法：/slacking 或 /摸鱼，不需要参数。")
				}
				return describeCountdowns(time.Now(), closingTime), nil
			},
		}},
		Tools: []plugin.Tool{{
			ToolInfo: plugin.ToolInfo{
				Name: "slacking_countdown", Title: "查询摸鱼倒计时", ReadOnly: true,
				Description: "按北京时间查询今天是否上班、距离设定下班时刻多久、什么时候到不用补班的周末及下一段已收录的中国大陆假期。",
			},
			Run: func(_ context.Context, _ json.RawMessage, _ plugin.Scope) (plugin.Result, error) {
				return describeCountdowns(time.Now(), closingTime), nil
			},
		}},
	}).Serve()
}

func parseClosingTime(value any) (time.Time, error) {
	text := defaultClosingTime
	if value != nil {
		stored, ok := value.(string)
		if !ok {
			return time.Time{}, errors.New("下班时间请填北京时间 HH:MM，例如 18:00。")
		}
		if stored = strings.TrimSpace(stored); stored != "" {
			text = stored
		}
	}
	closing, err := time.Parse(clockFormat, text)
	if err != nil || closing.Format(clockFormat) != text {
		return time.Time{}, errors.New("下班时间请填北京时间 HH:MM，例如 18:00。")
	}
	return closing, nil
}

func describeCountdowns(now, closingTime time.Time) plugin.Result {
	now = now.In(dates.China)
	today := dates.Day(now)
	schedule := dates.ScheduleFor(today)
	closing := "未收录排班，无法确认今天是否上班"
	switch schedule.Kind {
	case dates.Workday, dates.MakeupWorkday:
		at := time.Date(today.Year(), today.Month(), today.Day(), closingTime.Hour(), closingTime.Minute(), 0, 0, dates.China)
		if left := at.Sub(now); left > 0 {
			minutes := int((left + time.Minute - 1) / time.Minute)
			if minutes < 60 {
				closing = fmt.Sprintf("还有 %d 分钟（%s）", minutes, at.Format(clockFormat))
			} else {
				closing = fmt.Sprintf("还有 %d 小时 %d 分钟（%s）", minutes/60, minutes%60, at.Format(clockFormat))
			}
		} else {
			closing = "已到下班时间（" + at.Format(clockFormat) + "）"
		}
	case dates.Holiday, dates.Weekend:
		closing = "今天休息"
	}

	weekend := "未收录后续排班，无法确认"
	holiday := "未收录后续假期安排"
	foundWeekend, foundHoliday := false, false
	for offset, day := 0, today; offset <= 366 && !(foundWeekend && foundHoliday); offset, day = offset+1, day.AddDate(0, 0, 1) {
		info := dates.ScheduleFor(day)
		if info.Kind == dates.Unknown {
			break
		}
		if !foundWeekend && dates.IsWeekend(day) && info.Kind != dates.MakeupWorkday {
			weekend = "今天是休息的周末"
			if offset > 0 {
				weekend = fmt.Sprintf("还有 %d 天（%s）", offset, day.Format(time.DateOnly))
			}
			foundWeekend = true
		}
		if !foundHoliday && info.Kind == dates.Holiday {
			holiday = "正在放假（" + info.Name + "）"
			if offset > 0 {
				holiday = fmt.Sprintf("距%s假期还有 %d 天（%s）", info.Name, offset, day.Format(time.DateOnly))
			}
			foundHoliday = true
		}
	}

	return plugin.Result{Text: fmt.Sprintf("%s %s %s（北京时间）\n今日排班：%s\n下班：%s\n周末（不含补班）：%s\n节假日：%s\n中国大陆调休数据：%s",
		today.Format(time.DateOnly), dates.WeekdayName(today), now.Format(clockFormat), schedule, closing, weekend, holiday, dates.Source)}
}
