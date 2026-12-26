package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/internal/feed"
	"github.com/VOD-Studio/mofubot-plugins/internal/public"
)

const (
	calendarURL  = "https://api.bgm.tv/calendar"
	calendarPage = "https://bgm.tv/calendar"
	maxShows     = 18
)

var (
	chinaTime = time.FixedZone("北京时间", 8*60*60)
	dayNames  = [...]string{"", "一", "二", "三", "四", "五", "六", "日"}
	slots     = make(chan struct{}, 4)
)

type calendarDay struct {
	Weekday struct {
		ID int `json:"id"`
	} `json:"weekday"`
	Items []subject `json:"items"`
}

type subject struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	NameCN string `json:"name_cn"`
}

func main() {
	(&plugin.Plugin{
		Commands: []plugin.Command{{
			CommandInfo: plugin.CommandInfo{
				Name: "bangumi", Aliases: []string{"番剧"}, Description: "查看今日番剧（北京时间），或用 /bangumi 周三 查看指定星期。",
			},
			Run: func(ctx context.Context, args string, _ plugin.Scope) (plugin.Result, error) { return query(ctx, args) },
		}},
		Tools: []plugin.Tool{{
			ToolInfo: plugin.ToolInfo{
				Name: "bangumi_calendar", Title: "查看番剧放送", ReadOnly: true,
				Description: "查询 Bangumi 的每周放送表。可指定星期；省略时按北京时间查询今天。番剧名称为第三方资料。",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"weekday":{"type":"string","enum":["今天","周一","周二","周三","周四","周五","周六","周日"]}},"additionalProperties":false}`),
			},
			Run: func(ctx context.Context, raw json.RawMessage, _ plugin.Scope) (plugin.Result, error) {
				var args struct {
					Weekday string `json:"weekday"`
				}
				if len(raw) > 128 || len(raw) > 0 && json.Unmarshal(raw, &args) != nil {
					return plugin.Result{}, errors.New("请输入今天或周一到周日，例如 /bangumi 周三")
				}
				return query(ctx, args.Weekday)
			},
		}},
	}).Serve()
}

func query(ctx context.Context, arg string) (plugin.Result, error) {
	day, today := parseDay(arg, time.Now())
	if day == 0 {
		return plugin.Result{}, errors.New("请输入今天或周一到周日，例如 /bangumi 周三")
	}
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	default:
		return plugin.Result{}, errors.New("番剧查询繁忙，请稍后再试")
	}
	var calendar []calendarDay
	if err := public.JSON(ctx, calendarURL, &calendar); err != nil {
		return plugin.Result{}, errors.New("暂时无法获取 Bangumi 放送表，请稍后再试")
	}
	return renderCalendar(calendar, day, today), nil
}

func parseDay(arg string, now time.Time) (day int, today bool) {
	if len(arg) > 32 {
		return 0, false
	}
	arg = strings.TrimSpace(arg)
	if arg == "" || arg == "今日" || arg == "今天" {
		day = int(now.In(chinaTime).Weekday())
		if day == 0 {
			day = 7
		}
		return day, true
	}
	for _, prefix := range [...]string{"周", "星期", "礼拜"} {
		if rest, ok := strings.CutPrefix(arg, prefix); ok {
			arg = rest
			break
		}
	}
	if arg == "天" {
		return 7, false
	}
	if len(arg) == 1 && arg[0] >= '1' && arg[0] <= '7' {
		return int(arg[0] - '0'), false
	}
	for day := 1; day < len(dayNames); day++ {
		if arg == dayNames[day] {
			return day, false
		}
	}
	return 0, false
}

func renderCalendar(calendar []calendarDay, day int, today bool) plugin.Result {
	var reply strings.Builder
	if today {
		fmt.Fprintf(&reply, "今日放送（北京时间 · 周%s）", dayNames[day])
	} else {
		fmt.Fprintf(&reply, "周%s放送", dayNames[day])
	}
	fmt.Fprintf(&reply, " · [Bangumi 放送表](<%s>)", calendarPage)

	index := slices.IndexFunc(calendar, func(entry calendarDay) bool { return entry.Weekday.ID == day })
	if index < 0 {
		reply.WriteString("\n放送表暂未提供这一天的数据。")
		return plugin.Result{Text: reply.String()}
	}
	var shown [maxShows]int64
	n := 0
	for _, item := range calendar[index].Items {
		if item.ID <= 0 || slices.Contains(shown[:n], item.ID) {
			continue
		}
		title := feed.PlainText(item.NameCN, 76)
		if title == "" {
			title = feed.PlainText(item.Name, 76)
		}
		if title == "" {
			continue
		}
		if n == len(shown) {
			reply.WriteString("\n另有更多番剧，请查看 Bangumi 放送表。")
			break
		}
		shown[n] = item.ID
		n++
		fmt.Fprintf(&reply, "\n%d. %s · [条目](<https://bgm.tv/subject/%d>)", n, title, item.ID)
	}
	if n == 0 {
		reply.WriteString("\n暂无可显示的放送条目。")
	}
	return plugin.Result{Text: reply.String()}
}
