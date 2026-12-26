// Package dates handles Beijing civil dates and mainland China's published holiday schedule.
package dates

import (
	"sync"
	"time"

	"github.com/6tail/lunar-go/HolidayUtil"
)

const Source = "lunar-go v1.4.8（https://github.com/6tail/lunar-go/tree/v1.4.8）"

// China is UTC+8 year-round; calendar and countdowns are in Beijing standard time.
var China = time.FixedZone("CST", 8*60*60)

func Day(t time.Time) time.Time {
	year, month, day := t.In(China).Date()
	return time.Date(year, month, day, 0, 0, 0, 0, China)
}

func DaysBetween(from, to time.Time) int {
	return int((to.Unix() - from.Unix()) / (24 * 60 * 60))
}

func WeekdayName(day time.Time) string {
	return "星期" + [...]string{"日", "一", "二", "三", "四", "五", "六"}[day.Weekday()]
}

func IsWeekend(day time.Time) bool {
	return day.Weekday() == time.Saturday || day.Weekday() == time.Sunday
}

type Kind uint8

const (
	Unknown Kind = iota
	Workday
	Weekend
	Holiday
	MakeupWorkday
)

type Schedule struct {
	Kind Kind
	Name string
}

func (s Schedule) String() string {
	switch s.Kind {
	case Workday:
		return "工作日"
	case Weekend:
		return "周末休息"
	case Holiday:
		return "放假（" + s.Name + "）"
	case MakeupWorkday:
		return "调休补班（" + s.Name + "）"
	default:
		return "未收录该年的节假日安排"
	}
}

func ScheduleFor(day time.Time) Schedule {
	year, month, date := day.Date()
	entries := schedules()[year]
	if entries == nil {
		return Schedule{Kind: Unknown}
	}
	if schedule, ok := entries[int(month)*100+date]; ok {
		return schedule
	}
	if IsWeekend(day) {
		return Schedule{Kind: Weekend}
	}
	return Schedule{Kind: Workday}
}

// Snapshot the published schedule once. Do not call lunar-go's HolidayUtil.Fix,
// which mutates its global data. Concurrent lookups use only the immutable snapshot.
var schedules = sync.OnceValue(func() map[int]map[int]Schedule {
	// v1.4.8 starts on 2001-12-29; the complete Gregorian years run through 2027.
	const firstYear, lastYear = 2002, 2027
	result := make(map[int]map[int]Schedule, lastYear-firstYear+1)
	for year := firstYear; year <= lastYear; year++ {
		records := HolidayUtil.GetHolidaysByYear(year)
		if records.Len() == 0 {
			continue
		}
		entries := make(map[int]Schedule, records.Len())
		for entry := records.Front(); entry != nil; entry = entry.Next() {
			holiday := entry.Value.(*HolidayUtil.Holiday)
			day, err := time.Parse(time.DateOnly, holiday.GetDay())
			if err != nil || day.Year() != year || holiday.GetName() == "" {
				break
			}
			kind := Holiday
			if holiday.IsWork() {
				kind = MakeupWorkday
			}
			entries[int(day.Month())*100+day.Day()] = Schedule{Kind: kind, Name: holiday.GetName()}
		}
		if len(entries) == records.Len() {
			result[year] = entries
		}
	}
	return result
})
