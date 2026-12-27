package anime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/internal/feed"
)

// Six days in either direction cover Monday–Sunday even on a week boundary.
const timelineURL = "https://api.bilibili.com/pgc/web/timeline?types=1%2C4&before=6&after=6"

var (
	timelineCache          atomic.Pointer[timeline]
	errTimelineUnavailable = errors.New("B 站排期暂不可用")
)

// Season IDs are not Bangumi subject IDs. Never feed this cache into the watchlist.
type timeline struct {
	Code      *int          `json:"code"`
	Days      []timelineDay `json:"result"`
	cause     error
	expiresAt time.Time
}

type timelineDay struct {
	Date     int64             `json:"date_ts"`
	Episodes []timelineEpisode `json:"episodes"`
}

type timelineEpisode struct {
	Season int64  `json:"season_id"`
	Title  string `json:"title"`
	Index  string `json:"pub_index"`
	Time   string `json:"pub_time"`
	Delay  int    `json:"delay"`
}

func fetchTimeline(ctx context.Context) (*timeline, error) {
	var result timeline
	if err := fetchSchedule(ctx, timelineURL, &result, errTimelineUnavailable); err != nil {
		return nil, err
	}
	if result.Code == nil || *result.Code != 0 || len(result.Days) == 0 {
		return nil, errTimelineUnavailable
	}
	return &result, nil
}

func queryTimeline(ctx context.Context, query calendarQuery, cause error) (plugin.Result, error) {
	result, err := fetchTimeline(ctx)
	if ctx.Err() != nil {
		return plugin.Result{}, ctx.Err()
	}
	if err != nil {
		return plugin.Result{}, fmt.Errorf("%w；%w。请管理员检查 MofuBot 到 api.bgm.tv 和 api.bilibili.com 的网络连接。", cause, err)
	}
	result.cause = cause
	result.expiresAt = time.Now().Add(calendarTTL)
	timelineCache.Store(result)
	return result.render(query)
}

func (t *timeline) on(date time.Time) ([]timelineEpisode, bool) {
	for _, day := range t.Days {
		if day.Date == date.Unix() {
			return day.Episodes, true
		}
	}
	return nil, false
}

func (t *timeline) render(query calendarQuery) (plugin.Result, error) {
	days := 1
	if query.day == 0 {
		days = 7
	}
	var rows strings.Builder
	count := 0
	found := false
	for i := range days {
		date := query.start.AddDate(0, 0, i)
		episodes, ok := t.on(date)
		if !ok {
			continue
		}
		found = true
		for _, episode := range episodes {
			if episode.Season <= 0 {
				continue
			}
			title := feed.PlainText(episode.Title, subjectTitleMax)
			if title == "" {
				continue
			}
			count++
			if (count-1)/maxShows+1 != query.page {
				continue
			}
			when := feed.PlainText(episode.Time, 12)
			if episode.Delay != 0 {
				when = "延期"
			}
			fmt.Fprintf(&rows, "\n%d. %s %s · [%s](<https://www.bilibili.com/bangumi/play/ss%d>) %s",
				count, date.Format("01-02"), when, title, episode.Season, feed.PlainText(episode.Index, 24))
		}
	}
	pages, err := query.pages(count)
	if err != nil {
		return plugin.Result{}, fmt.Errorf("%w，当前仅有 B 站排期。%w", t.cause, err)
	}
	var reply strings.Builder
	fmt.Fprintf(&reply, "%s · B 站番剧和国创排期（北京时间）\n%v，仅显示 B 站计划，不代表已上线。", query.selection, t.cause)
	switch {
	case !found:
		reply.WriteString("\nB 站未提供所选日期的排期。")
	case count == 0:
		reply.WriteString("\n所选日期暂无可显示的排期。")
	default:
		fmt.Fprintf(&reply, "\n第 %d/%d 页 · 共 %d 条", query.page, pages, count)
		reply.WriteString(rows.String())
		query.writeNavigation(&reply, pages)
	}
	return plugin.Result{Text: reply.String()}, nil
}
