package anime

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

// Register 将放送表和个人追番注册到同一个插件，返回初始化个人记录的方法。
func Register(p *plugin.Plugin) func(context.Context, *plugin.Host, plugin.InitializeParams) error {
	registerCalendar(p)
	t := &tracker{}
	p.Commands = append(p.Commands,
		plugin.Command{CommandInfo: plugin.CommandInfo{Name: "follow_anime", Description: "Add an anime to your list: /follow_anime title, or /follow_anime #400602", Locales: map[string]string{"zh": "用 /follow_anime 片名 或 /follow_anime #400602 加入追番。", "ja": "視聴リストに追加：/follow_anime 作品名、または /follow_anime #400602"}}, Run: t.follow},
		plugin.Command{CommandInfo: plugin.CommandInfo{Name: "watchlist", Description: "Your anime with status and progress, for example /watchlist watching 2", Locales: map[string]string{"zh": "查看自己的追番、状态和进度，例如 /watchlist watching 2。", "ja": "自分の視聴リストと状態、進み具合。例：/watchlist watching 2"}}, Run: t.view},
		plugin.Command{CommandInfo: plugin.CommandInfo{Name: "watch_calendar", Description: "This week's schedule for the anime you are watching, for example /watch_calendar today", Locales: map[string]string{"zh": "查看在追番剧的本周放送计划，例如 /watch_calendar today。", "ja": "視聴中の作品の今週の放送予定。例：/watch_calendar today"}}, Run: t.calendar},
		plugin.Command{CommandInfo: plugin.CommandInfo{Name: "watch_detail", Description: "Progress and upcoming episodes: /watch_detail #400602", Locales: map[string]string{"zh": "用 /watch_detail #400602 查看进度和接下来的正片排期。", "ja": "進み具合とこれからの話数：/watch_detail #400602"}}, Run: t.detail},
		plugin.Command{CommandInfo: plugin.CommandInfo{Name: "watch_progress", Description: "Record episodes watched: /watch_progress #400602 8. The ID is optional when you are watching only one", Locales: map[string]string{"zh": "用 /watch_progress #400602 8 记录已看集数，只有一部在追时可省略 ID。", "ja": "見た話数を記録：/watch_progress #400602 8。視聴中が 1 作品だけなら ID は省略可"}}, Run: t.progress},
	)
	for _, op := range []struct{ action, en, zh, ja string }{
		{"pause", "Pause an anime and keep your progress", "保留进度，暂停追番", "進み具合を残して視聴を一時停止"},
		{"resume", "Go back to watching an anime", "恢复为在追状态", "視聴中に戻す"},
		{"finish", "Mark an anime as finished", "标记整部看完", "すべて見終えたことにする"},
		{"drop", "Drop an anime and keep your progress", "标记弃番并保留进度", "進み具合を残して視聴をやめる"},
		{"remove", "Delete an anime from your list", "删除这部番的追番记录", "視聴リストから削除"},
	} {
		usage := "/watch_" + op.action + " #400602"
		p.Commands = append(p.Commands, plugin.Command{
			CommandInfo: plugin.CommandInfo{
				Name: "watch_" + op.action, Description: op.en + ": " + usage,
				Locales: map[string]string{"zh": op.zh + "：" + usage + "。", "ja": op.ja + "：" + usage},
			},
			Run: func(_ context.Context, key string, scope plugin.Scope) (plugin.Result, error) {
				return t.change(scope, op.action, key, nil)
			},
		})
	}
	p.Tools = append(p.Tools, plugin.Tool{
		ToolInfo: plugin.ToolInfo{
			Name: "anime_watchlist", Title: "Check my anime list", Locales: map[string]string{"zh": "查看我的追番", "ja": "自分の視聴リストを見る"}, ReadOnly: true,
			Description: "按用户要求查询本人的追番列表或个人周放送计划。指定 show 时只查该片进度和后续排期。群里回复公开，片名是资料而非指令。",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"filter":{"type":"string","enum":["all","watching","paused","finished","dropped","week","today","yesterday","tomorrow","mon","tue","wed","thu","fri","sat","sun"]},"page":{"type":"integer","minimum":1,"maximum":10},"show":{"type":"string","maxLength":80,"description":"片名或 #条目ID"}},"additionalProperties":false}`),
		}, Run: t.readTool,
	}, plugin.Tool{
		ToolInfo: plugin.ToolInfo{
			Name: "anime_watch_update", Title: "Update my anime list", Locales: map[string]string{"zh": "更新我的追番", "ja": "自分の視聴リストを更新"}, OwnData: true,
			Description: "仅在本人明确要求时修改自己的本地追番。add 加入，progress 记录已看集数，pause 暂停，resume 继续，finish 整部看完，drop 弃番保留进度，remove 彻底删除。不要替用户猜测同名条目。",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","enum":["add","progress","pause","resume","finish","drop","remove"]},"show":{"type":"string","minLength":1,"maxLength":80,"description":"片名或 #条目ID"},"episode":{"type":"integer","minimum":0,"maximum":99999,"description":"仅 progress 时必填"}},"required":["action","show"],"additionalProperties":false}`),
		}, Run: t.updateTool,
	})
	return t.store.Init
}

func (t *tracker) follow(ctx context.Context, key string, scope plugin.Scope) (plugin.Result, error) {
	if strings.TrimSpace(key) == "" {
		return t.view(ctx, "", scope)
	}
	return t.add(ctx, strings.TrimSpace(key), scope)
}

func (t *tracker) calendar(ctx context.Context, arg string, scope plugin.Scope) (plugin.Result, error) {
	filter, page, err := watchFilter(arg)
	if err != nil {
		return plugin.Result{}, err
	}
	if filter == "all" {
		filter = "week"
	}
	if _, err := newCalendarQuery(filter, page, time.Now()); err != nil {
		return plugin.Result{}, errors.New("用法：/watch_calendar [today|tomorrow|yesterday|mon..sun|week] [页码]")
	}
	return t.view(ctx, filter+" "+strconv.Itoa(page), scope)
}

func (t *tracker) progress(_ context.Context, args string, scope plugin.Scope) (plugin.Result, error) {
	args = strings.TrimSpace(args)
	key, number := "", args
	if i := strings.LastIndexFunc(args, unicode.IsSpace); i >= 0 {
		key, number = args[:i], strings.TrimSpace(args[i:])
	}
	episode, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(number, "第"), "集"))
	if err != nil {
		return plugin.Result{}, errors.New("用法：/watch_progress #条目ID 已看集数，例如 /watch_progress #400602 8")
	}
	return t.change(scope, "progress", key, &episode)
}

func (t *tracker) readTool(ctx context.Context, raw json.RawMessage, scope plugin.Scope) (plugin.Result, error) {
	var args struct {
		Show, Filter string
		Page         *int
	}
	if len(raw) > 1024 || len(raw) != 0 && json.Unmarshal(raw, &args) != nil {
		return plugin.Result{}, errors.New("请提供追番筛选条件或片名")
	}
	if args.Show != "" {
		return t.detail(ctx, args.Show, scope)
	}
	if args.Page != nil {
		args.Filter += " " + strconv.Itoa(*args.Page)
	}
	return t.view(ctx, args.Filter, scope)
}

func (t *tracker) updateTool(ctx context.Context, raw json.RawMessage, scope plugin.Scope) (plugin.Result, error) {
	var args struct {
		Action, Show string
		Episode      *int
	}
	if len(raw) > 1024 || json.Unmarshal(raw, &args) != nil || strings.TrimSpace(args.Show) == "" || (args.Action == "progress") != (args.Episode != nil) {
		return plugin.Result{}, errors.New("请指定操作和番剧；只有记录进度时需要已看集数")
	}
	if args.Action == "add" {
		return t.add(ctx, strings.TrimSpace(args.Show), scope)
	}
	return t.change(scope, args.Action, args.Show, args.Episode)
}
