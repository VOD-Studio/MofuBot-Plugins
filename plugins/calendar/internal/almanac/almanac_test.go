package almanac

import (
	"strings"
	"testing"
	"time"
)

func TestDescribeDate(t *testing.T) {
	now := time.Date(2027, 1, 30, 16, 5, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, input string
		want        []string
	}{
		{"China midnight and makeup work", "", []string{"2027-01-31 星期日", "调休补班（春节）", "就是今天"}},
		{"Lunar new year", "2027-02-06", []string{"正月初一", "节日：春节", "放假（春节）", "距今天还有 6 天"}},
		{"Qingming solar term", "2026-04-05", []string{"节气：清明；下个节气：谷雨", "节日：清明节", "已经过去"}},
		{"Leap lunar month", "2025-07-25", []string{"闰六月初一"}},
		{"Leap solar day", "2024-02-29", []string{"2024-02-29 星期四"}},
		{"First supported day", "1901-01-01", []string{"1901-01-01 星期二", "未收录"}},
		{"Last supported day", "2099-12-31", []string{"2099-12-31 星期四", "未收录"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result, err := describeDate(now, tc.input)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range tc.want {
				if !strings.Contains(result.Text, want) {
					t.Errorf("missing %q in:\n%s", want, result.Text)
				}
			}
		})
	}
}

func TestDescribeDateRejectsInvalidDates(t *testing.T) {
	for _, input := range []string{"1900-12-31", "2100-01-01", "2026-02-29", "2026-10-1", "2026-10-01 10:00", strings.Repeat(" ", 129)} {
		if _, err := describeDate(time.Time{}, input); err == nil {
			t.Errorf("accepted %q", input)
		}
	}
}
