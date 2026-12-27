package anime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestTimelineUsesExactDatesAndNeverOffersBiliIDsForTracking(t *testing.T) {
	const data = `{"code":0,"result":[
		{"date_ts":1798387200,"episodes":[{"season_id":100,"title":"下周一","pub_time":"12:00","pub_index":"第2话"}]},
		{"date_ts":1797782400,"episodes":[{"season_id":101,"title":"本周一","delay":1,"pub_time":"12:00"}]},
		{"date_ts":1798300800,"episodes":[{"season_id":102,"title":"<b>周日</b>","pub_time":"09:00"},{"season_id":0,"title":"无效"}]}
	]}`
	var backup timeline
	if err := json.Unmarshal([]byte(data), &backup); err != nil {
		t.Fatal(err)
	}
	date := time.Date(2026, 12, 27, 18, 0, 0, 0, chinaTime)
	week := weekAt(date, nil, &backup)
	if rows := week.Days[0]; len(rows) != 1 || !rows[0].Delayed || rows[0].Title != "本周一" || strings.Contains(rows[0].Detail, "#") {
		t.Fatalf("admin timeline mixed dates or tracking IDs: %+v", rows)
	}
	var primary calendarDay
	primary.Weekday.ID = 1
	primary.Items = []subject{{ID: 4, Name: "主源"}}
	week = weekAt(date, []calendarDay{primary}, &backup)
	if rows := week.Days[0]; len(rows) != 1 || rows[0].Detail != "#4" || rows[0].Title != "主源" {
		t.Fatalf("admin timeline mixed primary and secondary sources: %+v", rows)
	}
	backup.cause = errCalendarUnavailable
	backup.expiresAt = time.Now().Add(time.Minute)
	previous := timelineCache.Swap(&backup)
	t.Cleanup(func() { timelineCache.Store(previous) })
	sunday := time.Date(2026, 12, 27, 15, 59, 0, 0, time.UTC)
	for _, tc := range []struct {
		arg  string
		now  time.Time
		want string
		omit string
	}{
		{"", sunday, "12-27 09:00 · [周日](<https://www.bilibili.com/bangumi/play/ss102>)", "周一"},
		{"week", sunday, "12-21 延期", "下周一"},
		{"mon", sunday, "本周一", "下周一"},
		{"tomorrow", sunday, "第2话", "本周一"},
		{"yesterday", sunday.Add(time.Minute), "周日", "周一"},
		{"tue", sunday, "未提供所选日期", "周一"},
	} {
		q, err := parseCalendarArgs(tc.arg, tc.now)
		if err != nil {
			t.Fatal(err)
		}
		got, err := queryCalendar(t.Context(), q)
		if err != nil || !strings.Contains(got.Text, tc.want) || !strings.Contains(got.Text, "仅显示 B 站") {
			t.Errorf("%q: got %q, %v; want %q", tc.arg, got.Text, err, tc.want)
		}
		for _, bad := range []string{tc.omit, "无效", "#102", "/follow_anime", "bgm.tv/subject/", "<b>"} {
			if strings.Contains(got.Text, bad) {
				t.Errorf("%q: unexpected %q in %q", tc.arg, bad, got.Text)
			}
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := queryCalendar(ctx, calendarQuery{}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled calendar request used the fallback: %v", err)
	}
}

func TestTimelineRelativePaginationAcrossWeeks(t *testing.T) {
	sunday := time.Date(2026, 12, 27, 14, 0, 0, 0, chinaTime)
	day := timelineDay{Date: 1798387200}
	for i := range maxShows + 1 {
		day.Episodes = append(day.Episodes, timelineEpisode{Season: int64(100 + i), Title: "动画"})
	}
	backup := timeline{Days: []timelineDay{day}, cause: errCalendarUnavailable}
	q, err := parseCalendarArgs("tomorrow", sunday)
	if err != nil {
		t.Fatal(err)
	}
	one, err := backup.render(q)
	if err != nil || !strings.Contains(one.Text, "/bangumi tomorrow 2") || strings.Contains(one.Text, "ss118>") {
		t.Fatalf("tomorrow: %s, %v", one.Text, err)
	}
	q.page = 2
	two, err := backup.render(q)
	if err != nil || !strings.Contains(two.Text, "ss118>") || strings.Contains(two.Text, "ss100>") {
		t.Fatalf("tomorrow 2: %s, %v", two.Text, err)
	}
	q.page = 3
	if _, err := backup.render(q); err == nil || !strings.Contains(err.Error(), "B 站排期") {
		t.Errorf("out-of-range page lost the fallback source: %v", err)
	}
}
