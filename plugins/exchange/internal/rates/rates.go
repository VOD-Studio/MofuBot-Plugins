package rates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

const (
	usage          = "用法：/exchange 金额 原币种 目标币种，例如 /exchange 100 USD CNY。"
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
