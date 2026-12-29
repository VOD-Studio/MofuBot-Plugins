package board

import (
	"context"
	"strconv"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/ui"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/present"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/summary"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

func (g *Board) summaryPage(ctx context.Context, r plugin.UIRequest, l present.Language, groups []plugin.ChatRoom, group telegram.Group) (ui.Nodes, error) {
	out := ui.Nodes{}
	if groups != nil {
		selected := r.Param("group", "")
		if selected != "" {
			group = telegram.ParseGroup(selected)
			if group.SiteID == "" || group.GroupID == "" {
				return ui.Nodes{ui.Empty{Title: l.Say("找不到这个群", "Group not found", "グループが見つかりません")}}, nil
			}
		}
		out = append(out, ui.Filter{ID: "summary-group", Param: "group", Label: l.Say("群", "Group", "グループ"), Value: selected, Options: groupOptions(l, groups)})
	}
	from, to := summary.Yesterday(g.now())
	s, err := summary.Summarize(ctx, g.host, group, from, to)
	if err != nil {
		return nil, err
	}
	stats := make(ui.Nodes, 0, 11)
	for _, m := range s.Metrics(l) {
		stats = append(stats, ui.Stat{Label: m.Label, Value: strconv.Itoa(m.Value)})
	}
	return append(out,
		ui.Heading{Text: summary.Title(l, from), Level: 2},
		ui.Text{Style: "note", Text: l.Say("记录按登记日期统计；复核结果按复核日期统计。下方待办是当前数量。", "Cases use their recording date; appeal outcomes use the review date. The queue below is current.", "記録は登録日、申立ての結果は審査日で集計します。下の件数は現在の確認待ちです。")},
		ui.Grid{Min: "xs", Columns: 3, Children: stats},
		ui.Text{Text: s.Queue(l)},
	), nil
}
