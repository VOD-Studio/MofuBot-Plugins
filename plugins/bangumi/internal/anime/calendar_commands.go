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
				Name: "bangumi", Description: "Today's broadcast schedule, with Bilibili as a fallback. Use /bangumi week 2 for page 2 of this week", Locales: map[string]string{"zh": "查番剧放送计划，默认今天。Bangumi 不可用时改查 B 站排期。用 /bangumi week 2 看本周第 2 页。", "ja": "今日の放送予定。Bangumi が使えないときは Bilibili の予定を表示。/bangumi week 2 で今週の 2 ページ目"},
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
				Name: "bangumi_search", Description: "Search Bangumi anime of any season by keyword and get the title and ID", Locales: map[string]string{"zh": "按关键词搜索 Bangumi 动画（不限当季），查找标题和追番条目 ID。", "ja": "キーワードで Bangumi のアニメを検索（放送時期は問わない）。タイトルと ID を表示"},
			},
			Run: func(ctx context.Context, args string, _ plugin.Scope) (plugin.Result, error) {
				return queryAnimeSearch(ctx, args)
			},
		},
	)
	p.Tools = append(p.Tools,
		plugin.Tool{
			ToolInfo: plugin.ToolInfo{
				Name: "bangumi_calendar", Title: "Check the anime schedule", Locales: map[string]string{"zh": "查看番剧放送", "ja": "アニメの放送予定を見る"}, ReadOnly: true,
				Description: "查询 Bangumi 放送计划及条目 ID，不代表番剧已上线。Bangumi 不可用时仅返回 B 站排期，不含追番 ID。默认按北京时间查今天；可指定明天、昨天、星期或本周，可翻页。标题为第三方资料。",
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
				Name: "bangumi_search", Title: "Search Bangumi anime", Locales: map[string]string{"zh": "搜索 Bangumi 动画", "ja": "Bangumi のアニメを検索"}, ReadOnly: true,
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
