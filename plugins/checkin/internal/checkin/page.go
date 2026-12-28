package checkin

import (
	"cmp"
	"context"
	"slices"
	"strconv"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

// boardLimit 是后台页面里最多列出的人数。
const boardLimit = 50

// words 是后台页面的文字，不认识的语言用英文。
type words struct{ today, people, points, title, empty, streak, days, score string }

var boardWords = map[string]words{
	"zh": {"今天签到", "签过到的人", "一共发出的积分", "积分最多", "还没有人在群里签到。", "连续 ", " 天", " 分"},
	"en": {"checked in today", "people so far", "points given", "Most points", "Nobody has checked in from a chat room yet.", "Streak ", " days", " points"},
	"ja": {"今日チェックイン", "これまでの人数", "配ったポイント", "ポイント上位", "まだルームでチェックインした人がいません。", "連続 ", " 日", " ポイント"},
}

// board 汇总全部网站和聊天室的签到。同一个人在几个聊天室里签到，积分加在一起。
func (c *checkin) board(_ context.Context, p plugin.PageParams) (plugin.Page, error) {
	type total struct {
		name           string
		points, streak int
		today          bool
	}
	day := c.today()
	people := map[string]*total{}
	err := c.store.Each(func(data *ledger) {
		for id, m := range data.Members {
			t := people[id]
			if t == nil {
				t = &total{}
				people[id] = t
			}
			signed := m.Months[day.Format(monthLayout)]&dayMask(day.Day()) != 0
			last := day
			if !signed {
				last = day.AddDate(0, 0, -1)
			}
			t.name, t.points = cmp.Or(t.name, m.Name), t.points+m.Points
			t.streak, t.today = max(t.streak, m.streakThrough(last)), t.today || signed
		}
	})
	if err != nil {
		return plugin.Page{}, err
	}
	w, ok := boardWords[p.Lang]
	if !ok {
		w = boardWords["en"]
	}
	today, points := 0, 0
	var named []*total
	for _, t := range people {
		points += t.points
		if t.today {
			today++
		}
		if t.name != "" {
			named = append(named, t)
		}
	}
	slices.SortFunc(named, func(a, b *total) int { return cmp.Or(b.points-a.points, cmp.Compare(a.name, b.name)) })
	list := plugin.Section{Wide: true, Title: w.title, Numbered: true}
	for _, t := range named[:min(len(named), boardLimit)] {
		item := plugin.Item{Title: t.name, Tag: &plugin.Tag{Text: strconv.Itoa(t.points) + w.score, Tone: "lemon"}}
		if t.streak > 0 {
			item.Text = w.streak + strconv.Itoa(t.streak) + w.days
		}
		list.Items = append(list.Items, item)
	}
	if len(list.Items) == 0 {
		list.Text = w.empty
	}
	return plugin.Page{Sections: []plugin.Section{
		{Stats: []plugin.Stat{{Value: strconv.Itoa(today), Label: w.today}, {Value: strconv.Itoa(len(people)), Label: w.people}, {Value: strconv.Itoa(points), Label: w.points}}},
		list,
	}}, nil
}
