package anime

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestTodayUsesBeijingTime(t *testing.T) {
	utcSunday := time.Date(2026, time.December, 27, 17, 0, 0, 0, time.UTC)
	for _, arg := range []string{"", "today", "今天"} {
		if day, today := parseDay(arg, utcSunday); day != 1 || !today {
			t.Errorf("parseDay(%q) = %d, %v; want Monday in Beijing", arg, day, today)
		}
	}
	for _, arg := range []string{"sun", "周日", "星期天", "礼拜日", "7"} {
		if day, today := parseDay(arg, utcSunday); day != 7 || today {
			t.Errorf("parseDay(%q) = %d, %v; want explicit Sunday", arg, day, today)
		}
	}
	for arg, want := range map[string]int{"tomorrow": 2, "明天": 2, "明日": 2, "yesterday": 7, "昨天": 7, "昨日": 7, "MON": 1, "周一": 1} {
		if day, today := parseDay(arg, utcSunday); day != want || today {
			t.Errorf("parseDay(%q) = %d, %v; want %d, false", arg, day, today, want)
		}
	}
	for _, arg := range []string{"周一 周二", "week", "本周", "星期八", strings.Repeat(" ", 33)} {
		if day, _ := parseDay(arg, utcSunday); day != 0 {
			t.Errorf("parseDay(%q) mistakenly accepted day %d", arg, day)
		}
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
	query, err := newCalendarQuery("今天", 1, time.Date(2026, 12, 28, 0, 0, 0, 0, chinaTime))
	if err != nil {
		t.Fatal(err)
	}
	reply, err := renderCalendar(calendar, query)
	if err != nil {
		t.Fatal(err)
	}
	got := reply.Text
	for _, want := range []string{"北京时间 · 周一", "不代表已上线", "中文名", "日文名", "`#42`", "`#43`", "https://bgm.tv/subject/42", "https://bgm.tv/subject/43"} {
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

func TestCalendarPaginationKeepsValidEntriesAcrossTheWeek(t *testing.T) {
	calendar := make([]calendarDay, 3)
	calendar[0].Weekday.ID = 7
	calendar[0].Items = []subject{{ID: 42, Name: "同名"}, {ID: 99, Name: "同名"}}
	calendar[1].Weekday.ID = 3
	calendar[1].Items = []subject{{ID: 42, NameCN: "同名"}, {ID: 42, Name: "重复"}, {ID: 9}}
	for i := range maxShows {
		calendar[1].Items = append(calendar[1].Items, subject{ID: int64(1000 + i), Name: "番剧"})
	}
	calendar[2].Weekday.ID = 8
	calendar[2].Items = []subject{{ID: 88, Name: "无效星期"}}

	check := func(input string, want, notWant []string) {
		t.Helper()
		query, err := parseCalendarArgs(input, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		got, err := renderCalendar(calendar, query)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range want {
			if !strings.Contains(got.Text, s) {
				t.Errorf("%q missing %q in %q", input, s, got.Text)
			}
		}
		for _, s := range notWant {
			if strings.Contains(got.Text, s) {
				t.Errorf("%q unexpectedly contains %q in %q", input, s, got.Text)
			}
		}
	}

	first := fmt.Sprintf("`#%d`", 1000+maxShows-2)
	last := fmt.Sprintf("`#%d`", 1000+maxShows-1)
	check("本周", []string{"第 1/2 页", "周三/周日 · 同名 · `#42`", first, "下一页：/bangumi week 2", "/follow_anime #ID"},
		[]string{last, "`#99`", "重复", "`#9`", "无效星期"})
	check("week 2", []string{"第 2/2 页", last, "周日 · 同名 · `#99`", "上一页：/bangumi week 1"},
		[]string{"`#42`", first, "下一页"})
	check("WED 2", []string{"第 2/2 页", last, "上一页：/bangumi wed 1"}, []string{"`#99`"})

	query, err := parseCalendarArgs("本周 3", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := renderCalendar(calendar, query); err == nil || !strings.Contains(err.Error(), "共 2 页") {
		t.Fatalf("out-of-range page error = %v", err)
	}
}

func TestCalendarInvalidArgumentsAndEmptyDays(t *testing.T) {
	for _, arg := range []string{"周一 周二", "周一 0", "本周 -1", "本周 +1", "本周 1 2", "本周 999999999999999999999999", strings.Repeat(" ", 65)} {
		if _, err := parseCalendarArgs(arg, time.Time{}); !errors.Is(err, errCalendarArgs) {
			t.Errorf("parseCalendarArgs(%q) error = %v", arg, err)
		}
	}
	days := make([]calendarDay, 1)
	days[0].Weekday.ID = 2
	for _, tc := range []struct{ weekday, want string }{
		{"周一", "暂未提供所选时段的数据"},
		{"周二", "暂无可显示的放送条目"},
	} {
		query, err := parseCalendarArgs(tc.weekday, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		got, err := renderCalendar(days, query)
		if err != nil || !strings.Contains(got.Text, tc.want) || strings.Contains(got.Text, "/follow_anime") {
			t.Errorf("%s result = %q, error = %v", tc.weekday, got.Text, err)
		}
	}
}

func TestAnimeSearchKeywordIsBoundedAndURLSafe(t *testing.T) {
	address, err := animeSearchURL("  星河/../A+B?#&=  ")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	if u.Scheme != "https" || u.Host != "api.bgm.tv" || u.Fragment != "" ||
		u.EscapedPath() != "/search/subject/%E6%98%9F%E6%B2%B3%2F..%2FA%2BB%3F%23%26%3D" ||
		u.Query().Get("type") != "2" || u.Query().Get("max_results") != "12" {
		t.Fatalf("search address = %s", address)
	}
	if _, err := animeSearchURL(strings.Repeat("星", 80)); err != nil {
		t.Fatalf("80 Unicode characters rejected: %v", err)
	}
	for _, input := range []string{"", " \t ", "A\nB", "A\u202eB", string([]byte{0xff}), strings.Repeat("星", 81)} {
		if _, err := animeSearchURL(input); !errors.Is(err, errSearchKeyword) {
			t.Errorf("animeSearchURL(%q) = %v", input, err)
		}
	}
}

func TestAnimeSearchReturnsDistinctAnimeWithCleanTitlesAndIDs(t *testing.T) {
	const raw = `{"results":8,"list":[
		{"id":10,"type":1,"name_cn":"同名小说"},
		{"id":11,"type":2,"name_cn":"<b>同名</b>","name":"Original A","url":"https://untrusted.invalid"},
		{"id":11,"type":2,"name":"Duplicate"},
		{"id":12,"type":2,"name_cn":"同名","name":"Original B"},
		{"id":13,"type":2,"name_cn":"<script>bad()</script>","name":"原名 &amp; 续篇"},
		{"id":14,"type":2,"name_cn":"<script>hidden</script>"},
		{"id":15,"name":"Missing type"},
		{"id":0,"type":2,"name":"Missing ID"}
	]}`
	var response animeSearchResponse
	if err := json.Unmarshal([]byte(raw), &response); err != nil {
		t.Fatal(err)
	}
	items, err := response.anime()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 || items[0].ID != 11 || items[0].Name != "Original A" || items[0].NameCN != "<b>同名</b>" ||
		items[1].ID != 12 || items[2].ID != 13 {
		t.Fatalf("unexpected search entries: %+v", items)
	}
	reply := renderAnimeSearch(items).Text
	for _, want := range []string{"同名（原名：Original A） · `#11`", "同名（原名：Original B） · `#12`", "原名 & 续篇 · `#13`", "https://bgm.tv/subject/11"} {
		if !strings.Contains(reply, want) {
			t.Errorf("missing %q in %q", want, reply)
		}
	}
	for _, unwanted := range []string{"<b>", "untrusted.invalid", "同名小说", "Duplicate", "bad()", "hidden", "Missing"} {
		if strings.Contains(reply, unwanted) {
			t.Errorf("unexpected %q in %q", unwanted, reply)
		}
	}
}

func TestAnimeSearchDistinguishesNoMatchesFromUpstreamFailure(t *testing.T) {
	for _, tc := range []struct {
		raw     string
		wantErr bool
	}{
		{raw: `{"code":404,"error":"Not Found","request":"/search/subject/absent"}`},
		{raw: `{"results":0,"list":[]}`},
		{raw: `{"results":1,"list":[{"id":5,"type":1,"name":"小说"}]}`},
		{raw: `{"code":429,"error":"gateway data"}`, wantErr: true},
		{raw: `{"results":1}`, wantErr: true},
		{raw: `{}`, wantErr: true},
	} {
		var response animeSearchResponse
		if err := json.Unmarshal([]byte(tc.raw), &response); err != nil {
			t.Fatal(err)
		}
		items, err := response.anime()
		if tc.wantErr {
			if !errors.Is(err, errSearchUnavailable) {
				t.Errorf("%s search error = %v", tc.raw, err)
			}
		} else if err != nil || items == nil || len(items) != 0 {
			t.Errorf("%s search = %+v, %v; want non-nil empty results", tc.raw, items, err)
		}
	}
}
