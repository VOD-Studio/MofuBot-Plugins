package guard

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/ui"
)

const sourceAutomatic = "automatic"

func caseSource(kind string) string {
	switch kind {
	case KindExternal, KindReport, KindManual:
		return kind
	default:
		return sourceAutomatic
	}
}

type guardSummary struct {
	handled, trial, external, failed, untouched int
	automatic, manual, reports                  int
	waiting, pending, submitted                 int
	corrected, denied                           int
}

func yesterday(now time.Time) (from, to time.Time) {
	y, m, d := now.UTC().Date()
	to = time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	return to.AddDate(0, 0, -1), to
}

func (s *guardSummary) add(c Case, from, to int64) {
	if c.AppealState == appealPending {
		s.pending++
	}
	if c.AppealAt >= from && c.AppealAt < to {
		s.submitted++
	}
	if c.AppealReviewedAt >= from && c.AppealReviewedAt < to {
		switch {
		case c.AppealState == appealAccepted && c.Misjudged:
			s.corrected++
		case c.AppealState == appealRejected:
			s.denied++
		}
	}
	if c.State == Waiting {
		s.waiting++
	}
	if c.At < from || c.At >= to {
		return
	}
	switch caseSource(c.Kind) {
	case KindExternal:
		s.external++
		return
	case KindReport:
		s.reports++
	case KindManual:
		s.manual++
	default:
		s.automatic++
	}
	switch c.State {
	case Done, Expired, Undone:
		s.handled++
	case Trial:
		s.trial++
	case Failed:
		s.failed++
	default:
		s.untouched++
	}
}

func (g *Guard) summarize(ctx context.Context, group Group, from, to time.Time) (s guardSummary, err error) {
	err = each(ctx, g, cases, "", func(e plugin.Entry[Case]) bool {
		if group == (Group{}) || e.Value.Group == group {
			s.add(e.Value, from.Unix(), to.Unix())
		}
		return true
	})
	return s, err
}

type summaryMetric struct {
	label string
	value int
}

func (s guardSummary) metrics(l tongue) []summaryMetric {
	return []summaryMetric{
		{l.say("已执行（含到期或撤销）", "Applied (including expired or undone)", "実行済み（期限切れ・取消含む）"), s.handled},
		{l.say("试运行", "Trial only", "試運転のみ"), s.trial},
		{l.say("执行失败", "Failed", "実行失敗"), s.failed},
		{l.say("未执行（含待办或忽略）", "Not applied (including pending or ignored)", "未実行（確認待ち・無視を含む）"), s.untouched},
		{l.say("群内其他管理员操作", "External Telegram moderation", "Telegram での外部管理操作"), s.external},
		{l.say("自动规则记录", "Automatic rule cases", "自動ルールの記録"), s.automatic},
		{l.say("人工管理记录", "Manual moderation cases", "手動管理の記録"), s.manual},
		{l.say("成员举报记录", "Member report cases", "メンバーの通報記録"), s.reports},
		{l.say("新增申诉", "New appeals", "新規の申立て"), s.submitted},
		{l.say("确认误判", "Confirmed false positives", "確認された誤判定"), s.corrected},
		{l.say("申诉驳回", "Appeals denied", "却下した申立て"), s.denied},
	}
}

func (s guardSummary) lines(l tongue) []string {
	metrics := s.metrics(l)
	lines := make([]string, 0, len(metrics))
	for _, metric := range metrics {
		lines = append(lines, metric.label+": "+strconv.Itoa(metric.value))
	}
	return lines
}

func (l tongue) dailyTitle(from time.Time) string {
	return l.say("群管理简报", "Moderation digest", "グループ管理の集計") + " · " + from.Format(time.DateOnly) + " UTC"
}

func (g *Guard) summaryPage(ctx context.Context, r plugin.UIRequest, l tongue, groups []plugin.ChatRoom, group Group) (ui.Nodes, error) {
	out := ui.Nodes{}
	if groups != nil {
		selected := r.Param("group", "")
		if selected != "" {
			group = parseGroup(selected)
			if group.SiteID == "" || group.GroupID == "" {
				return ui.Nodes{ui.Empty{Title: l.say("找不到这个群", "Group not found", "グループが見つかりません")}}, nil
			}
		}
		out = append(out, ui.Filter{ID: "summary-group", Param: "group", Label: l.say("群", "Group", "グループ"), Value: selected, Options: groupOptions(l, groups)})
	}
	from, to := yesterday(g.now())
	s, err := g.summarize(ctx, group, from, to)
	if err != nil {
		return nil, err
	}
	stats := make(ui.Nodes, 0, 11)
	for _, m := range s.metrics(l) {
		stats = append(stats, ui.Stat{Label: m.label, Value: strconv.Itoa(m.value)})
	}
	return append(out,
		ui.Heading{Text: l.dailyTitle(from), Level: 2},
		ui.Text{Style: "note", Text: l.say("记录按登记日期统计；复核结果按复核日期统计。下方待办是当前数量。", "Cases use their recording date; appeal outcomes use the review date. The queue below is current.", "記録は登録日、申立ての結果は審査日で集計します。下の件数は現在の確認待ちです。")},
		ui.Grid{Min: "xs", Columns: 3, Children: stats},
		ui.Text{Text: fmt.Sprintf(l.say("当前待处理记录：%d · 待复核申诉：%d", "Current queue: %d cases · %d appeals", "現在の確認待ち：記録 %d 件・申立て %d 件"), s.waiting, s.pending)},
	), nil
}

var digests = plugin.Collection[string]{Name: "digests", Scope: plugin.PerPlugin}
var errDigestClaimed = errors.New("moderation digest already claimed")

// Claim before sending: after an ambiguous platform timeout, retrying could
// send yesterday's digest twice. The claim persists across process restarts.
func (g *Guard) daily(ctx context.Context) {
	from, to := yesterday(g.now())
	day := from.Format(time.DateOnly)
	rooms, err := g.Groups(ctx)
	if err != nil {
		warn("没有读取简报群组", err)
		return
	}
	type digest struct {
		room plugin.ChatRoom
		lang tongue
		sum  guardSummary
	}
	groups := make(map[Group]*digest)
	for _, room := range rooms {
		if !room.Online {
			continue
		}
		group := Group{room.SiteID, room.GroupID}
		set, _, err := g.Settings(ctx, group)
		if err != nil || !set.Daily || set.Off || set.GlobalPause {
			warn("没有读取群简报设置", err)
			continue
		}
		sent, _, err := digests.Get(ctx, g.host, group.key())
		if err != nil || sent >= day {
			warn("没有读取简报发送记录", err)
			continue
		}
		groups[group] = &digest{room: room, lang: tongue(set.DailyLang)}
	}
	if len(groups) == 0 {
		return
	}
	if err := each(ctx, g, cases, "", func(e plugin.Entry[Case]) bool {
		if d := groups[e.Value.Group]; d != nil {
			d.sum.add(e.Value, from.Unix(), to.Unix())
		}
		return true
	}); err != nil {
		warn("没有汇总群简报", err)
		return
	}
	for group, d := range groups {
		members, err := g.host.ChatPeople(ctx, plugin.ChatPeopleParams{Room: d.room.RoomRef})
		if err != nil {
			warn("没有查到接收简报的管理员", err)
			continue
		}
		recipients := map[string]struct{}{}
		for _, person := range members {
			if _, human := telegramHuman(person); human && person.Manage {
				recipients[person.ID] = struct{}{}
			}
		}
		if len(recipients) == 0 {
			continue
		}
		if err := digests.Update(ctx, g.host, group.key(), func(sent *string) error {
			if *sent >= day {
				return errDigestClaimed
			}
			*sent = day
			return nil
		}); err != nil {
			if !errors.Is(err, errDigestClaimed) {
				warn("没有记录简报发送", err)
			}
			continue
		}
		text := d.lang.dailyTitle(from) + "\n" + clip(d.room.Name, 80) + "\n\n" + strings.Join(d.sum.lines(d.lang), "\n")
		for id := range recipients {
			if g.manages(ctx, d.room.RoomRef, id) {
				_, err := g.host.ChatSend(ctx, plugin.ChatSendParams{Room: d.room.RoomRef, Person: id, Text: text, ChatStyle: plugin.ChatStyle{NoPreview: true}})
				warn("没有发送群简报", err)
			}
		}
	}
}
