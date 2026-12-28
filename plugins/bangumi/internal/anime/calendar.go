package anime

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/internal/feed"
	"github.com/VOD-Studio/mofubot-plugins/internal/public"
)

const (
	bangumiAPI      = "https://api.bgm.tv"
	calendarURL     = bangumiAPI + "/calendar"
	calendarPage    = "https://bgm.tv/calendar"
	calendarTTL     = 2 * time.Minute
	maxShows        = 18
	subjectTitleMax = 76
	watchlistHint   = "\n用 /follow_anime #ID 添加追番，把 #ID 换成条目旁显示的编号。"
)

var (
	chinaTime = time.FixedZone("北京时间", 8*60*60)
	dayNames  = [...]string{"", "一", "二", "三", "四", "五", "六", "日"}
	dayArgs   = [...]string{"week", "mon", "tue", "wed", "thu", "fri", "sat", "sun"}
	slots     = make(chan struct{}, 4)

	calendarCache          atomic.Pointer[calendarSnapshot]
	errCalendarUnavailable = errors.New("Bangumi 放送表暂不可用")
	errCalendarArgs        = errors.New("用法：/bangumi [today|tomorrow|yesterday|mon|tue|wed|thu|fri|sat|sun|week] [page]，例如 /bangumi week 2")
	errBangumiBusy         = errors.New("番剧查询繁忙，请稍后再试")
)

type calendarDay struct {
	Weekday struct {
		ID int `json:"id"`
	} `json:"weekday"`
	Items []subject `json:"items"`
}

type subject struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	NameCN string `json:"name_cn"`
}

func (s subject) title() string {
	if title := feed.PlainText(s.NameCN, subjectTitleMax); title != "" {
		return title
	}
	return feed.PlainText(s.Name, subjectTitleMax)
}

type calendarSnapshot struct {
	days      []calendarDay
	expiresAt time.Time
}

// loadCalendar returns a shared, read-only snapshot of Bangumi's weekly plan.
func loadCalendar(ctx context.Context) ([]calendarDay, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if snapshot := calendarCache.Load(); snapshot != nil && time.Now().Before(snapshot.expiresAt) {
		return snapshot.days, nil
	}
	return refreshCalendar(ctx)
}

func refreshCalendar(ctx context.Context) ([]calendarDay, error) {
	var days []calendarDay
	if err := fetchSchedule(ctx, calendarURL, &days, errCalendarUnavailable); err != nil {
		return nil, err
	}
	if len(days) == 0 {
		return nil, fmt.Errorf("%w（未返回日历）", errCalendarUnavailable)
	}
	calendarCache.Store(&calendarSnapshot{days: days, expiresAt: time.Now().Add(calendarTTL)})
	timelineCache.Store(nil)
	return days, nil
}

func fetchSchedule(ctx context.Context, address string, target any, unavailable error) error {
	request, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	err := fetchJSON(request, address, target, unavailable)
	if ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w（请求超时）", unavailable)
	}
	return err
}

func fetchJSON(ctx context.Context, address string, target any, unavailable error) error {
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	default:
		return errBangumiBusy
	}
	if err := public.JSON(ctx, address, target); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// public.JSON only exposes sanitized errors, never URLs, credentials or response bodies.
		return fmt.Errorf("%w（%v）", unavailable, err)
	}
	return nil
}

func normalizeDay(arg string) string {
	arg = strings.TrimSpace(arg)
	normalized := strings.ToLower(arg)
	switch normalized {
	case "today":
		return "今天"
	case "tomorrow":
		return "明天"
	case "yesterday":
		return "昨天"
	case "week":
		return "本周"
	}
	for day := 1; day < len(dayArgs); day++ {
		if normalized == dayArgs[day] {
			return "周" + dayNames[day]
		}
	}
	return arg
}

func relativeDay(arg string) (label string, offset int) {
	switch arg {
	case "", "今天", "今日":
		return "今日", 0
	case "明天", "明日":
		return "明日", 1
	case "昨天", "昨日":
		return "昨日", -1
	default:
		return "", 0
	}
}

func parseDay(arg string, now time.Time) (day int, today bool) {
	if len(arg) > 32 {
		return 0, false
	}
	arg = normalizeDay(arg)
	if label, offset := relativeDay(arg); label != "" {
		day = int(now.In(chinaTime).AddDate(0, 0, offset).Weekday())
		if day == 0 {
			day = 7
		}
		return day, offset == 0
	}
	for _, prefix := range [...]string{"周", "星期", "礼拜"} {
		if rest, ok := strings.CutPrefix(arg, prefix); ok {
			arg = rest
			break
		}
	}
	if arg == "天" {
		return 7, false
	}
	if len(arg) == 1 && arg[0] >= '1' && arg[0] <= '7' {
		return int(arg[0] - '0'), false
	}
	for day := 1; day < len(dayNames); day++ {
		if arg == dayNames[day] {
			return day, false
		}
	}
	return 0, false
}

type calendarQuery struct {
	selection string
	day       int // 0 means the whole week.
	page      int
	start     time.Time // Beijing midnight on the requested date, or Monday for a full week.
}

func newCalendarQuery(selection string, page int, now time.Time) (calendarQuery, error) {
	if len(selection) > 32 || page < 1 {
		return calendarQuery{}, errCalendarArgs
	}
	selection = normalizeDay(selection)
	y, m, d := now.In(chinaTime).Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, chinaTime)
	monday := today.AddDate(0, 0, -(int(today.Weekday())+6)%7)
	if selection == "本周" {
		return calendarQuery{selection: selection, page: page, start: monday}, nil
	}
	day, _ := parseDay(selection, now)
	if day == 0 {
		return calendarQuery{}, errCalendarArgs
	}
	label, offset := relativeDay(selection)
	start := today.AddDate(0, 0, offset)
	if label == "" {
		label = "周" + dayNames[day]
		start = monday.AddDate(0, 0, day-1)
	}
	return calendarQuery{selection: label, day: day, page: page, start: start}, nil
}

func parseCalendarArgs(arg string, now time.Time) (calendarQuery, error) {
	if len(arg) > 64 {
		return calendarQuery{}, errCalendarArgs
	}
	fields := strings.Fields(arg)
	switch len(fields) {
	case 0:
		return newCalendarQuery("", 1, now)
	case 1:
		return newCalendarQuery(fields[0], 1, now)
	case 2:
		page, err := strconv.Atoi(fields[1])
		if err == nil && fields[1][0] != '+' {
			return newCalendarQuery(fields[0], page, now)
		}
	}
	return calendarQuery{}, errCalendarArgs
}

func queryCalendar(ctx context.Context, query calendarQuery) (plugin.Result, error) {
	if err := ctx.Err(); err != nil {
		return plugin.Result{}, err
	}
	if backup := timelineCache.Load(); backup != nil && time.Now().Before(backup.expiresAt) {
		return backup.render(query)
	}
	calendar, err := loadCalendar(ctx)
	if errors.Is(err, errCalendarUnavailable) {
		return queryTimeline(ctx, query, err)
	}
	if err != nil {
		return plugin.Result{}, err
	}
	return renderCalendar(calendar, query)
}

type scheduledSubject struct {
	id    int64
	title string
	days  uint8
}

func scheduledSubjects(calendar []calendarDay, day int) (entries []scheduledSubject, hasDay bool) {
	first, last := 1, len(dayNames)-1
	if day != 0 {
		first, last = day, day
	}
	position := make(map[int64]int)
	for weekday := first; weekday <= last; weekday++ {
		mask := uint8(1 << weekday)
		for _, schedule := range calendar {
			if schedule.Weekday.ID != weekday {
				continue
			}
			hasDay = true
			for _, item := range schedule.Items {
				if item.ID <= 0 {
					continue
				}
				title := item.title()
				if title == "" {
					continue
				}
				if i, ok := position[item.ID]; ok {
					entries[i].days |= mask
					continue
				}
				position[item.ID] = len(entries)
				entries = append(entries, scheduledSubject{id: item.ID, title: title, days: mask})
			}
		}
	}
	return entries, hasDay
}

func (q calendarQuery) pages(count int) (int, error) {
	pages := max(1, (count+maxShows-1)/maxShows)
	if q.page > pages {
		return 0, fmt.Errorf("%s放送表没有第 %d 页（共 %d 页）", q.selection, q.page, pages)
	}
	return pages, nil
}

func (q calendarQuery) writeNavigation(reply *strings.Builder, pages int) {
	arg := dayArgs[q.day]
	switch q.selection {
	case "明日":
		arg = "tomorrow"
	case "昨日":
		arg = "yesterday"
	}
	if q.page > 1 {
		fmt.Fprintf(reply, "\n上一页：/bangumi %s %d", arg, q.page-1)
	}
	if q.page < pages {
		fmt.Fprintf(reply, "\n下一页：/bangumi %s %d", arg, q.page+1)
	}
}

func renderCalendar(calendar []calendarDay, query calendarQuery) (plugin.Result, error) {
	entries, hasDay := scheduledSubjects(calendar, query.day)
	pages, err := query.pages(len(entries))
	if err != nil {
		return plugin.Result{}, err
	}

	var reply strings.Builder
	fmt.Fprintf(&reply, "%s放送（北京时间", query.selection)
	if query.day != 0 && !strings.HasPrefix(query.selection, "周") {
		fmt.Fprintf(&reply, " · 周%s", dayNames[query.day])
	}
	fmt.Fprintf(&reply, "） · [Bangumi 放送表](<%s>)\n这是放送计划，不代表已上线或可观看。", calendarPage)
	switch {
	case !hasDay:
		reply.WriteString("\n放送表暂未提供所选时段的数据。")
	case len(entries) == 0:
		reply.WriteString("\n暂无可显示的放送条目。")
	default:
		fmt.Fprintf(&reply, "\n第 %d/%d 页 · 共 %d 个条目", query.page, pages, len(entries))
		start := (query.page - 1) * maxShows
		for i, entry := range entries[start:min(start+maxShows, len(entries))] {
			fmt.Fprintf(&reply, "\n%d. ", start+i+1)
			if query.day == 0 {
				writeWeekdays(&reply, entry.days)
				reply.WriteString(" · ")
			}
			writeSubject(&reply, entry.title, entry.id)
		}
		query.writeNavigation(&reply, pages)
		reply.WriteString(watchlistHint)
	}
	return plugin.Result{Text: reply.String()}, nil
}

func writeWeekdays(reply *strings.Builder, days uint8) {
	for day := 1; day < len(dayNames); day++ {
		mask := uint8(1 << day)
		if days&mask == 0 {
			continue
		}
		reply.WriteString("周")
		reply.WriteString(dayNames[day])
		days &^= mask
		if days != 0 {
			reply.WriteString("/")
		}
	}
}

func writeSubject(reply *strings.Builder, title string, id int64) {
	fmt.Fprintf(reply, "%s · `#%d` · [条目](<https://bgm.tv/subject/%d>)", title, id, id)
}
