package checkin

import (
	"fmt"
	"math/bits"
	"strings"
	"time"
)

const monthLayout = "2006-01"

// 每月用一个整数存签到记录，最低位是 1 日。
func dayMask(day int) uint32 { return 1 << (day - 1) }

func (m member) streakThrough(day time.Time) int {
	var total int
	for {
		mask := m.Months[day.Format(monthLayout)] << (32 - day.Day())
		run := bits.LeadingZeros32(^mask)
		total += run
		if run < day.Day() {
			return total
		}
		day = day.AddDate(0, 0, -run)
	}
}

func formatCalendar(month, today time.Time, person member) string {
	first := time.Date(month.Year(), month.Month(), 1, 0, 0, 0, 0, time.UTC)
	last := time.Date(first.Year(), first.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
	offset := (int(first.Weekday()) + 6) % 7
	key := first.Format(monthLayout)
	mask := person.Months[key]

	var out strings.Builder
	fmt.Fprintf(&out, "%s 签到日历 · 已签到 %d/%d 天\n\n```\n一  二  三  四  五  六  日\n", key, bits.OnesCount32(mask), last)
	out.WriteString(strings.Repeat(" ", offset*4))
	for day := 1; day <= last; day++ {
		fmt.Fprintf(&out, "%02d", day)
		signed := mask&dayMask(day) != 0
		if signed {
			out.WriteByte('*')
		}
		if day == last || (offset+day)%7 == 0 {
			out.WriteByte('\n')
		} else if signed {
			out.WriteByte(' ')
		} else {
			out.WriteString("  ")
		}
	}
	if person.Months[today.Format(monthLayout)]&dayMask(today.Day()) == 0 {
		today = today.AddDate(0, 0, -1)
	}
	fmt.Fprintf(&out, "```\n`*` 表示已签到。\n当前连续 %d 天 · 累计 %d 积分", person.streakThrough(today), person.Points)
	return out.String()
}
