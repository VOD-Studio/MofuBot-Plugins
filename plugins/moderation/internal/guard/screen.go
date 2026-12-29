package guard

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/rules"
	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/ui"
)

// tongue 按后台的语言选一种写法。
type tongue string

func (l tongue) say(zh, en, ja string) string {
	switch l {
	case "", "zh": // 聊天平台不一定提供语言，沿用群管其他命令的中文。
		return zh
	case "ja":
		return ja
	}
	return en
}

const perPage = 30

func (g *Guard) open(ctx context.Context, r plugin.UIRequest) (ui.View, error) {
	l := tongue(r.Lang)
	if r.Viewer.Audience != plugin.ForAdmin {
		return ui.View{Children: ui.Nodes{ui.Empty{Title: l.deskDenied()}}}, nil
	}
	view := ui.View{Nav: []ui.NavItem{
		{Label: l.say("记录", "Log", "記録"), To: "/", Icon: "diary"},
		{Label: l.say("申诉复核", "Appeals", "申立て"), To: "/appeals", Icon: "inbox"},
		{Label: l.say("规则", "Rules", "ルール"), To: "/rules", Icon: "check"},
		{Label: l.say("放行的人", "Trusted", "許可した人"), To: "/people", Icon: "persona"},
		{Label: l.say("试一试", "Try it", "試す"), To: "/try", Icon: "search"},
	}}
	groups, err := g.Groups(ctx)
	if err != nil {
		return view, err
	}
	switch r.Route.Path {
	case "/rules":
		view.Children, err = g.rulesPage(ctx, r, l, groups)
	case "/people":
		view.Children, err = g.peoplePage(ctx, l, groups)
	case "/try":
		view.Children = tryPage(l)
	case "/daily":
		view.Children, err = g.summaryPage(ctx, r, l, groups, Group{})
	case "/appeals":
		key := r.Param("group", "")
		group := parseGroup(key)
		if key != "" && (group.SiteID == "" || group.GroupID == "") {
			view.Children = ui.Nodes{ui.Empty{Title: l.say("找不到这个群", "Group not found", "グループが見つかりません")}}
			return view, nil
		}
		view.Children, err = g.casePage(ctx, r, l, group, true)
		view.Children = append(ui.Nodes{groupFilter(l, key, groups)}, view.Children...)
	default:
		view.Children, err = g.logPage(ctx, r, l, groups)
	}
	return view, err
}

func groupOptions(l tongue, groups []plugin.ChatRoom) []ui.Option {
	out := append(make([]ui.Option, 0, 1+len(groups)), ui.Option{Value: "", Label: l.say("所有群", "All groups", "すべてのグループ")})
	for _, v := range groups {
		out = append(out, ui.Option{Value: Group{v.SiteID, v.GroupID}.key(), Label: v.Name})
	}
	return out
}

// 记录的状态和颜色。
func (l tongue) state(c Case) (string, string) {
	switch c.State {
	case Waiting:
		if c.Action != "" {
			return l.say("待确认：", "Needs confirmation: ", "要確認：") + l.action(c, true), ui.Lemon
		}
		return l.say("等你看", "Needs a look", "確認待ち"), ui.Lemon
	case Trial:
		return l.say("试运行会", "Trial: would ", "試運転：") + l.action(c, true), ui.Sky
	case Done:
		if c.Kind == KindExternal {
			return l.action(c, false), ui.Sky
		}
	case Ignored:
		return l.say("没问题", "Fine", "問題なし"), ui.Muted
	case Undone:
		return l.say("已撤销", "Undone", "取り消し済み"), ui.Muted
	case Expired:
		return l.say("期限已到", "Term ended", "期限終了"), ui.Muted
	case Failed:
		return l.say("没有成功", "Failed", "失敗"), ui.Danger
	}
	return l.action(c, false), ui.Mint
}

func (l tongue) action(c Case, would bool) string {
	hours := strconv.Itoa(c.Hours)
	pick := func(zh, en, ja string) string {
		if !would && l == "zh" {
			return "已" + zh
		}
		return l.say(zh, en, ja)
	}
	switch c.Action {
	case Mute:
		if c.Kind == KindExternal {
			return l.say("Telegram 权限受限", "Restricted on Telegram", "Telegram での権限制限")
		}
		if c.Until > 0 && c.AppliedAt > 0 {
			seconds := c.Until - time.Unix(0, c.AppliedAt).Unix()
			if seconds > 0 && seconds%3600 != 0 {
				minutes := strconv.FormatInt(seconds/60, 10)
				return pick("禁言 "+minutes+" 分钟", "mute "+minutes+"m", minutes+" 分ミュート")
			}
		}
		if c.Hours == 0 {
			return pick("禁言", "mute", "ミュート")
		}
		return pick("禁言 "+length(c.Hours), "mute "+hours+"h", hours+" 時間ミュート")
	case Hold:
		return pick("禁言，等管理员决定", "mute until an admin decides", "管理者が決めるまでミュート")
	case Kick:
		return pick("移出群", "remove", "退出")
	case Ban:
		return pick("封禁", "ban", "BAN")
	case Warn:
		return pick("警告", "warn", "警告")
	case plugin.ModerateUnmute:
		return l.say("Telegram 限制解除", "Telegram restrictions lifted", "Telegram での制限を解除")
	case plugin.ModerateUnban:
		return pick("解除封禁", "unbanned", "BAN 解除")
	case "changed":
		return pick("记录身份变更", "membership changed", "メンバー権限変更")
	case Delete:
		return pick("删消息", "delete", "削除")
	}
	return l.say("已记录", "Recorded", "記録済み")
}

func (l tongue) kind(kind string) string {
	switch kind {
	case KindSuspect:
		return l.say("可能是广告", "Maybe an ad", "広告かも")
	case KindReport:
		return l.say("有人举报", "Reported", "通報")
	case KindManual:
		return l.say("管理员处罚", "By an admin", "管理者の操作")
	case KindName:
		return l.say("进群的名字", "Name on joining", "参加時の名前")
	case KindCheck:
		return l.say("没有通过入群验证", "Didn't pass the join check", "参加確認を通過せず")
	case KindExternal:
		return l.say("Telegram 群内操作（机器人没有执行）", "External Telegram action (not by this bot)", "Telegram 側の操作（ボットは実行していません）")
	}
	return l.say("广告", "Ad", "広告")
}

func (l tongue) reason(rule string) string {
	switch rule {
	case rules.Contact:
		return l.say("留联系方式", "contact details", "連絡先")
	case rules.Reach:
		return l.say("让人私聊", "asks for a DM", "DM への誘導")
	case rules.Lure:
		return l.say("赚钱和福利", "money or perks", "儲け話や特典")
	case rules.Trade:
		return l.say("灰产", "shady trade", "違法な取引")
	case rules.Adult:
		return l.say("色情", "adult", "アダルト")
	case rules.Gamble:
		return l.say("博彩", "gambling", "ギャンブル")
	case rules.Split:
		return l.say("把词拆开写", "words split up", "語を分割")
	case rules.Name:
		return l.say("名字像广告", "ad-like name", "広告のような名前")
	case rules.Invite:
		return l.say("拉人的网址", "invite link", "招待リンク")
	case rules.Link:
		return l.say("没放行的网址", "link not on the list", "許可のないリンク")
	case rules.Short:
		return l.say("短网址", "short link", "短縮リンク")
	case rules.Forward:
		return l.say("转发", "forwarded", "転送")
	case rules.Quote:
		return l.say("引用别处的话", "quote from elsewhere", "外部の引用")
	case rules.Card:
		return l.say("名片", "contact card", "連絡先カード")
	case rules.Story:
		return l.say("动态", "story", "ストーリー")
	case rules.Via:
		return l.say("借机器人发的", "sent via a bot", "ボット経由")
	case rules.Poll:
		return l.say("投票", "poll", "投票")
	case rules.QR:
		return l.say("图片里的二维码", "QR code in a picture", "画像の QR コード")
	case rules.Repeat:
		return l.say("刷屏", "repeated", "連投")
	case rules.Newcomer:
		return l.say("新人", "newcomer", "新人")
	case rules.Custom:
		return l.say("你设的关键词", "your own word", "登録した語")
	}
	return l.say("新人不能发网址和转发", "newcomers can't post links", "新人はリンク不可")
}

func (l tongue) why(hits []rules.Hit) string {
	out := make([]string, 0, len(hits))
	for _, h := range hits {
		text := l.reason(h.Rule)
		if h.Detail != "" {
			text += l.say("“", " “", "「") + clip(strings.ReplaceAll(h.Detail, "\n", " "), 40) + l.say("”", "”", "」")
		}
		out = append(out, text)
	}
	return strings.Join(out, l.say("、", ", ", "、"))
}

func (g *Guard) logPage(ctx context.Context, r plugin.UIRequest, l tongue, groups []plugin.ChatRoom) (ui.Nodes, error) {
	key := r.Param("group", "")
	group := parseGroup(key)
	if key != "" && (group.SiteID == "" || group.GroupID == "") {
		return ui.Nodes{ui.Empty{Title: l.say("找不到这个群", "Group not found", "グループが見つかりません")}}, nil
	}
	set, _, err := g.Settings(ctx, group)
	if err != nil {
		return nil, err
	}
	to := "/daily"
	if key != "" {
		to += "?" + url.Values{"group": {key}}.Encode()
	}
	out := ui.Nodes{ui.Button{ID: "daily-summary", Label: l.say("查看昨日简报", "View yesterday's digest", "昨日の集計を見る"), Icon: "calendar", Action: ui.Action{To: to}}}
	if len(groups) == 0 {
		out = append(out, ui.Empty{
			Title: l.say("还没有看到群", "No groups yet", "グループがまだありません"), Icon: "plane",
			Text: l.say("在 Telegram 里把机器人拉进群并设为管理员，打开“删除消息”和“封禁用户”。有人说话以后，群就会出现在这里。", "Add the bot to a Telegram group as an admin who can delete messages and ban users. The group shows up here once someone talks.", "Telegram のグループにボットを管理者として追加し、「メッセージの削除」と「ユーザーのブロック」を許可します。だれかが話すとここに表示されます。"),
		})
	} else if !set.Enforce && !set.Off && !set.GlobalPause {
		title := l.say("本群正在试运行：只记录，不动手", "This group is in trial mode: records only", "このグループは試運転中：記録のみ")
		if key == "" {
			title = l.say("共用规则正在试运行；独立设置的群可能不同", "Shared rules are in trial mode; groups with their own rules may differ", "共通ルールは試運転中です。独自ルールのグループは異なる場合があります")
		}
		out = append(out, ui.Container{Surface: "card", Tone: ui.Lemon, Children: ui.Nodes{
			ui.Text{Style: "title", Text: title},
			ui.Text{Text: l.say("看几天记录，没有误伤再到“规则”里正式开始。", "Watch the log for a few days. When nothing is flagged by mistake, start for real under Rules.", "数日記録を見て、誤検出がなければ「ルール」で本番に切り替えます。")},
		}})
	}
	page, err := g.casePage(ctx, r, l, group, true)
	if err != nil {
		return nil, err
	}
	return append(append(out, groupFilter(l, key, groups)), page...), nil
}

func groupFilter(l tongue, key string, groups []plugin.ChatRoom) ui.Filter {
	return ui.Filter{ID: "group", Param: "group", Label: l.say("群", "Group", "グループ"), Value: key, Options: groupOptions(l, groups)}
}

func (g *Guard) casePage(ctx context.Context, r plugin.UIRequest, l tongue, group Group, desk bool) (ui.Nodes, error) {
	state, source, after := r.Param("state", ""), r.Param("source", ""), r.Param("after", "")
	appeals := r.Route.Path == "/appeals"
	appeal := r.Param("appeal", appealPending)
	if appeal != appealAccepted && appeal != appealRejected && appeal != "all" {
		appeal = appealPending
	}
	items := make([]ui.Moment, 0, perPage)
	next := ""
	now := g.now().UTC()
	week, to := now.AddDate(0, 0, -7).Unix(), now.Unix()+1
	var status guardSummary
	err := each(ctx, g, cases, "", func(e plugin.Entry[Case]) bool {
		c := e.Value
		if group != (Group{}) && c.Group != group {
			return true
		}
		if !appeals {
			status.add(c, week, to)
		}
		if after != "" && e.Key <= after {
			return true
		}
		if appeals {
			if c.AppealState == "" || (appeal != "all" && c.AppealState != appeal) {
				return true
			}
		} else if (state != "" && c.State != state) || (source != "" && caseSource(c.Kind) != source) {
			return true
		}
		if len(items) < perPage {
			items = append(items, g.moment(l, e.Key, c, desk))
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
		out = append(out, ui.Filter{ID: "appeal-state", Param: "appeal", Label: l.say("复核状态", "Review status", "審査状況"), Value: appeal, Options: []ui.Option{
			{Value: appealPending, Label: l.appealStatus(appealPending)},
			{Value: appealAccepted, Label: l.appealStatus(appealAccepted)},
			{Value: appealRejected, Label: l.appealStatus(appealRejected)},
			{Value: "all", Label: l.say("所有申诉", "All appeals", "すべての申立て")},
		}})
	} else {
		out = append(out,
			ui.Grid{Min: "xs", Columns: 3, Children: ui.Nodes{
				ui.Stat{Value: strconv.Itoa(status.handled), Label: l.say("近 7 天已执行", "Applied in 7 days", "過去 7 日間の実行")},
				ui.Stat{Value: strconv.Itoa(status.trial), Label: l.say("近 7 天试运行", "Trial hits in 7 days", "過去 7 日間の試運転")},
				ui.Stat{Value: strconv.Itoa(status.waiting), Label: l.say("当前待处理", "Needs action now", "現在の対応待ち")},
			}},
			ui.Filter{ID: "state", Param: "state", Label: l.say("状态", "Status", "状態"), Value: state, Options: []ui.Option{
				{Value: "", Label: l.say("全部", "All", "すべて")},
				{Value: Waiting, Label: l.say("等你看", "Needs a look", "確認待ち")},
				{Value: Trial, Label: l.say("试运行", "Trial", "試運転")},
				{Value: Done, Label: l.say("已处理或外部操作", "Completed or external", "処理済みまたは外部操作")},
				{Value: Failed, Label: l.say("没有成功", "Failed", "失敗")},
				{Value: Undone, Label: l.say("已撤销", "Undone", "取り消し済み")},
				{Value: Expired, Label: l.say("期限已到", "Term ended", "期限終了")},
				{Value: Ignored, Label: l.say("没问题", "Fine", "問題なし")},
			}},
			ui.Filter{ID: "source", Param: "source", Label: l.say("来源", "Source", "記録元"), Value: source, Options: []ui.Option{
				{Value: "", Label: l.say("全部", "All", "すべて")},
				{Value: sourceAutomatic, Label: l.say("自动规则", "Automatic rules", "自動ルール")},
				{Value: KindManual, Label: l.say("人工操作", "Manual moderation", "手動管理")},
				{Value: KindReport, Label: l.say("举报", "Member reports", "通報")},
				{Value: KindExternal, Label: l.say("Telegram 群内操作", "External Telegram actions", "Telegram 側の操作")},
			}},
		)
	}
	return append(out, ui.Timeline{ID: "log", Items: items, Page: &ui.Paging{Param: "after", Next: next}, Empty: ui.Nodes{ui.Empty{Title: l.say("没有记录", "Nothing here", "記録はありません"), Icon: "check"}}}), nil
}

func parseGroup(key string) Group {
	site, group, _ := strings.Cut(key, "|")
	return Group{site, group}
}

func plain(p plugin.ChatPerson) string {
	out := clip(strings.TrimSpace(p.Name), 60)
	if p.Username != "" {
		out = strings.TrimSpace(out + " @" + p.Username)
	}
	if out == "" {
		out = p.ID
	}
	return out
}

func (g *Guard) moment(l tongue, id string, c Case, desk bool) ui.Moment {
	state, tone := l.state(c)
	out := ui.Moment{
		Key: id, At: time.Unix(c.At, 0).UTC().Format(time.RFC3339), Title: plain(c.Person),
		Children: ui.Nodes{ui.Row{Children: ui.Nodes{ui.Tag{Text: state, Tone: tone}}}},
	}
	about := l.say("来源：", "Source: ", "記録元：") + l.kind(c.Kind)
	if c.RoomName != "" {
		about += " · " + c.RoomName
	}
	if desk && c.By != "" {
		about += " · " + l.say("提交人 ", "submitted by ", "提出者 ") + c.By
	}
	if c.Last != "" {
		about += " · " + l.say("处理的人 ", "handled by ", "対応者 ") + c.Last
	}
	if desk && c.ActorID != "" {
		about += " · " + l.say("操作人编号 ", "actor ID ", "操作した人の ID ") + c.ActorID
	}
	if desk && c.liftAction() != "" {
		about += " · " + l.say("Telegram 编号 ", "Telegram ID ", "Telegram ID ") + c.Person.ID
	}
	if c.Until > 0 {
		about += " · " + l.say("期限 ", "term ends ", "期限 ") + time.Unix(c.Until, 0).UTC().Format(time.RFC3339)
	}
	if c.Text != "" {
		out.Children = append(out.Children, ui.Text{Text: c.Text, Lines: 4})
	}
	if len(c.Hits) > 0 {
		out.Children = append(out.Children, ui.Text{Style: "note", Text: l.why(c.Hits)})
	}
	if c.State == Waiting && c.Action != "" {
		out.Children = append(out.Children, ui.Text{Style: "note", Text: l.say("尚未对成员执行这项处罚，须由管理员确认。", "The suggested penalty has not been applied. An admin must confirm it.", "提案された処分はまだ実行されていません。管理者が確認してください。")})
	} else if c.Note != "" {
		out.Children = append(out.Children, ui.Text{Style: "note", Text: c.Note})
	}
	out.Children = append(out.Children, ui.Text{Style: "note", Tone: ui.Muted, Text: about})
	if c.AppealState != "" {
		status := l.appealStatus(c.AppealState)
		if c.Misjudged {
			status += " · " + l.say("确认误判", "Confirmed false positive", "誤判定を確認")
		}
		if c.Reviewer != "" {
			status += " · " + l.say("复核人：", "Reviewed by: ", "審査：") + c.Reviewer
		}
		out.Children = append(out.Children, ui.Text{Style: "title", Text: status}, ui.Text{Text: c.Appeal})
		if c.AppealState == appealPending {
			out.Menu = append(out.Menu, l.item(id, acceptAppeal, c), l.item(id, rejectAppeal, c))
		}
	}
	if desk {
		if len(c.Reporters) > 0 {
			out.Children = append(out.Children, ui.Text{Style: "note", Text: l.say("已登记举报人：", "Registered reporters: ", "登録済みの通報者：") + strings.Join(c.Reporters, ", ")})
		}
		if len(c.History) > 0 {
			out.Children = append(out.Children, ui.Text{Style: "note", Text: l.say("操作记录", "Audit trail", "操作履歴")})
			for _, event := range c.History {
				out.Children = append(out.Children, ui.Text{Style: "note", Text: event})
			}
		}
	}
	for _, action := range c.choices() {
		out.Menu = append(out.Menu, l.item(id, action, c))
	}
	return out
}

func (l tongue) item(id, action string, c Case) ui.MenuItem {
	out := ui.MenuItem{Action: ui.Action{Do: "decide", Args: map[string]any{"id": id, "action": action}}}
	var scope string
	switch action {
	case Undo:
		out.Label = l.say("撤销", "Undo", "取り消す")
		scope = l.undoScope(c)
	case Ignore:
		out.Label = l.say("没问题", "It's fine", "問題なし")
	case Trust:
		out.Label = l.say("以后都放行这个人", "Always trust this person", "今後この人を許可")
		scope = l.undoScope(c) + " " + l.say("以后也会跳过对该成员的自动检查。", "Future automatic checks will also skip this member.", "今後はこのメンバーに対する自動確認も行いません。")
	case Delete:
		out.Label = l.say("删消息", "Delete the message", "メッセージを削除")
		scope = l.say("被删除的消息无法恢复。", "Deleted messages cannot be restored.", "削除したメッセージは復元できません。")
	case Mute:
		out.Label = l.say("禁言", "Mute", "ミュート")
		scope = l.say("在本群禁言，时长按当前群规则。", "Restricts the member in this group for the duration in the current group rules.", "現在のグループルールに定めた時間、このグループでの発言を制限します。")
	case Hold:
		out.Label, out.Danger = l.say("禁言等待复核", "Mute pending review", "審査までミュート"), true
		scope = l.say("在本群禁言，直到管理员解除。", "Restricts the member in this group until an admin lifts it.", "管理者が解除するまで、このグループでの発言を制限します。")
	case Kick:
		out.Label, out.Danger = l.say("移出群", "Remove from the group", "退出させる"), true
		scope = l.say("成员会从本群移出，但可以重新加入；撤销不会自动把对方带回群。", "Removes the member from this group. They may rejoin; undo cannot bring them back.", "メンバーをこのグループから外します。再参加は可能ですが、取り消しても自動では戻りません。")
	case Ban:
		out.Label, out.Danger = l.say("封禁", "Ban", "BAN"), true
		scope = l.say("封禁会阻止对方加入本群。Telegram 也可能删除对方以前的发言，解封不能恢复。", "The member cannot rejoin this group. Telegram may also delete their past messages; unbanning does not restore them.", "このグループには再参加できなくなります。過去の発言も削除される場合があり、BAN を解除しても戻りません。")
	case acceptAppeal:
		out.Label = l.say("通过申诉并记为误判", "Accept and mark as a false positive", "承認して誤判定として記録")
		scope = l.undoScope(c)
	case rejectAppeal:
		out.Label, out.Danger = l.say("驳回申诉", "Deny appeal", "申立てを却下"), true
		scope = l.say("保留本案现状，此申诉将关闭。", "Leaves the current case as-is and closes this appeal.", "現在の処分記録は変えず、申立てを終了します。")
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

func (l tongue) undoScope(c Case) string {
	switch c.liftAction() {
	case plugin.ModerateUnmute:
		return l.say("解除本案的发言限制，撤回本案计次；不会恢复已删除的消息。", "Lifts this case's restriction and removes its strike. Deleted messages cannot be restored.", "この記録の発言制限と違反カウントを取り消します。削除した発言は戻りません。")
	case plugin.ModerateUnban:
		return l.say("解除本案的封禁，撤回本案计次；不会恢复已删除的消息，也不会自动让成员回群。", "Lifts this case's ban and removes its strike. Deleted messages and membership cannot be restored.", "この記録の BAN と違反カウントを取り消します。削除した発言や参加状態は戻りません。")
	default:
		return l.say("只撤回本案计次（如有）。不解除其他处罚、不恢复已删除的消息，也不会自动让成员回群。", "Removes only this case's strike, if any. It does not lift other penalties, restore deleted messages, or rejoin the group for the member.", "この記録の違反カウントだけを取り消します。他の処分、削除された発言、参加状態は戻りません。")
	}
}

func (g *Guard) peoplePage(ctx context.Context, l tongue, groups []plugin.ChatRoom) (ui.Nodes, error) {
	names := map[string]string{}
	for _, v := range groups {
		names[Group{v.SiteID, v.GroupID}.key()] = v.Name
	}
	list := ui.List{ID: "people", Items: []ui.ListItem{}, Empty: ui.Nodes{ui.Empty{
		Title: l.say("还没有放行的人", "Nobody yet", "まだいません"), Icon: "persona",
		Text: l.say("在记录的菜单里选“以后都放行这个人”，他说的话就不再检查。群主、管理员和老成员本来就不检查。", "Choose “Always trust this person” from an entry in the log. Owners, admins and long-time members are never checked.", "記録のメニューで「今後この人を許可」を選びます。オーナー、管理者、古参メンバーはもともと確認しません。"),
	}}}
	err := each(ctx, g, people, "", func(e plugin.Entry[Person]) bool {
		if !e.Value.Trusted {
			return true
		}
		cut := strings.LastIndexByte(e.Key, '|')
		id := e.Key[cut+1:]
		list.Items = append(list.Items, ui.ListItem{
			Key: e.Key, Title: plain(plugin.ChatPerson{ID: id, Name: e.Value.Name, Username: e.Value.Username}), Text: names[e.Key[:max(cut, 0)]],
			Menu: []ui.MenuItem{{Label: l.say("不再放行", "Stop trusting", "許可をやめる"), Action: ui.Action{Do: "distrust", Args: map[string]any{"key": e.Key}}}},
		})
		return len(list.Items) < 200
	})
	return ui.Nodes{list}, err
}

func tryPage(l tongue) ui.Nodes {
	return ui.Nodes{
		ui.Text{Text: l.say("贴一段话，看看会不会被当作广告。用的是“所有群”的规则，不会发到群里，也不会记录。", "Paste a message to see whether it counts as an ad under the rules for all groups. Nothing is posted or logged.", "文を貼ると、「すべてのグループ」のルールで広告と判定されるか確かめられます。投稿も記録もしません。")},
		ui.Form{ID: "try", Submit: &ui.Action{Do: "try"}, Children: ui.Nodes{
			ui.Field{Key: "text", Kind: "long", Label: l.say("内容", "Message", "内容"), Required: true},
			ui.Field{Key: "name", Kind: "text", Label: l.say("对方的名字", "Sender's name", "相手の名前")},
			ui.Field{Key: "new", Kind: "boolean", Label: l.say("当作新人发的", "Sent by a newcomer", "新人の発言として扱う"), Value: true},
			ui.Button{ID: "check", Look: "primary", Label: l.say("看看", "Check", "確かめる"), Action: ui.Action{Do: "try", Form: "try"}},
		}},
		ui.Stack{ID: "result", Children: ui.Nodes{}},
	}
}

func (g *Guard) try(ctx context.Context, r plugin.UIRequest, l tongue) (ui.Reply, error) {
	set, _, err := g.Settings(ctx, Group{})
	if err != nil {
		return ui.Reply{}, err
	}
	text, _ := r.Form["text"].(string)
	person, _ := r.Form["name"].(string)
	fresh, _ := r.Form["new"].(bool)
	v := rules.Check(set.rules(), rules.Message{Text: text, Name: person, New: fresh, Links: rules.Find(text)})
	title, tone := l.say("不是广告", "Not an ad", "広告ではありません"), ui.Mint
	if v.Suspect {
		title, tone = l.say("可能是广告，会记下来等你看", "Maybe an ad: logged for you to look at", "広告かもしれません。記録して確認を待ちます"), ui.Lemon
	}
	if v.Ad {
		title, tone = l.say("是广告", "An ad", "広告です"), ui.Pink
	}
	children := ui.Nodes{ui.Text{Style: "title", Text: title}}
	for _, h := range v.Hits {
		children = append(children, ui.Text{Text: l.why([]rules.Hit{h}) + " +" + points(h.Score)})
	}
	children = append(children, ui.Text{Style: "note", Text: l.say(fmt.Sprintf("一共 %s 分，到 %d 分算广告。", points(v.Score), v.Need), fmt.Sprintf("%s points in total. %d counts as an ad.", points(v.Score), v.Need), fmt.Sprintf("合計 %s 点。%d 点から広告と判定します。", points(v.Score), v.Need))})
	return ui.Reply{Ops: []ui.Op{{Op: ui.Replace, ID: "result", Nodes: ui.Nodes{ui.Stack{ID: "result", Children: ui.Nodes{ui.Container{Surface: "card", Tone: tone, Children: children}}}}}}}, nil
}

// points 里关键词这类一定算的，写成 100+。
func points(n int) string {
	if n >= 100 {
		return "100+"
	}
	return strconv.Itoa(n)
}

func (g *Guard) act(ctx context.Context, r plugin.UIRequest) (ui.Reply, error) {
	l := tongue(r.Lang)
	// 这是宿主认证的后台入口，SDK 不会给后台管理员一个 Telegram 身份。
	if r.Viewer.Audience != plugin.ForAdmin {
		return ui.Reply{Toast: &ui.Toast{Text: l.deskDenied(), Tone: ui.Danger}}, nil
	}
	arg := func(key string) string { v, _ := r.Args[key].(string); return v }
	switch r.Action {
	case "decide":
		action := arg("action")
		c, err := g.Decide(ctx, arg("id"), action, l.say("后台", "admin panel", "管理画面"))
		return decisionReply(l, action, c, err), nil
	case "distrust":
		key := arg("key")
		if _, found, err := people.Get(ctx, g.host, key); err != nil || !found {
			return ui.Reply{Reload: true}, err
		}
		err := people.Update(ctx, g.host, key, func(p *Person) error { p.Trusted = false; return nil })
		return ui.Reply{Reload: true}, err
	case "try":
		return g.try(ctx, r, l)
	case "save", "enforce", "own", "share", "pause":
		return g.change(ctx, r, l)
	}
	return ui.Reply{}, fmt.Errorf("不认识的操作 %q", r.Action)
}

func (l tongue) deskDenied() string {
	return l.say("只有后台管理员能查看和操作", "Only control panel admins can view and change this", "管理画面の管理者のみ表示・操作できます")
}

func decisionReply(l tongue, action string, c Case, err error) ui.Reply {
	switch {
	case errors.Is(err, errGone), errors.Is(err, errHandled):
		return ui.Reply{Reload: true, Toast: &ui.Toast{Text: l.say("记录不可用或已经有人处理过了", "Case unavailable or already handled", "記録を利用できないか、すでに対応済みです")}}
	case errors.Is(err, errManager):
		return ui.Reply{Reload: true, Toast: &ui.Toast{Text: l.panelDenied(), Tone: ui.Danger}}
	case errors.Is(err, errNewer):
		return ui.Reply{Reload: true, Toast: &ui.Toast{Text: l.say("本案不能覆盖后来对该成员的操作，请检查较新的记录。", "This case cannot override a later action against this member. Check the newer record.", "この記録で後から行われた操作を上書きできません。新しい記録を確認してください。"), Tone: ui.Danger}}
	case errors.Is(err, errExpired):
		return ui.Reply{Reload: true, Toast: &ui.Toast{Text: l.say("本案的限制已到期，不会再请求解除。", "This case's restriction has reached its term. No lift was requested.", "この記録の制限は期限に達しました。解除のリクエストは行っていません。"), Tone: ui.Danger}}
	case err != nil:
		return ui.Reply{Toast: &ui.Toast{Text: err.Error(), Tone: ui.Danger}}
	}
	text, _ := l.state(c)
	if action == acceptAppeal || action == rejectAppeal {
		text = l.appealStatus(c.AppealState)
	}
	return ui.Reply{Reload: true, Toast: &ui.Toast{Text: text, Tone: ui.Mint}}
}
