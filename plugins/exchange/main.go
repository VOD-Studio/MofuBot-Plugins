package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot-plugins/internal/public"
	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

const (
	usage          = "用法：/汇率 金额 原币种 目标币种，例如 /汇率 100 USD CNY。"
	frankfurterAPI = "https://api.frankfurter.dev/v2/rate/"
	decimalPlaces  = 8
)

type jsonFetcher func(context.Context, string, any) error

type conversionRequest struct {
	Amount string `json:"amount"`
	From   string `json:"from"`
	To     string `json:"to"`
}

type referenceRate struct {
	Date  string      `json:"date"`
	Base  string      `json:"base"`
	Quote string      `json:"quote"`
	Rate  json.Number `json:"rate"`
}

func main() {
	newPlugin(public.JSON).Serve()
}

func newPlugin(fetch jsonFetcher) *plugin.Plugin {
	return &plugin.Plugin{
		Commands: []plugin.Command{{
			CommandInfo: plugin.CommandInfo{Name: "exchange", Aliases: []string{"汇率"}, Description: "按参考汇率换算金额：/exchange 100 USD CNY"},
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
				Name: "exchange", Title: "查询参考汇率", ReadOnly: true,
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

func convert(ctx context.Context, fetch jsonFetcher, in conversionRequest) (plugin.Result, error) {
	amount, err := parseAmount(in.Amount)
	if err != nil {
		return plugin.Result{}, err
	}
	if !validCurrency(in.From) || !validCurrency(in.To) {
		return plugin.Result{}, errors.New("币种代码须为三个英文字母，例如 USD、CNY 或 EUR。")
	}
	from, to := strings.ToUpper(in.From), strings.ToUpper(in.To)
	var quote referenceRate
	if err := fetch(ctx, frankfurterAPI+from+"/"+to, &quote); err != nil {
		return plugin.Result{}, errors.New("未能从 Frankfurter 获取参考价，请确认币种代码受支持，或稍后再试。")
	}
	rate, date, ok := quote.validate(from, to)
	if !ok {
		return plugin.Result{}, errors.New("Frankfurter 返回的汇率或日期无效，请稍后再试。")
	}
	amountText := formatDecimal(amount)
	converted := amount.Mul(amount, rate)
	convertedText := formatDecimal(converted)
	if converted.Sign() > 0 && convertedText == "0" {
		convertedText = "不足 0.00000001"
	}
	text := fmt.Sprintf("%s %s 换算为 %s %s。\n参考汇率（%s）：1 %s = %s %s。\n数据来源：[Frankfurter](https://frankfurter.dev/)（汇总多个官方来源）；非实时交易报价，不含银行或平台手续费。",
		amountText, from, convertedText, to, date.Format(time.DateOnly), from, quote.Rate, to)
	return plugin.Result{Text: text}, nil
}

func parseAmount(value string) (*big.Rat, error) {
	whole, fraction, hasPoint := strings.Cut(value, ".")
	if whole == "" || len(whole) > 12 || !digits(whole) || (hasPoint && (fraction == "" || len(fraction) > decimalPlaces || !digits(fraction))) {
		return nil, errors.New("金额须为非负十进制数字，整数最多 12 位、小数最多 8 位。")
	}
	amount, _ := new(big.Rat).SetString(value)
	return amount, nil
}

func digits(s string) bool {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func validCurrency(code string) bool {
	if len(code) != 3 {
		return false
	}
	for i := range len(code) {
		c := code[i] | ' '
		if c < 'a' || c > 'z' {
			return false
		}
	}
	return true
}

func (q referenceRate) validate(from, to string) (*big.Rat, time.Time, bool) {
	date, err := time.Parse(time.DateOnly, q.Date)
	if err != nil || q.Base != from || q.Quote != to || len(q.Rate) > 48 {
		return nil, time.Time{}, false
	}
	// Bound the exponent before converting to an exact rational.
	magnitude, err := q.Rate.Float64()
	if err != nil || magnitude < 1e-30 || magnitude > 1e18 {
		return nil, time.Time{}, false
	}
	rate, ok := new(big.Rat).SetString(q.Rate.String())
	return rate, date, ok
}

func formatDecimal(value *big.Rat) string {
	return strings.TrimRight(strings.TrimRight(value.FloatString(decimalPlaces), "0"), ".")
}
