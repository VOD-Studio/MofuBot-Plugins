package anime

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/internal/feed"
)

func watchFilter(args string) (string, int, error) {
	if len(args) > 64 {
		return "", 0, errors.New("追番筛选条件过长")
	}
	fields := strings.Fields(args)
	page := 1
	if n := len(fields); n > 0 {
		if p, err := strconv.Atoi(fields[n-1]); err == nil {
			page, fields = p, fields[:n-1]
		}
	}
	if len(fields) > 1 || page < 1 || page > (watchLimit+watchPage-1)/watchPage {
		return "", 0, errors.New("用法：/watchlist [all|watching|paused|finished|dropped|today|week] [页码]")
	}
	if len(fields) == 0 {
		return "all", page, nil
	}
	return strings.ToLower(fields[0]), page, nil
}

func (t *tracker) view(ctx context.Context, args string, scope plugin.Scope) (plugin.Result, error) {
	filter, page, err := watchFilter(args)
	if err != nil {
		return plugin.Result{}, err
	}
	list, err := t.store.Load(scope)
	if err != nil {
		return plugin.Result{}, err
	}
	if len(list) == 0 {
		return plugin.Result{Text: "还没有追番。用 /bangumi_search 查找动画，再发 /follow_anime #条目ID 加入。"}, nil
	}
	var rows []string
	status := map[string]string{"all": "全部", "watching": watching, "paused": paused, "finished": finished, "dropped": dropped}[filter]
	header := "我的追番 · " + status
	if status != "" {
		for i := len(list) - 1; i >= 0; i-- {
			if filter == "all" || list[i].Status == status {
				rows = append(rows, list[i].summary())
			}
		}
	} else {
		query, err := newCalendarQuery(filter, page, time.Now())
		if err != nil {
			return plugin.Result{}, errors.New("请选择 all、watching、paused、finished、dropped、today、week 或 mon 至 sun")
		}
		calendar, err := loadCalendar(ctx)
		if err != nil {
			return plugin.Result{}, err
		}
		header = "我的放送计划 · " + query.selection + "（Bangumi 周表，不代表平台已上线）"
		rows = list.schedule(calendar, query.day)
		if len(rows) == 0 {
			return plugin.Result{Text: header + "\n放送表中没有匹配的在追番剧。"}, nil
		}
	}
	var out strings.Builder
	fmt.Fprintf(&out, "%s · %d 部", header, len(rows))
	start := (page - 1) * watchPage
	if page > 1 && start >= len(rows) {
		return plugin.Result{}, errors.New("没有这一页，请从第 1 页开始查看")
	}
	end := min(start+watchPage, len(rows))
	for _, row := range rows[start:end] {
		out.WriteString("\n" + row)
	}
	if end < len(rows) {
		fmt.Fprintf(&out, "\n下一页：/watchlist %s %d", filter, page+1)
	}
	out.WriteString("\n/watch_progress #条目ID 集数 · /watch_detail #条目ID")
	return plugin.Result{Text: out.String()}, nil
}

func (list watchlist) schedule(calendar []calendarDay, day int) []string {
	active := make(map[int64]watchedShow)
	for _, show := range list {
		if show.Status == watching {
			active[show.ID] = show
		}
	}
	var rows []string
	entries, _ := scheduledSubjects(calendar, day)
	for _, item := range entries {
		if show, ok := active[item.id]; ok {
			var label strings.Builder
			writeWeekdays(&label, item.days)
			rows = append(rows, label.String()+" · "+show.summary())
		}
	}
	return rows
}

type episodeInfo struct {
	SubjectID int64  `json:"subject_id"`
	Kind      int    `json:"type"`
	Date      string `json:"airdate"`
	Name      string `json:"name"`
	NameCN    string `json:"name_cn"`
}

func (t *tracker) detail(ctx context.Context, key string, scope plugin.Scope) (plugin.Result, error) {
	list, err := t.store.Load(scope)
	if err != nil {
		return plugin.Result{}, err
	}
	i, err := list.find(strings.TrimSpace(key))
	if err != nil {
		return plugin.Result{}, err
	}
	show := list[i]
	var out strings.Builder
	fmt.Fprintf(&out, "%s · [Bangumi](<https://bgm.tv/subject/%d>)", show.summary(), show.ID)
	if show.Status == finished {
		return plugin.Result{Text: out.String()}, nil
	}
	var episodes struct {
		Data []episodeInfo `json:"data"`
	}
	url := fmt.Sprintf("%s/v0/episodes?subject_id=%d&type=0&limit=3&offset=%d", bangumiAPI, show.ID, show.Watched)
	if err := fetchBangumiJSON(ctx, url, &episodes, errors.New("无法获取分集排期")); err != nil {
		out.WriteString("\n暂时无法获取分集排期，以上为本地记录。")
		return plugin.Result{Text: out.String()}, nil
	}
	out.WriteString(nextEpisodes(show, episodes.Data))
	return plugin.Result{Text: out.String()}, nil
}

func nextEpisodes(show watchedShow, episodes []episodeInfo) string {
	var out strings.Builder
	for i, episode := range episodes[:min(3, len(episodes))] {
		if episode.SubjectID != show.ID || episode.Kind != 0 {
			continue
		}
		date := episode.Date
		if _, err := time.Parse(time.DateOnly, date); err != nil {
			date = "日期待定"
		}
		name := feed.PlainText(episode.NameCN, 60)
		if name == "" {
			name = feed.PlainText(episode.Name, 60)
		}
		fmt.Fprintf(&out, "\n第 %d 集 · %s %s", show.Watched+i+1, date, name)
	}
	if out.Len() == 0 {
		return "\n尚无后续正片信息。"
	}
	return "\n接下来的正片（按 Bangumi 顺序，排期不代表平台已上线）" + out.String()
}
