package guard

import (
	"context"
	"errors"
	"fmt"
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
	case "zh":
		return zh
	case "ja":
		return ja
	}
	return en
}

const perPage = 30

func (g *Guard) open(ctx context.Context, r plugin.UIRequest) (ui.View, error) {
	l := tongue(r.Lang)
	view := ui.View{Nav: []ui.NavItem{
		{Label: l.say("记录", "Log", "記録"), To: "/", Icon: "diary"},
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
		return l.say("等你看", "Needs a look", "確認待ち"), ui.Lemon
	case Trial:
		return l.say("试运行会", "Trial: would ", "試運転：") + l.action(c, true), ui.Sky
	case Ignored:
		return l.say("没问题", "Fine", "問題なし"), ui.Muted
	case Undone:
		return l.say("已撤销", "Undone", "取り消し済み"), ui.Muted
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
		return pick("禁言 "+length(c.Hours), "mute "+hours+"h", hours+" 時間ミュート")
	case Hold:
		return pick("禁言，等管理员决定", "mute until an admin decides", "管理者が決めるまでミュート")
	case Kick:
		return pick("移出群", "remove", "退出")
	case Ban:
		return pick("封禁", "ban", "BAN")
	}
	return pick("删消息", "delete", "削除")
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
	group, state, after := r.Param("group", ""), r.Param("state", ""), r.Param("after", "")
	now := g.now()
	week, blocked, trial, waiting := now.Unix()-7*86400, 0, 0, 0
	items := []ui.Moment{}
	next := ""
	err := each(ctx, g, cases, "", func(e plugin.Entry[Case]) bool {
		c := e.Value
		if group != "" && c.key() != group {
			return true
		}
		if c.At >= week {
			switch c.State {
			case Done:
				if c.Kind != KindManual {
					blocked++
				}
			case Trial:
				trial++
			}
		}
		if c.State == Waiting {
			waiting++
		}
		if state != "" && c.State != state || after != "" && e.Key <= after {
			return true
		}
		if len(items) < perPage {
			items = append(items, g.moment(l, e.Key, c))
		} else if next == "" {
			next = items[len(items)-1].Key
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	set, _, err := g.Settings(ctx, parseGroup(group))
	if err != nil {
		return nil, err
	}
	out := ui.Nodes{}
	if len(groups) == 0 {
		out = append(out, ui.Empty{
			Title: l.say("还没有看到群", "No groups yet", "グループがまだありません"), Icon: "plane",
			Text: l.say("在 Telegram 里把机器人拉进群并设为管理员，打开“删除消息”和“封禁用户”。有人说话以后，群就会出现在这里。", "Add the bot to a Telegram group as an admin who can delete messages and ban users. The group shows up here once someone talks.", "Telegram のグループにボットを管理者として追加し、「メッセージの削除」と「ユーザーのブロック」を許可します。だれかが話すとここに表示されます。"),
		})
	} else if !set.Enforce && !set.Off {
		out = append(out, ui.Container{Surface: "card", Tone: ui.Lemon, Children: ui.Nodes{
			ui.Text{Style: "title", Text: l.say("试运行中：只记录，不动手", "Trial run: it only takes notes", "試運転中：記録だけで、何もしません")},
			ui.Text{Text: l.say("看几天记录，没有误伤再到“规则”里正式开始。", "Watch the log for a few days. When nothing is flagged by mistake, start for real under Rules.", "数日記録を見て、誤検出がなければ「ルール」で本番に切り替えます。")},
		}})
	}
	out = append(out,
		ui.Grid{Min: "xs", Columns: 3, Children: ui.Nodes{
			ui.Stat{Value: strconv.Itoa(blocked), Label: l.say("7 天里处理了", "Handled in 7 days", "7 日間の処理")},
			ui.Stat{Value: strconv.Itoa(trial), Label: l.say("7 天里试运行会拦", "Trial hits in 7 days", "7 日間の試運転での検出")},
			ui.Stat{Value: strconv.Itoa(waiting), Label: l.say("等你看", "Needs a look", "確認待ち")},
		}},
		ui.Row{Wrap: true, Gap: ui.S, Children: ui.Nodes{
			ui.Filter{ID: "group", Param: "group", Label: l.say("群", "Group", "グループ"), Value: group, Options: groupOptions(l, groups)},
			ui.Filter{ID: "state", Param: "state", Label: l.say("状态", "Status", "状態"), Value: state, Options: []ui.Option{
				{Value: "", Label: l.say("全部", "All", "すべて")},
				{Value: Waiting, Label: l.say("等你看", "Needs a look", "確認待ち")},
				{Value: Trial, Label: l.say("试运行", "Trial", "試運転")},
				{Value: Done, Label: l.say("处理了", "Handled", "処理済み")},
				{Value: Failed, Label: l.say("没有成功", "Failed", "失敗")},
				{Value: Undone, Label: l.say("已撤销", "Undone", "取り消し済み")},
				{Value: Ignored, Label: l.say("没问题", "Fine", "問題なし")},
			}},
		}},
		ui.Timeline{ID: "log", Items: items, Page: &ui.Paging{Param: "after", Next: next}, Empty: ui.Nodes{ui.Empty{Title: l.say("没有记录", "Nothing here", "記録はありません"), Icon: "check"}}},
	)
	return out, nil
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

func (g *Guard) moment(l tongue, id string, c Case) ui.Moment {
	state, tone := l.state(c)
	out := ui.Moment{Key: id, At: time.Unix(c.At, 0).UTC().Format(time.RFC3339), Title: plain(c.Person), Lead: ui.Nodes{ui.Tag{Text: state, Tone: tone}}}
	about := l.kind(c.Kind)
	if c.RoomName != "" {
		about += " · " + c.RoomName
	}
	if c.By != "" {
		about += " · " + l.say("举报的人 ", "reported by ", "通報者 ") + c.By
	}
	if c.Last != "" {
		about += " · " + l.say("处理的人 ", "handled by ", "対応者 ") + c.Last
	}
	if c.liftAction() != "" {
		about += " · " + l.say("Telegram 编号 ", "Telegram ID ", "Telegram ID ") + c.Person.ID
	}
	if c.Text != "" {
		out.Children = append(out.Children, ui.Text{Text: c.Text, Lines: 4})
	}
	if len(c.Hits) > 0 {
		out.Children = append(out.Children, ui.Text{Style: "note", Text: l.why(c.Hits)})
	}
	if c.Note != "" {
		out.Children = append(out.Children, ui.Text{Style: "note", Text: c.Note})
	}
	out.Children = append(out.Children, ui.Text{Style: "note", Tone: ui.Muted, Text: about})
	for _, action := range c.choices() {
		out.Menu = append(out.Menu, l.item(id, action, c))
	}
	return out
}

func (l tongue) item(id, action string, c Case) ui.MenuItem {
	out := ui.MenuItem{Action: ui.Action{Do: "decide", Args: map[string]any{"id": id, "action": action}}}
	switch action {
	case Undo:
		out.Label = l.say("撤销", "Undo", "取り消す")
	case Ignore:
		out.Label = l.say("没问题", "It's fine", "問題なし")
	case Trust:
		out.Label = l.say("以后都放行这个人", "Always trust this person", "今後この人を許可")
	case Delete:
		out.Label = l.say("删消息", "Delete the message", "メッセージを削除")
	case Mute:
		out.Label = l.say("禁言", "Mute", "ミュート")
	case Kick:
		out.Label = l.say("移出群", "Remove from the group", "退出させる")
	case Ban:
		out.Label, out.Danger = l.say("封禁", "Ban", "BAN"), true
		out.Action.Confirm = &ui.Confirm{
			Title: l.say("封禁 ", "Ban ", "BAN：") + plain(c.Person) + l.say("？", "?", ""), Label: l.say("封禁", "Ban", "BAN"), Danger: true,
			Text: l.say("他在群里说过的话会全部消失，撤销以后也回不来。", "Everything they said in the group disappears, and undoing the ban doesn't bring it back.", "グループでの発言がすべて消え、BAN を取り消しても戻りません。"),
		}
	}
	return out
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
		return ui.Reply{Toast: &ui.Toast{Text: l.say("只有后台管理员能操作", "Only control panel admins can do this", "管理画面の管理者のみ操作できます"), Tone: ui.Danger}}, nil
	}
	arg := func(key string) string { v, _ := r.Args[key].(string); return v }
	switch r.Action {
	case "decide":
		c, err := g.Decide(ctx, arg("id"), arg("action"), l.say("后台", "admin panel", "管理画面"))
		if errors.Is(err, errGone) || errors.Is(err, errHandled) {
			return ui.Reply{Reload: true, Toast: &ui.Toast{Text: l.say("已经有人处理过了", "Someone already handled it", "すでに対応済みです")}}, nil
		}
		if err != nil {
			return ui.Reply{Toast: &ui.Toast{Text: err.Error(), Tone: ui.Danger}}, nil
		}
		text, _ := l.state(c)
		return ui.Reply{Reload: true, Toast: &ui.Toast{Text: text, Tone: ui.Mint}}, nil
	case "distrust":
		key := arg("key")
		if _, found, err := people.Get(ctx, g.host, key); err != nil || !found {
			return ui.Reply{Reload: true}, err
		}
		err := people.Update(ctx, g.host, key, func(p *Person) error { p.Trusted = false; return nil })
		return ui.Reply{Reload: true}, err
	case "try":
		return g.try(ctx, r, l)
	case "save", "enforce", "own", "share":
		return g.change(ctx, r, l)
	}
	return ui.Reply{}, fmt.Errorf("不认识的操作 %q", r.Action)
}
