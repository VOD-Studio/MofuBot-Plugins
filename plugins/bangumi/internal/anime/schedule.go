package anime

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/VOD-Studio/mofubot-plugins/internal/feed"
)

// Week is a public snapshot. A Bilibili episode never carries a Bangumi ID.
type Week struct {
	Monday  time.Time
	Bangumi bool
	Bili    bool
	Days    [7][]Broadcast
}

type Broadcast struct {
	Title, Detail string
	Delayed       bool
}

// CheckWeek probes both endpoints even if the primary is up. No personal data is read.
func CheckWeek(ctx context.Context) Week {
	var calendar []calendarDay
	var backup *timeline
	var group sync.WaitGroup
	group.Go(func() { calendar, _ = refreshCalendar(ctx) })
	group.Go(func() { backup, _ = fetchTimeline(ctx) })
	group.Wait()
	return weekAt(time.Now(), calendar, backup)
}

func weekAt(now time.Time, calendar []calendarDay, backup *timeline) Week {
	q, _ := newCalendarQuery("week", 1, now)
	week := Week{Monday: q.start, Bangumi: len(calendar) > 0, Bili: backup != nil}
	for i := range week.Days {
		var rows []Broadcast
		switch {
		case week.Bangumi:
			entries, _ := scheduledSubjects(calendar, i+1)
			for _, entry := range entries {
				rows = append(rows, Broadcast{Title: entry.title, Detail: "#" + strconv.FormatInt(entry.id, 10)})
			}
		case week.Bili:
			episodes, _ := backup.on(q.start.AddDate(0, 0, i))
			for _, episode := range episodes {
				title := feed.PlainText(episode.Title, subjectTitleMax)
				if title == "" || episode.Season <= 0 {
					continue
				}
				index := feed.PlainText(episode.Index, 24)
				if episode.Delay == 0 {
					index = feed.PlainText(episode.Time, 12) + " " + index
				}
				rows = append(rows, Broadcast{Title: title, Detail: index, Delayed: episode.Delay != 0})
			}
		}
		week.Days[i] = rows
	}
	return week
}
