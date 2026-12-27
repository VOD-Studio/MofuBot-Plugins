package routine

import (
	"strings"
	"testing"
	"time"
)

func TestLocalRoutines(t *testing.T) {
	for _, tc := range []struct{ routine, utc, want string }{
		{"standard", "2026-03-08 22:59", "在睡觉"},
		{"standard", "2026-03-08 23:00", "刚起床"},
		{"standard", "2026-03-09 01:00", "手头有些事"},
		{"standard", "2026-03-08 02:00", "周末空闲"},
		{"standard", "2026-03-09 04:15", "午休中"},
		{"standard", "2026-03-09 14:59", "准备睡了"},
		{"standard", "2026-03-09 15:00", "在睡觉"},
		{"early", "2026-03-09 14:00", "在睡觉"},
		{"early", "2026-03-09 22:00", "刚起床"},
		{"late", "2026-03-09 16:59", "准备睡了"},
		{"late", "2026-03-09 17:00", "在睡觉"},
		{"late", "2026-03-10 01:00", "刚起床"},
	} {
		s, err := configure(map[string]any{"routine": tc.routine, "cold": "off"})
		if err != nil {
			t.Fatal(err)
		}
		at, err := time.Parse("2006-01-02 15:04", tc.utc)
		if err != nil {
			t.Fatal(err)
		}
		note := s.note(at, "site", "role")
		if !strings.Contains(note, tc.want) || strings.Contains(note, "感冒") {
			t.Errorf("%s %s UTC：%s", tc.routine, tc.utc, note)
		}
	}
}

func TestPlansSurviveRestartAndMidnight(t *testing.T) {
	config := map[string]any{"routine": "late", "cold": "off", "timezone": "UTC"}
	s, err := configure(config)
	if err != nil {
		t.Fatal(err)
	}
	morning := time.Date(2026, 1, 6, 9, 0, 0, 0, time.UTC)
	before := s.note(morning, "site", "role")
	restarted, err := configure(config)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range plans {
		if strings.Contains(before, p.before) {
			for _, hours := range []int{13, 15} {
				note := restarted.note(morning.Add(time.Duration(hours)*time.Hour), "site", "role")
				if !strings.Contains(note, p.after) {
					t.Fatalf("日程前后不一致：%s → %s", before, note)
				}
			}
			return
		}
	}
	t.Fatalf("早上没有安排：%s", before)
}

func TestColdFollowsLocalDatesAcrossDST(t *testing.T) {
	s, err := configure(map[string]any{"cold": "2026-03-07", "timezone": "America/New_York"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ utc, want string }{
		{"2026-03-07 04:59", ""},
		{"2026-03-07 05:00", "刚着凉"},
		{"2026-03-08 18:00", "把今天的安排推迟了"},
		{"2026-03-09 03:59", "感冒还没好"},
		{"2026-03-09 04:00", "已经好转"},
		{"2026-03-10 04:00", ""},
	} {
		at, err := time.Parse("2006-01-02 15:04", tc.utc)
		if err != nil {
			t.Fatal(err)
		}
		note := s.note(at, "site", "role")
		if !strings.Contains(note, tc.want) || tc.want == "" && (strings.Contains(note, "感冒") || strings.Contains(note, "着凉")) {
			t.Errorf("%s UTC：%s", tc.utc, note)
		}
	}
}

func TestOccasionalColdDoesNotReroll(t *testing.T) {
	s, err := configure(nil)
	if err != nil {
		t.Fatal(err)
	}
	date := time.Date(2026, 1, 1, 15, 0, 0, 0, s.zone)
	for i := range 71 {
		at := date.AddDate(0, 0, i)
		if !strings.Contains(s.note(at, "site", "role"), "着凉") {
			continue
		}
		for offset, want := range []string{"着凉", "感冒还没好", "感冒已经好转"} {
			for _, hour := range []int{-5, 4} {
				if !strings.Contains(s.note(at.AddDate(0, 0, offset).Add(time.Duration(hour)*time.Hour), "site", "role"), want) {
					t.Fatalf("第 %d 天没有保持 %s", offset+1, want)
				}
			}
		}
		return
	}
	t.Fatal("自动模式没有出现一次感冒")
}

func TestInvalidSchedule(t *testing.T) {
	for _, config := range []map[string]any{{"timezone": "Not/AZone"}, {"routine": "night"}, {"cold": "2026-02-29"}} {
		if _, err := configure(config); err == nil {
			t.Fatalf("接受了无效配置 %v", config)
		}
	}
}
