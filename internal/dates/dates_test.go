package dates

import (
	"testing"
	"time"
)

func TestScheduleFor(t *testing.T) {
	for _, tc := range []struct {
		date string
		want Schedule
	}{
		{"2001-12-31", Schedule{Kind: Unknown}},
		{"2002-01-01", Schedule{Kind: Holiday, Name: "元旦节"}},
		{"2026-09-19", Schedule{Kind: Weekend}},
		{"2026-09-20", Schedule{Kind: MakeupWorkday, Name: "国庆节"}},
		{"2027-01-31", Schedule{Kind: MakeupWorkday, Name: "春节"}},
		{"2027-06-09", Schedule{Kind: Holiday, Name: "端午节"}},
		{"2027-06-10", Schedule{Kind: Workday}},
		{"2027-12-31", Schedule{Kind: Workday}},
		{"2028-01-01", Schedule{Kind: Unknown}},
	} {
		t.Run(tc.date, func(t *testing.T) {
			t.Parallel()
			day, err := time.ParseInLocation(time.DateOnly, tc.date, China)
			if err != nil {
				t.Fatal(err)
			}
			if got := ScheduleFor(day); got != tc.want {
				t.Errorf("ScheduleFor(%s) = %+v, want %+v", tc.date, got, tc.want)
			}
		})
	}
}
