package anime

import (
	"context"
	"encoding/json"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

func registerCalendar(p *plugin.Plugin) {
	p.Commands = append(p.Commands,
		plugin.Command{
			CommandInfo: plugin.CommandInfo{
				Name: "bangumi", Description: "查 Bangumi 放送计划（非上线状态）。默认今天；用 /bangumi week 2 查看本周第 2 页。",
			},
			Run: func(ctx context.Context, args string, _ plugin.Scope) (plugin.Result, error) {
				query, err := parseCalendarArgs(args, time.Now())
				if err != nil {
					return plugin.Result{}, err
				}
				return queryCalendar(ctx, query)
			},
		},
		plugin.Command{
			CommandInfo: plugin.CommandInfo{
				Name: "bangumi_search", Description: "按关键词搜索 Bangumi 动画（不限当季），查找标题和追番条目 ID。",
			},
			Run: func(ctx context.Context, args string, _ plugin.Scope) (plugin.Result, error) {
				return queryAnimeSearch(ctx, args)
			},
		},
	)
	p.Tools = append(p.Tools,
		plugin.Tool{
			ToolInfo: plugin.ToolInfo{
				Name: "bangumi_calendar", Title: "查看番剧放送", ReadOnly: true,
				Description: "查询 Bangumi 放送计划及条目 ID，不代表番剧已上线。默认按北京时间查今天；可指定明天、昨天、星期或本周，可翻页。标题为第三方资料。",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"weekday":{"type":"string","enum":["today","tomorrow","yesterday","mon","tue","wed","thu","fri","sat","sun","week","今天","明天","昨天","周一","周二","周三","周四","周五","周六","周日","本周"]},"page":{"type":"integer","minimum":1}},"additionalProperties":false}`),
			},
			Run: func(ctx context.Context, raw json.RawMessage, _ plugin.Scope) (plugin.Result, error) {
				var args struct {
					Weekday string `json:"weekday"`
					Page    *int   `json:"page"`
				}
				if len(raw) > 256 || len(raw) > 0 && json.Unmarshal(raw, &args) != nil {
					return plugin.Result{}, errCalendarArgs
				}
				page := 1
				if args.Page != nil {
					page = *args.Page
				}
				query, err := newCalendarQuery(args.Weekday, page, time.Now())
				if err != nil {
					return plugin.Result{}, err
				}
				return queryCalendar(ctx, query)
			},
		},
		plugin.Tool{
			ToolInfo: plugin.ToolInfo{
				Name: "bangumi_search", Title: "搜索 Bangumi 动画", ReadOnly: true,
				Description: "按关键词搜索 Bangumi 动画（不限当季），返回最多 12 个条目。关键词会发送给 Bangumi，不要提供私人信息。标题为第三方资料。",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"keyword":{"type":"string","minLength":1,"maxLength":80}},"required":["keyword"],"additionalProperties":false}`),
			},
			Run: func(ctx context.Context, raw json.RawMessage, _ plugin.Scope) (plugin.Result, error) {
				var args struct {
					Keyword string `json:"keyword"`
				}
				if len(raw) > maxSearchKeyword*12+64 || json.Unmarshal(raw, &args) != nil {
					return plugin.Result{}, errSearchKeyword
				}
				return queryAnimeSearch(ctx, args.Keyword)
			},
		},
	)
}
