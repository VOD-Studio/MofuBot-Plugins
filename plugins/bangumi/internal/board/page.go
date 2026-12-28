// Package board provides an admin-only view of public sources. It never opens user stores.
package board

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/bangumi/internal/anime"
	"github.com/VOD-Studio/mofubot-plugins/plugins/bangumi/internal/bilibili"
)

type report struct {
	week  anime.Week
	posts bilibili.PostStatus
	at    time.Time
}

type board struct {
	posts    *bilibili.Watcher
	checking atomic.Bool
	latest   atomic.Pointer[report]
}

func Register(p *plugin.Plugin, posts *bilibili.Watcher) {
	b := &board{posts: posts}
	p.Pages = append(p.Pages, plugin.PageHandler{ID: "schedule", Open: b.open, Act: b.act})
	p.Health = b.health
}

func (b *board) health(ctx context.Context) []plugin.Health {
	checkCtx, cancel := context.WithTimeout(ctx, 9*time.Second)
	defer cancel()
	var result report
	var group sync.WaitGroup
	group.Go(func() { result.week = anime.CheckWeek(checkCtx) })
	group.Go(func() { result.posts = b.posts.CheckPosts(checkCtx) })
	group.Wait()
	postNote := ""
	switch result.posts {
	case bilibili.Restricted:
		postNote = "匿名接口被限流"
	case bilibili.Unavailable:
		postNote = "动态源暂时不可用"
	}
	return []plugin.Health{
		{Name: "Bangumi", OK: result.week.Bangumi, Note: noteIf(!result.week.Bangumi, "放送表暂时不可用")},
		{Name: "Bilibili Schedule", OK: result.week.Bili, Note: noteIf(!result.week.Bili, "备用排期暂时不可用")},
		{Name: "Bilibili Posts", OK: result.posts == bilibili.Available, Note: postNote},
	}
}

func noteIf(cond bool, msg string) string {
	if cond {
		return msg
	}
	return ""
}

func (b *board) open(_ context.Context, p plugin.PageParams) (plugin.Page, error) {
	return b.render(labels(p.Lang), b.latest.Load(), -1), nil
}

// Only completed checks are shared between admins. Day selection belongs to the request.
func (b *board) act(ctx context.Context, p plugin.PageParams) (plugin.Page, error) {
	w := labels(p.Lang)
	switch p.Action {
	case "day":
		day, err := strconv.Atoi(p.Value)
		if err != nil || day < 0 || day >= 7 {
			return plugin.Page{}, errors.New(w.invalid)
		}
		return b.render(w, b.latest.Load(), day), nil
	case "check":
		if !b.checking.CompareAndSwap(false, true) {
			return plugin.Page{}, errors.New(w.busy)
		}
		defer b.checking.Store(false)
		ctx, cancel := context.WithTimeout(ctx, 9*time.Second)
		defer cancel()
		var result report
		var group sync.WaitGroup
		group.Go(func() { result.week = anime.CheckWeek(ctx) })
		group.Go(func() { result.posts = b.posts.CheckPosts(ctx) })
		group.Wait()
		if err := ctx.Err(); err != nil {
			return plugin.Page{}, err
		}
		result.at = time.Now().In(result.week.Monday.Location())
		b.latest.Store(&result)
		return b.render(w, &result, -1), nil
	default:
		return plugin.Page{}, errors.New(w.invalid)
	}
}

func (b *board) render(w *words, r *report, day int) plugin.Page {
	source := w.direct
	if b.posts.UsesRSSHub() {
		source = w.rss
	}
	checks := plugin.Section{
		Title: w.sources, Text: w.disclosure,
		Items:   []plugin.Item{{Title: "Bangumi"}, {Title: w.bili}, {Title: source}},
		Buttons: []plugin.Button{{Action: "check", Label: w.check, Icon: "refresh", Primary: true}},
	}
	if r == nil {
		return plugin.Page{Sections: []plugin.Section{checks, {
			Wide: true, Title: w.start, Text: w.intro,
			Items: []plugin.Item{{Title: "/bangumi", Text: w.today}, {Title: "/bangumi week", Text: w.week}, {Title: "/bili", Text: w.guide}},
		}}}
	}
	checks.Text = r.at.Format("2006-01-02 15:04:05 -07:00") + "\n" + w.disclosure
	for i, ok := range []bool{r.week.Bangumi, r.week.Bili, r.posts == bilibili.Available} {
		row := &checks.Items[i]
		if ok {
			row.Tag = &plugin.Tag{Text: w.ok, Tone: "mint"}
		} else {
			row.Tag = &plugin.Tag{Text: w.failed, Tone: "peach"}
			row.Text = w.failures[i]
		}
	}
	if r.posts == bilibili.Restricted {
		checks.Items[2].Tag = &plugin.Tag{Text: w.limited, Tone: "lemon"}
		checks.Items[2].Text = w.limitHelp
	}
	header := r.schedule(w, day)
	rows := header.Items
	header.Items = nil
	page := plugin.Page{Sections: []plugin.Section{checks, header}}
	if len(rows) != 0 {
		page.Sections = append(page.Sections, plugin.Section{Wide: true, Items: rows})
	}
	return page
}

func (r *report) schedule(w *words, day int) plugin.Section {
	s := plugin.Section{Wide: true, Title: w.start}
	if !r.week.Bangumi && !r.week.Bili {
		s.Text = w.offline
		return s
	}
	if day < 0 {
		day = (int(r.at.Weekday()) + 6) % 7
	}
	date := r.week.Monday.AddDate(0, 0, day)
	s.Title = fmt.Sprintf("%s · %s", date.Format("01-02"), w.days[day])
	s.Text = w.primary
	if !r.week.Bangumi {
		s.Text = w.backup
	}
	for i, name := range w.days {
		s.Buttons = append(s.Buttons, plugin.Button{Action: "day", Value: strconv.Itoa(i), Label: name, Primary: i == day})
	}
	for _, entry := range r.week.Days[day] {
		item := plugin.Item{Title: entry.Title, Text: entry.Detail}
		if entry.Delayed {
			item.Tag = &plugin.Tag{Text: w.delayed, Tone: "lemon"}
		}
		s.Items = append(s.Items, item)
	}
	if len(s.Items) == 0 {
		s.Text += "\n" + w.empty
	}
	return s
}
