package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestTodayUsesBeijingTime(t *testing.T) {
	utcSunday := time.Date(2026, time.December, 27, 17, 0, 0, 0, time.UTC)
	if day, today := parseDay("", utcSunday); day != 1 || !today {
		t.Fatalf("Sunday 17:00 UTC = day %d, today %v; want Monday in Beijing", day, today)
	}
	for _, arg := range []string{"周日", "星期天", "礼拜日", "7"} {
		if day, today := parseDay(arg, utcSunday); day != 7 || today {
			t.Errorf("parseDay(%q) = %d, %v; want explicit Sunday", arg, day, today)
		}
	}
	if day, _ := parseDay("周一 周二", utcSunday); day != 0 {
		t.Fatalf("accepted a multi-day query: %d", day)
	}
}

func TestRenderCalendarUsesWeekdayIDAndSafeSubjectLinks(t *testing.T) {
	const raw = `[{"weekday":{"id":7},"items":[{"id":900,"name":"Other Day"}]},
		{"weekday":{"id":1},"items":[{"id":42,"name_cn":"<b>中文名</b>","name":"Original","url":"javascript:bad()"},
		{"id":42,"name":"Duplicate"},{"id":43,"name_cn":"<script>bad()</script>","name":"日文名"},
		{"id":-1,"name":"Bad ID"}]}]`
	var calendar []calendarDay
	if err := json.Unmarshal([]byte(raw), &calendar); err != nil {
		t.Fatal(err)
	}
	got := renderCalendar(calendar, 1, true).Text
	for _, want := range []string{"北京时间 · 周一", "中文名", "日文名", "https://bgm.tv/subject/42", "https://bgm.tv/subject/43"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	for _, unwanted := range []string{"<b>", "Other Day", "Duplicate", "bad()", "Bad ID"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("unexpected %q in %q", unwanted, got)
		}
	}
}
