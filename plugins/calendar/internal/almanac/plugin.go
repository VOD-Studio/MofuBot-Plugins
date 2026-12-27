package almanac

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

func New() *plugin.Plugin {
	return &plugin.Plugin{
		Commands: []plugin.Command{{
			CommandInfo: plugin.CommandInfo{Name: "calendar", Description: "Chinese calendar for today or a date: /calendar [YYYY-MM-DD]", Locales: map[string]string{"zh": "查万年历，可指定日期：/calendar [YYYY-MM-DD]", "ja": "中国の暦。日付も指定可：/calendar [YYYY-MM-DD]"}},
			Run: func(_ context.Context, args string, _ plugin.Scope) (plugin.Result, error) {
				return describeDate(time.Now(), args)
			},
		}},
		Tools: []plugin.Tool{{
			ToolInfo: plugin.ToolInfo{
				Name: "calendar_date", Title: "Check the Chinese calendar", Locales: map[string]string{"zh": "查询万年历", "ja": "中国の暦を調べる"}, ReadOnly: true,
				Description: "查询北京时间某天的农历、节气、节日、调休及相距今天的自然日数。查询范围 1901–2099 年；未收录调休时不推定为工作日。",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"date":{"type":"string","description":"YYYY-MM-DD，省略时查今天"}},"additionalProperties":false}`),
			},
			Run: func(_ context.Context, raw json.RawMessage, _ plugin.Scope) (plugin.Result, error) {
				var args struct {
					Date string `json:"date"`
				}
				if len(raw) > 128 || len(raw) != 0 && json.Unmarshal(raw, &args) != nil {
					return plugin.Result{}, errors.New("日期请用 YYYY-MM-DD 格式，例如 2027-02-06。")
				}
				return describeDate(time.Now(), args.Date)
			},
		}},
	}
}
