package board

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/ui"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/policy"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/present"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/storage"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/summary"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

const perPage = 30

func (g *Board) logPage(ctx context.Context, r plugin.UIRequest, l present.Language, groups []plugin.ChatRoom) (ui.Nodes, error) {
	key := r.Param("group", "")
	group := telegram.ParseGroup(key)
	if key != "" && (group.SiteID == "" || group.GroupID == "") {
		return ui.Nodes{ui.Empty{Title: l.Say("找不到这个群", "Group not found", "グループが見つかりません")}}, nil
	}
	set, _, err := policy.Read(ctx, g.host, group)
	if err != nil {
		return nil, err
	}
	to := "/daily"
	if key != "" {
		to += "?" + url.Values{"group": {key}}.Encode()
	}
	out := ui.Nodes{ui.Button{ID: "daily-summary", Label: l.Say("查看昨日简报", "View yesterday's digest", "昨日の集計を見る"), Icon: "calendar", Action: ui.Action{To: to}}}
	if len(groups) == 0 {
		out = append(out, ui.Empty{
			Title: l.Say("还没有看到群", "No groups yet", "グループがまだありません"), Icon: "plane",
			Text: l.Say("在 Telegram 里把机器人拉进群并设为管理员，打开“删除消息”和“封禁用户”。有人说话以后，群就会出现在这里。", "Add the bot to a Telegram group as an admin who can delete messages and ban users. The group shows up here once someone talks.", "Telegram のグループにボットを管理者として追加し、「メッセージの削除」と「ユーザーのブロック」を許可します。だれかが話すとここに表示されます。"),
		})
	} else if !set.Enforce && !set.Off && !set.GlobalPause {
		title := l.Say("本群正在试运行：只记录，不动手", "This group is in trial mode: records only", "このグループは試運転中：記録のみ")
		if key == "" {
			title = l.Say("共用规则正在试运行；独立设置的群可能不同", "Shared rules are in trial mode; groups with their own rules may differ", "共通ルールは試運転中です。独自ルールのグループは異なる場合があります")
		}
		out = append(out, ui.Container{Surface: "card", Tone: ui.Lemon, Children: ui.Nodes{
			ui.Text{Style: "title", Text: title},
			ui.Text{Text: l.Say("看几天记录，没有误伤再到“规则”里正式开始。", "Watch the log for a few days. When nothing is flagged by mistake, start for real under Rules.", "数日記録を見て、誤検出がなければ「ルール」で本番に切り替えます。")},
		}})
	}
	page, err := g.casePage(ctx, r, l, group, true)
	if err != nil {
		return nil, err
	}
	return append(append(out, groupFilter(l, key, groups)), page...), nil
}

func groupFilter(l present.Language, key string, groups []plugin.ChatRoom) ui.Filter {
	return ui.Filter{ID: "group", Param: "group", Label: l.Say("群", "Group", "グループ"), Value: key, Options: groupOptions(l, groups)}
}

func (g *Board) casePage(ctx context.Context, r plugin.UIRequest, l present.Language, group telegram.Group, desk bool) (ui.Nodes, error) {
	state, source, after := r.Param("state", ""), r.Param("source", ""), r.Param("after", "")
	appeals := r.Route.Path == "/appeals"
	appeal := r.Param("appeal", record.AppealPending)
	if appeal != record.AppealAccepted && appeal != record.AppealRejected && appeal != "all" {
		appeal = record.AppealPending
	}
	items := make([]ui.Moment, 0, perPage)
	next := ""
	now := g.now().UTC()
	week, to := now.AddDate(0, 0, -7).Unix(), now.Unix()+1
	var status summary.Counts
	err := storage.Each(ctx, g.host, record.Cases, "", func(e plugin.Entry[record.Case]) bool {
		c := e.Value
		if group != (telegram.Group{}) && c.Group != group {
			return true
		}
		if !appeals {
			status.Add(c, week, to)
		}
		if after != "" && e.Key <= after {
			return true
		}
		if appeals {
			if c.AppealState == "" || (appeal != "all" && c.AppealState != appeal) {
				return true
			}
		} else if (state != "" && c.State != state) || (source != "" && summary.Source(c.Kind) != source) {
			return true
		}
		if len(items) < perPage {
			items = append(items, moment(l, e.Key, c, desk))
		} else if next == "" {
			next = items[len(items)-1].Key
			return !appeals
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	out := ui.Nodes{}
	if appeals {
		out = append(out, ui.Filter{ID: "appeal-state", Param: "appeal", Label: l.Say("复核状态", "Review status", "審査状況"), Value: appeal, Options: []ui.Option{
			{Value: record.AppealPending, Label: l.AppealStatus(record.AppealPending)},
			{Value: record.AppealAccepted, Label: l.AppealStatus(record.AppealAccepted)},
			{Value: record.AppealRejected, Label: l.AppealStatus(record.AppealRejected)},
			{Value: "all", Label: l.Say("所有申诉", "All appeals", "すべての申立て")},
		}})
	} else {
		out = append(out,
			ui.Grid{Min: "xs", Columns: 3, Children: ui.Nodes{
				ui.Stat{Value: strconv.Itoa(status.Handled), Label: l.Say("近 7 天已执行", "Applied in 7 days", "過去 7 日間の実行")},
				ui.Stat{Value: strconv.Itoa(status.Trial), Label: l.Say("近 7 天试运行", "Trial hits in 7 days", "過去 7 日間の試運転")},
				ui.Stat{Value: strconv.Itoa(status.Waiting), Label: l.Say("当前待处理", "Needs action now", "現在の対応待ち")},
			}},
			ui.Filter{ID: "state", Param: "state", Label: l.Say("状态", "Status", "状態"), Value: state, Options: []ui.Option{
				{Value: "", Label: l.Say("全部", "All", "すべて")},
				{Value: record.Waiting, Label: l.Say("等你看", "Needs a look", "確認待ち")},
				{Value: record.Trial, Label: l.Say("试运行", "Trial", "試運転")},
				{Value: record.Done, Label: l.Say("已处理或外部操作", "Completed or external", "処理済みまたは外部操作")},
				{Value: record.Failed, Label: l.Say("没有成功", "Failed", "失敗")},
				{Value: record.Undone, Label: l.Say("已撤销", "Undone", "取り消し済み")},
				{Value: record.Expired, Label: l.Say("期限已到", "Term ended", "期限終了")},
				{Value: record.Ignored, Label: l.Say("没问题", "Fine", "問題なし")},
			}},
			ui.Filter{ID: "source", Param: "source", Label: l.Say("来源", "Source", "記録元"), Value: source, Options: []ui.Option{
				{Value: "", Label: l.Say("全部", "All", "すべて")},
				{Value: summary.SourceAutomatic, Label: l.Say("自动规则", "Automatic rules", "自動ルール")},
				{Value: record.KindManual, Label: l.Say("人工操作", "Manual moderation", "手動管理")},
				{Value: record.KindReport, Label: l.Say("举报", "Member reports", "通報")},
				{Value: record.KindExternal, Label: l.Say("Telegram 群内操作", "External Telegram actions", "Telegram 側の操作")},
			}},
		)
	}
	return append(out, ui.Timeline{ID: "log", Items: items, Page: &ui.Paging{Param: "after", Next: next}, Empty: ui.Nodes{ui.Empty{Title: l.Say("没有记录", "Nothing here", "記録はありません"), Icon: "check"}}}), nil
}

func plain(p plugin.ChatPerson) string {
	out := record.Clip(strings.TrimSpace(p.Name), 60)
	if p.Username != "" {
		out = strings.TrimSpace(out + " @" + p.Username)
	}
	if out == "" {
		out = p.ID
	}
	return out
}

func moment(l present.Language, id string, c record.Case, desk bool) ui.Moment {
	state, tone := state(l, c)
	out := ui.Moment{
		Key: id, At: time.Unix(c.At, 0).UTC().Format(time.RFC3339), Title: plain(c.Person),
		Children: ui.Nodes{ui.Row{Children: ui.Nodes{ui.Tag{Text: state, Tone: tone}}}},
	}
	about := l.Say("来源：", "Source: ", "記録元：") + l.Kind(c.Kind)
	if c.RoomName != "" {
		about += " · " + c.RoomName
	}
	if desk && c.By != "" {
		about += " · " + l.Say("提交人 ", "submitted by ", "提出者 ") + c.By
	}
	if c.Last != "" {
		about += " · " + l.Say("处理的人 ", "handled by ", "対応者 ") + c.Last
	}
	if desk && c.ActorID != "" {
		about += " · " + l.Say("操作人编号 ", "actor ID ", "操作した人の ID ") + c.ActorID
	}
	if desk && c.LiftAction() != "" {
		about += " · " + l.Say("Telegram 编号 ", "Telegram ID ", "Telegram ID ") + c.Person.ID
	}
	if c.Until > 0 {
		about += " · " + l.Say("期限 ", "term ends ", "期限 ") + time.Unix(c.Until, 0).UTC().Format(time.RFC3339)
	}
	if c.Text != "" {
		out.Children = append(out.Children, ui.Text{Text: c.Text, Lines: 4})
	}
	if len(c.Hits) > 0 {
		out.Children = append(out.Children, ui.Text{Style: "note", Text: why(l, c.Hits)})
	}
	if c.State == record.Waiting && c.Action != "" {
		out.Children = append(out.Children, ui.Text{Style: "note", Text: l.Say("尚未对成员执行这项处罚，须由管理员确认。", "The suggested penalty has not been applied. An admin must confirm it.", "提案された処分はまだ実行されていません。管理者が確認してください。")})
	} else if c.Note != "" {
		out.Children = append(out.Children, ui.Text{Style: "note", Text: c.Note})
	}
	out.Children = append(out.Children, ui.Text{Style: "note", Tone: ui.Muted, Text: about})
	if c.AppealState != "" {
		status := l.AppealStatus(c.AppealState)
		if c.Misjudged {
			status += " · " + l.Say("确认误判", "Confirmed false positive", "誤判定を確認")
		}
		if c.Reviewer != "" {
			status += " · " + l.Say("复核人：", "Reviewed by: ", "審査：") + c.Reviewer
		}
		out.Children = append(out.Children, ui.Text{Style: "title", Text: status}, ui.Text{Text: c.Appeal})
		if c.AppealState == record.AppealPending {
			out.Menu = append(out.Menu, item(l, id, record.AcceptAppeal, c), item(l, id, record.RejectAppeal, c))
		}
	}
	if desk {
		if len(c.Reporters) > 0 {
			out.Children = append(out.Children, ui.Text{Style: "note", Text: l.Say("已登记举报人：", "Registered reporters: ", "登録済みの通報者：") + strings.Join(c.Reporters, ", ")})
		}
		if len(c.History) > 0 {
			out.Children = append(out.Children, ui.Text{Style: "note", Text: l.Say("操作记录", "Audit trail", "操作履歴")})
			for _, event := range c.History {
				out.Children = append(out.Children, ui.Text{Style: "note", Text: event})
			}
		}
	}
	for _, action := range c.Choices() {
		out.Menu = append(out.Menu, item(l, id, action, c))
	}
	return out
}

func item(l present.Language, id, action string, c record.Case) ui.MenuItem {
	out := ui.MenuItem{Action: ui.Action{Do: "decide", Args: map[string]any{"id": id, "action": action}}}
	var scope string
	switch action {
	case record.Undo:
		out.Label = l.Say("撤销", "Undo", "取り消す")
		scope = undoScope(l, c)
	case record.Ignore:
		out.Label = l.Say("没问题", "It's fine", "問題なし")
	case record.Trust:
		out.Label = l.Say("以后都放行这个人", "Always trust this person", "今後この人を許可")
		scope = undoScope(l, c) + " " + l.Say("以后也会跳过对该成员的自动检查。", "Future automatic checks will also skip this member.", "今後はこのメンバーに対する自動確認も行いません。")
	case record.Delete:
		out.Label = l.Say("删消息", "Delete the message", "メッセージを削除")
		scope = l.Say("被删除的消息无法恢复。", "Deleted messages cannot be restored.", "削除したメッセージは復元できません。")
	case record.Mute:
		out.Label = l.Say("禁言", "Mute", "ミュート")
		scope = l.Say("在本群禁言，时长按当前群规则。", "Restricts the member in this group for the duration in the current group rules.", "現在のグループルールに定めた時間、このグループでの発言を制限します。")
	case record.Hold:
		out.Label, out.Danger = l.Say("禁言等待复核", "Mute pending review", "審査までミュート"), true
		scope = l.Say("在本群禁言，直到管理员解除。", "Restricts the member in this group until an admin lifts it.", "管理者が解除するまで、このグループでの発言を制限します。")
	case record.Kick:
		out.Label, out.Danger = l.Say("移出群", "Remove from the group", "退出させる"), true
		scope = l.Say("成员会从本群移出，但可以重新加入；撤销不会自动把对方带回群。", "Removes the member from this group. They may rejoin; undo cannot bring them back.", "メンバーをこのグループから外します。再参加は可能ですが、取り消しても自動では戻りません。")
	case record.Ban:
		out.Label, out.Danger = l.Say("封禁", "Ban", "BAN"), true
		scope = l.Say("封禁会阻止对方加入本群。Telegram 也可能删除对方以前的发言，解封不能恢复。", "The member cannot rejoin this group. Telegram may also delete their past messages; unbanning does not restore them.", "このグループには再参加できなくなります。過去の発言も削除される場合があり、BAN を解除しても戻りません。")
	case record.AcceptAppeal:
		out.Label = l.Say("通过申诉并记为误判", "Accept and mark as a false positive", "承認して誤判定として記録")
		scope = undoScope(l, c)
	case record.RejectAppeal:
		out.Label, out.Danger = l.Say("驳回申诉", "Deny appeal", "申立てを却下"), true
		scope = l.Say("保留本案现状，此申诉将关闭。", "Leaves the current case as-is and closes this appeal.", "現在の処分記録は変えず、申立てを終了します。")
	}
	if scope != "" {
		target := plain(c.Person)
		if c.RoomName != "" {
			target += " · " + c.RoomName
		}
		out.Action.Confirm = &ui.Confirm{Title: out.Label + " · " + target, Label: out.Label, Text: scope, Danger: out.Danger}
	}
	return out
}

func undoScope(l present.Language, c record.Case) string {
	switch c.LiftAction() {
	case plugin.ModerateUnmute:
		return l.Say("解除本案的发言限制，撤回本案计次；不会恢复已删除的消息。", "Lifts this case's restriction and removes its strike. Deleted messages cannot be restored.", "この記録の発言制限と違反カウントを取り消します。削除した発言は戻りません。")
	case plugin.ModerateUnban:
		return l.Say("解除本案的封禁，撤回本案计次；不会恢复已删除的消息，也不会自动让成员回群。", "Lifts this case's ban and removes its strike. Deleted messages and membership cannot be restored.", "この記録の BAN と違反カウントを取り消します。削除した発言や参加状態は戻りません。")
	default:
		return l.Say("只撤回本案计次（如有）。不解除其他处罚、不恢复已删除的消息，也不会自动让成员回群。", "Removes only this case's strike, if any. It does not lift other penalties, restore deleted messages, or rejoin the group for the member.", "この記録の違反カウントだけを取り消します。他の処分、削除された発言、参加状態は戻りません。")
	}
}

func state(l present.Language, c record.Case) (string, string) {
	switch c.State {
	case record.Waiting:
		if c.Action != "" {
			return l.Say("待确认：", "Needs confirmation: ", "要確認：") + l.Action(c, true), ui.Lemon
		}
		return l.Say("等你看", "Needs a look", "確認待ち"), ui.Lemon
	case record.Trial:
		return l.Say("试运行会", "Trial: would ", "試運転：") + l.Action(c, true), ui.Sky
	case record.Done:
		if c.Kind == record.KindExternal {
			return l.Action(c, false), ui.Sky
		}
	case record.Ignored:
		return l.Say("没问题", "Fine", "問題なし"), ui.Muted
	case record.Undone:
		return l.Say("已撤销", "Undone", "取り消し済み"), ui.Muted
	case record.Expired:
		return l.Say("期限已到", "Term ended", "期限終了"), ui.Muted
	case record.Failed:
		return l.Say("没有成功", "Failed", "失敗"), ui.Danger
	}
	return l.Action(c, false), ui.Mint
}
