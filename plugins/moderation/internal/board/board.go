package board

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/ui"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/policy"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/present"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/storage"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

// Board renders the settings and moderation views. The guard executes writes
// that must serialize with live moderation.
type Board struct {
	host         *plugin.Host
	now          func() time.Time
	decide       func(context.Context, string, string, string, *plugin.PressParams) (record.Case, error)
	changePolicy func(context.Context, policy.Change) (bool, error)
}

func New(host *plugin.Host, now func() time.Time,
	decide func(context.Context, string, string, string, *plugin.PressParams) (record.Case, error),
	changePolicy func(context.Context, policy.Change) (bool, error),
) Board {
	return Board{host: host, now: now, decide: decide, changePolicy: changePolicy}
}

func (g *Board) Handlers() []plugin.UIHandler {
	return []plugin.UIHandler{
		{ID: "desk", Open: g.open, Act: g.act},
		{ID: "room", Open: g.roomOpen, Act: g.roomAct},
	}
}

func (g *Board) open(ctx context.Context, r plugin.UIRequest) (ui.View, error) {
	l := present.Language(r.Lang)
	if r.Viewer.Audience != plugin.ForAdmin {
		return ui.View{Children: ui.Nodes{ui.Empty{Title: deskDenied(l)}}}, nil
	}
	view := ui.View{Nav: []ui.NavItem{
		{Label: l.Say("记录", "Log", "記録"), To: "/", Icon: "diary"},
		{Label: l.Say("申诉复核", "Appeals", "申立て"), To: "/appeals", Icon: "inbox"},
		{Label: l.Say("规则", "Rules", "ルール"), To: "/rules", Icon: "check"},
		{Label: l.Say("放行的人", "Trusted", "許可した人"), To: "/people", Icon: "persona"},
		{Label: l.Say("试一试", "Try it", "試す"), To: "/try", Icon: "search"},
	}}
	groups, err := telegram.Groups(ctx, g.host)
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
		view.Children, err = g.summaryPage(ctx, r, l, groups, telegram.Group{})
	case "/appeals":
		key := r.Param("group", "")
		group := telegram.ParseGroup(key)
		if key != "" && (group.SiteID == "" || group.GroupID == "") {
			view.Children = ui.Nodes{ui.Empty{Title: l.Say("找不到这个群", "Group not found", "グループが見つかりません")}}
			return view, nil
		}
		view.Children, err = g.casePage(ctx, r, l, group, true)
		view.Children = append(ui.Nodes{groupFilter(l, key, groups)}, view.Children...)
	default:
		view.Children, err = g.logPage(ctx, r, l, groups)
	}
	return view, err
}

func groupOptions(l present.Language, groups []plugin.ChatRoom) []ui.Option {
	out := append(make([]ui.Option, 0, 1+len(groups)), ui.Option{Value: "", Label: l.Say("所有群", "All groups", "すべてのグループ")})
	for _, v := range groups {
		out = append(out, ui.Option{Value: telegram.Group{SiteID: v.SiteID, GroupID: v.GroupID}.Key(), Label: v.Name})
	}
	return out
}

func (g *Board) act(ctx context.Context, r plugin.UIRequest) (ui.Reply, error) {
	l := present.Language(r.Lang)
	// 这是宿主认证的后台入口，SDK 不会给后台管理员一个 Telegram 身份。
	if r.Viewer.Audience != plugin.ForAdmin {
		return ui.Reply{Toast: &ui.Toast{Text: deskDenied(l), Tone: ui.Danger}}, nil
	}
	arg := func(key string) string { v, _ := r.Args[key].(string); return v }
	switch r.Action {
	case "decide":
		action := arg("action")
		c, err := g.decide(ctx, arg("id"), action, l.Say("后台", "admin panel", "管理画面"), nil)
		return decisionReply(l, action, c, err), nil
	case "distrust":
		key := arg("key")
		if _, found, err := policy.People.Get(ctx, g.host, key); err != nil || !found {
			return ui.Reply{Reload: true}, err
		}
		err := policy.People.Update(ctx, g.host, key, func(p *policy.Person) error { p.Trusted = false; return nil })
		return ui.Reply{Reload: true}, err
	case "try":
		return g.try(ctx, r, l)
	case "save", "enforce", "own", "share", "pause":
		return g.change(ctx, r, l)
	}
	return ui.Reply{}, fmt.Errorf("不认识的操作 %q", r.Action)
}

func deskDenied(l present.Language) string {
	return l.Say("只有后台管理员能查看和操作", "Only control panel admins can view and change this", "管理画面の管理者のみ表示・操作できます")
}

func decisionReply(l present.Language, action string, c record.Case, err error) ui.Reply {
	switch {
	case errors.Is(err, record.ErrGone), errors.Is(err, record.ErrHandled):
		return ui.Reply{Reload: true, Toast: &ui.Toast{Text: l.Say("记录不可用或已经有人处理过了", "Case unavailable or already handled", "記録を利用できないか、すでに対応済みです")}}
	case errors.Is(err, record.ErrManager):
		return ui.Reply{Reload: true, Toast: &ui.Toast{Text: l.PanelDenied(), Tone: ui.Danger}}
	case errors.Is(err, record.ErrNewer):
		return ui.Reply{Reload: true, Toast: &ui.Toast{Text: l.Say("本案不能覆盖后来对该成员的操作，请检查较新的记录。", "This case cannot override a later action against this member. Check the newer record.", "この記録で後から行われた操作を上書きできません。新しい記録を確認してください。"), Tone: ui.Danger}}
	case errors.Is(err, record.ErrExpired):
		return ui.Reply{Reload: true, Toast: &ui.Toast{Text: l.Say("本案的限制已到期，不会再请求解除。", "This case's restriction has reached its term. No lift was requested.", "この記録の制限は期限に達しました。解除のリクエストは行っていません。"), Tone: ui.Danger}}
	case err != nil:
		return ui.Reply{Toast: &ui.Toast{Text: err.Error(), Tone: ui.Danger}}
	}
	text, _ := state(l, c)
	if action == record.AcceptAppeal || action == record.RejectAppeal {
		text = l.AppealStatus(c.AppealState)
	}
	return ui.Reply{Reload: true, Toast: &ui.Toast{Text: text, Tone: ui.Mint}}
}

func (g *Board) roomManager(ctx context.Context, v plugin.Viewer) (telegram.Group, plugin.RoomRef, bool) {
	if v.Audience != plugin.ForRoom || !v.Manage {
		return telegram.Group{}, plugin.RoomRef{}, false
	}
	if _, ok := telegram.Human(plugin.ChatPerson{ID: v.UserID}); !ok {
		return telegram.Group{}, plugin.RoomRef{}, false
	}
	room := plugin.RoomRef{SiteID: v.SiteID, RoomID: v.RoomID}
	group, err := telegram.BoundGroup(ctx, g.host, room)
	if err != nil || !telegram.Manages(ctx, g.host, room, v.UserID) {
		return telegram.Group{}, plugin.RoomRef{}, false
	}
	return group, room, true
}

func (g *Board) roomOpen(ctx context.Context, r plugin.UIRequest) (ui.View, error) {
	l := present.Language(r.Lang)
	group, _, allowed := g.roomManager(ctx, r.Viewer)
	if !allowed {
		return ui.View{Children: ui.Nodes{ui.Empty{
			Title: l.Say("群管理员入口", "For group admins", "グループ管理者向け"), Icon: "eye",
			Text: l.Say("只有本群当前管理员能查看记录。若你的账号受罚，请私聊机器人使用 /appeal。", "Only this group's current admins can see moderation records. To appeal your own moderation case, send /appeal to the bot privately.", "記録を確認できるのは現在のグループ管理者のみです。ご自身の処分への申立ては、ボットに個別に /appeal を送ってください。"),
		}}}, nil
	}
	view := ui.View{Nav: []ui.NavItem{
		{Label: l.Say("本群记录", "Group log", "グループの記録"), To: "/", Icon: "diary"},
		{Label: l.Say("申诉复核", "Appeals", "申立て"), To: "/appeals", Icon: "check"},
		{Label: l.Say("简报", "Digest", "集計"), To: "/daily", Icon: "calendar"},
	}}
	var err error
	switch r.Route.Path {
	case "/daily":
		view.Children, err = g.summaryPage(ctx, r, l, nil, group)
	default:
		view.Children, err = g.casePage(ctx, r, l, group, false)
	}
	return view, err
}

func (g *Board) roomAct(ctx context.Context, r plugin.UIRequest) (ui.Reply, error) {
	l := present.Language(r.Lang)
	group, room, allowed := g.roomManager(ctx, r.Viewer)
	if !allowed || r.Action != "decide" {
		return ui.Reply{Toast: &ui.Toast{Text: l.PanelDenied(), Tone: ui.Danger}}, nil
	}
	id, _ := r.Args["id"].(string)
	action, _ := r.Args["action"].(string)
	c, err := g.decide(ctx, id, action, r.Viewer.Name, &plugin.PressParams{
		Room: room, GroupID: group.GroupID, Person: plugin.ChatPerson{ID: r.Viewer.UserID, Name: r.Viewer.Name},
	})
	return decisionReply(l, action, c, err), nil
}

func (g *Board) peoplePage(ctx context.Context, l present.Language, groups []plugin.ChatRoom) (ui.Nodes, error) {
	names := map[string]string{}
	for _, v := range groups {
		names[telegram.Group{SiteID: v.SiteID, GroupID: v.GroupID}.Key()] = v.Name
	}
	list := ui.List{ID: "people", Items: []ui.ListItem{}, Empty: ui.Nodes{ui.Empty{
		Title: l.Say("还没有放行的人", "Nobody yet", "まだいません"), Icon: "persona",
		Text: l.Say("在记录的菜单里选“以后都放行这个人”，他说的话就不再检查。群主、管理员和老成员本来就不检查。", "Choose “Always trust this person” from an entry in the log. Owners, admins and long-time members are never checked.", "記録のメニューで「今後この人を許可」を選びます。オーナー、管理者、古参メンバーはもともと確認しません。"),
	}}}
	err := storage.Each(ctx, g.host, policy.People, "", func(e plugin.Entry[policy.Person]) bool {
		if !e.Value.Trusted {
			return true
		}
		cut := strings.LastIndexByte(e.Key, '|')
		id := e.Key[cut+1:]
		list.Items = append(list.Items, ui.ListItem{
			Key: e.Key, Title: plain(plugin.ChatPerson{ID: id, Name: e.Value.Name, Username: e.Value.Username}), Text: names[e.Key[:max(cut, 0)]],
			Menu: []ui.MenuItem{{Label: l.Say("不再放行", "Stop trusting", "許可をやめる"), Action: ui.Action{Do: "distrust", Args: map[string]any{"key": e.Key}}}},
		})
		return len(list.Items) < 200
	})
	return ui.Nodes{list}, err
}
