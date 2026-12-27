package forecast

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

const usage = "用法：/weather 城市，例如 /weather 北京 或 /weather 杭州，浙江。"

type jsonFetcher func(context.Context, string, any) error

func New(fetch jsonFetcher) *plugin.Plugin {
	return &plugin.Plugin{
		Commands: []plugin.Command{{
			CommandInfo: plugin.CommandInfo{Name: "weather", Description: "Check the weather: /weather city, with a state or country if needed", Locales: map[string]string{"zh": "查询天气：/weather 城市（可加省州或国家）", "ja": "天気を調べる：/weather 都市名（州や国を添えてもよい）"}},
			Run: func(ctx context.Context, args string, _ plugin.Scope) (plugin.Result, error) {
				return queryWeather(ctx, fetch, args)
			},
		}},
		Tools: []plugin.Tool{{
			ToolInfo: plugin.ToolInfo{
				Name: "weather", Title: "Check the weather", Locales: map[string]string{"zh": "查询天气", "ja": "天気を調べる"}, ReadOnly: true,
				Description: "查询指定城市当前天气、未来三天预报和穿衣建议。若结果列出候选地点，请让用户确认后用地点编号查询，不要替用户选择。",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"city":{"type":"string","minLength":2,"maxLength":80,"description":"城市名，可附省州或国家（如 杭州，浙江），也可使用候选结果中的 #地点编号。"}},"required":["city"],"additionalProperties":false}`),
			},
			Run: func(ctx context.Context, raw json.RawMessage, _ plugin.Scope) (plugin.Result, error) {
				var in struct {
					City string `json:"city"`
				}
				if len(raw) > 1024 || json.Unmarshal(raw, &in) != nil {
					return plugin.Result{}, errors.New("请提供有效的城市名。" + usage)
				}
				return queryWeather(ctx, fetch, in.City)
			},
		}},
	}
}

func queryWeather(ctx context.Context, fetch jsonFetcher, input string) (plugin.Result, error) {
	query, err := parseLocation(input)
	if err != nil {
		return plugin.Result{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	places, err := findPlaces(ctx, fetch, query)
	if err != nil {
		return plugin.Result{}, err
	}
	if len(places) == 0 {
		return plugin.Result{Text: "未找到匹配地点。请检查城市名或地点编号，或在城市后加省州或国家。"}, nil
	}
	if len(places) > 1 {
		return plugin.Result{Text: formatCandidates(places)}, nil
	}
	place := places[0]
	data, err := fetchForecast(ctx, fetch, place)
	if err != nil {
		return plugin.Result{}, err
	}
	text, err := formatForecast(place, data)
	return plugin.Result{Text: text}, err
}
