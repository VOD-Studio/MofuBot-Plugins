package countdown

import (
	"strings"
	"testing"
	"time"
)

func TestDescribeCountdowns(t *testing.T) {
	closingTime, err := parseClosingTime("17:30")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		now  string
		want []string
	}{
		{"2027-01-31T09:29:59Z", []string{"星期日 17:29", "调休补班（春节）", "下班：还有 1 分钟（17:30）", "周末（不含补班）：还有 6 天（2027-02-06）", "节假日：距春节假期还有 5 天（2027-02-05）"}},
		{"2027-01-31T09:30:00Z", []string{"下班：已到下班时间（17:30）"}},
		{"2026-10-09T02:00:00Z", []string{"周末（不含补班）：还有 2 天（2026-10-11）"}},
		{"2027-06-09T02:00:00Z", []string{"下班：今天休息", "节假日：正在放假（端午节）"}},
		{"2026-12-31T15:59:00Z", []string{"2026-12-31 星期四 23:59", "节假日：距元旦节假期还有 1 天（2027-01-01）"}},
		{"2027-12-31T02:00:00Z", []string{"今日排班：工作日", "周末（不含补班）：未收录后续排班", "节假日：未收录后续假期安排"}},
		{"2028-01-03T02:00:00Z", []string{"今日排班：未收录", "下班：未收录排班，无法确认今天是否上班", "节假日：未收录后续假期安排"}},
	} {
		t.Run(tc.now, func(t *testing.T) {
			now, err := time.Parse(time.RFC3339, tc.now)
			if err != nil {
				t.Fatal(err)
			}
			got := describeCountdowns(now, closingTime).Text
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("missing %q in:\n%s", want, got)
				}
			}
		})
	}
}

func TestParseClosingTimeRejectsMalformedConfig(t *testing.T) {
	for _, input := range []any{1800, "24:00", "18:60", "8:00", "08:00:00"} {
		if _, err := parseClosingTime(input); err == nil {
			t.Errorf("accepted %v", input)
		}
	}
}
