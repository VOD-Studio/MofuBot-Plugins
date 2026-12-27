package quote

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestDailyQuoteUsesBeijingDate(t *testing.T) {
	quotes, err := parseQuotes(" 甲 |乙｜ 丙\n乙 ｜ ")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"甲", "乙", "丙"}; !slices.Equal(quotes, want) {
		t.Fatalf("quotes = %q, want %q", quotes, want)
	}
	before := time.Date(2026, 12, 31, 15, 59, 59, 0, time.UTC)
	sameDay := before.Add(-12 * time.Hour).In(china)
	atMidnight := before.Add(time.Second)
	original := dailyQuote(before, quotes).Text
	if got := dailyQuote(sameDay, quotes).Text; got != original {
		t.Errorf("quote changed within Beijing date: %q != %q", got, original)
	}
	if got := dailyQuote(atMidnight, quotes).Text; got == original {
		t.Errorf("quote did not change at Beijing midnight: %q", got)
	}
}

func TestParseQuotesRejectsOversizeAndInvalidEntries(t *testing.T) {
	items := make([]string, 129)
	for i := range items {
		items[i] = strconv.Itoa(i)
	}
	for name, input := range map[string]string{
		"too many":       strings.Join(items, "|"),
		"too long":       strings.Repeat("字", 121),
		"too many bytes": strings.Repeat(" ", 1+64<<10),
		"control code":   "第一句\x00第二句",
		"invalid UTF-8":  "\xff",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseQuotes(input); err == nil {
				t.Error("accepted an invalid quote library")
			}
		})
	}
}
