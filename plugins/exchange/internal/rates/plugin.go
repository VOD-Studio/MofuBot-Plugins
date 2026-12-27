package rates

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

func New(fetch jsonFetcher) *plugin.Plugin {
	return &plugin.Plugin{
		Commands: []plugin.Command{{
			CommandInfo: plugin.CommandInfo{Name: "exchange", Description: "Convert an amount at the reference rate: /exchange 100 USD CNY", Locales: map[string]string{"zh": "按参考汇率换算金额：/exchange 100 USD CNY", "ja": "参考レートで換算：/exchange 100 USD CNY"}},
			Run: func(ctx context.Context, args string, _ plugin.Scope) (plugin.Result, error) {
				if len(args) > 128 {
					return plugin.Result{}, errors.New(usage)
				}
				fields := strings.Fields(args)
				if len(fields) != 3 {
					return plugin.Result{}, errors.New(usage)
				}
				return convert(ctx, fetch, conversionRequest{Amount: fields[0], From: fields[1], To: fields[2]})
			},
		}},
		Tools: []plugin.Tool{{
			ToolInfo: plugin.ToolInfo{
				Name: "exchange", Title: "Check the reference rate", Locales: map[string]string{"zh": "查询参考汇率", "ja": "参考レートを調べる"}, ReadOnly: true,
				Description: "按 Frankfurter 最新参考价计算指定金额的换算结果，返回汇率日期和来源。不是实时交易报价。",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"amount":{"type":"string","pattern":"^[0-9]{1,12}(\\.[0-9]{1,8})?$","description":"非负十进制金额的字符串，例如 \"100\"；整数最多 12 位、小数最多 8 位。"},"from":{"type":"string","pattern":"^[A-Za-z]{3}$","description":"原币种，例如 USD。"},"to":{"type":"string","pattern":"^[A-Za-z]{3}$","description":"目标币种，例如 CNY。"}},"required":["amount","from","to"],"additionalProperties":false}`),
			},
			Run: func(ctx context.Context, raw json.RawMessage, _ plugin.Scope) (plugin.Result, error) {
				var in conversionRequest
				if len(raw) > 512 || json.Unmarshal(raw, &in) != nil {
					return plugin.Result{}, errors.New("请提供十进制金额字符串及两个币种代码。")
				}
				return convert(ctx, fetch, in)
			},
		}},
	}
}
