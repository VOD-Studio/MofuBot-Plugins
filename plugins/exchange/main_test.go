package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

func TestConvertReferenceRateWithoutFloatRounding(t *testing.T) {
	p := newPlugin(func(_ context.Context, address string, dst any) error {
		if address != "https://api.frankfurter.dev/v2/rate/USD/CNY" {
			t.Fatalf("unexpected rate request: %s", address)
		}
		return json.Unmarshal([]byte(`{"base":"USD","quote":"CNY","date":"2026-12-24","rate":6.6867}`), dst)
	})
	cases := []struct {
		input string
		want  string
	}{
		{"100 usd cny", "100 USD 换算为 668.67 CNY"},
		{"099.00000001 USD CNY", "99.00000001 USD 换算为 661.98330007 CNY"},
		{"999999999999.99999999 USD CNY", "999999999999.99999999 USD 换算为 6686699999999.99999993 CNY"},
		{"0 USD CNY", "0 USD 换算为 0 CNY"},
	}
	for _, tc := range cases {
		t.Run(tc.input, func(t *testing.T) {
			result, err := p.Commands[0].Run(t.Context(), tc.input, plugin.Scope{})
			if err != nil {
				t.Fatal(err)
			}
			for _, fragment := range []string{tc.want, "2026-12-24", "1 USD = 6.6867 CNY", "https://frankfurter.dev/", "非实时交易报价"} {
				if !strings.Contains(result.Text, fragment) {
					t.Errorf("expected %q in response:\n%s", fragment, result.Text)
				}
			}
		})
	}
}

func TestConvertTinyPositiveAmountIsNotDisplayedAsZero(t *testing.T) {
	p := newPlugin(func(_ context.Context, _ string, dst any) error {
		return json.Unmarshal([]byte(`{"base":"JPY","quote":"USD","date":"2026-12-24","rate":6.4e-3}`), dst)
	})
	result, err := p.Tools[0].Run(t.Context(), json.RawMessage(`{"amount":"0.00000001","from":"JPY","to":"USD"}`), plugin.Scope{})
	if err != nil || !strings.Contains(result.Text, "不足 0.00000001 USD") {
		t.Fatalf("tiny amount result = %q, %v", result.Text, err)
	}
}

func TestRejectInvalidExchangeInputBeforeNetwork(t *testing.T) {
	p := newPlugin(func(context.Context, string, any) error {
		t.Fatal("provider called for invalid input")
		return nil
	})
	for _, args := range []string{
		"", "1 USD", "-1 USD CNY", "NaN USD CNY", "1e5 USD CNY", "1. USD CNY", "1.000000001 USD CNY",
		"1000000000000 USD CNY", "1 US/ CNY", "1 ＵＳＤ CNY", "1 USD CNY extra",
	} {
		if _, err := p.Commands[0].Run(t.Context(), args, plugin.Scope{}); err == nil {
			t.Errorf("invalid exchange input %q was accepted", args)
		}
	}
	if _, err := p.Tools[0].Run(t.Context(), json.RawMessage(`{"from":"USD","to":"CNY"}`), plugin.Scope{}); err == nil {
		t.Error("missing amount accepted")
	}
}

func TestRejectUnusableReferenceQuote(t *testing.T) {
	for _, response := range []string{
		`{"base":"CNY","quote":"USD","date":"2026-12-24","rate":1}`,
		`{"base":"USD","quote":"CNY","date":"2026-02-30","rate":1}`,
		`{"base":"USD","quote":"CNY","date":"2026-12-24","rate":0}`,
		`{"base":"USD","quote":"CNY","date":"2026-12-24","rate":1e999999999}`,
		`{"base":"USD","quote":"CNY","date":"2026-12-24","rate":1e-999999999}`,
	} {
		p := newPlugin(func(_ context.Context, _ string, dst any) error {
			return json.Unmarshal([]byte(response), dst)
		})
		result, err := p.Commands[0].Run(t.Context(), "100 USD CNY", plugin.Scope{})
		if err == nil || result.Text != "" {
			t.Errorf("invalid quote produced a conversion: %s → %q (%v)", response, result.Text, err)
		}
	}
}
