package guard

import (
	"context"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/ui"
)

func (g *Guard) roomManager(ctx context.Context, v plugin.Viewer) (Group, plugin.RoomRef, bool) {
	if v.Audience != plugin.ForRoom || !v.Manage {
		return Group{}, plugin.RoomRef{}, false
	}
	if _, ok := telegramHuman(plugin.ChatPerson{ID: v.UserID}); !ok {
		return Group{}, plugin.RoomRef{}, false
	}
	room := plugin.RoomRef{SiteID: v.SiteID, RoomID: v.RoomID}
	group, err := g.boundGroup(ctx, room)
	if err != nil || !g.manages(ctx, room, v.UserID) {
		return Group{}, plugin.RoomRef{}, false
	}
	return group, room, true
}

func (g *Guard) roomOpen(ctx context.Context, r plugin.UIRequest) (ui.View, error) {
	l := tongue(r.Lang)
	group, _, allowed := g.roomManager(ctx, r.Viewer)
	if !allowed {
		return ui.View{Children: ui.Nodes{ui.Empty{
			Title: l.say("群管理员入口", "For group admins", "グループ管理者向け"), Icon: "eye",
			Text: l.say("只有本群当前管理员能查看记录。若你的账号受罚，请私聊机器人使用 /appeal。", "Only this group's current admins can see moderation records. To appeal your own moderation case, send /appeal to the bot privately.", "記録を確認できるのは現在のグループ管理者のみです。ご自身の処分への申立ては、ボットに個別に /appeal を送ってください。"),
		}}}, nil
	}
	view := ui.View{Nav: []ui.NavItem{
		{Label: l.say("本群记录", "Group log", "グループの記録"), To: "/", Icon: "diary"},
		{Label: l.say("申诉复核", "Appeals", "申立て"), To: "/appeals", Icon: "check"},
		{Label: l.say("简报", "Digest", "集計"), To: "/daily", Icon: "calendar"},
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

func (g *Guard) roomAct(ctx context.Context, r plugin.UIRequest) (ui.Reply, error) {
	l := tongue(r.Lang)
	group, room, allowed := g.roomManager(ctx, r.Viewer)
	if !allowed || r.Action != "decide" {
		return ui.Reply{Toast: &ui.Toast{Text: l.panelDenied(), Tone: ui.Danger}}, nil
	}
	id, _ := r.Args["id"].(string)
	action, _ := r.Args["action"].(string)
	c, err := g.decide(ctx, id, action, r.Viewer.Name, &plugin.PressParams{
		Room: room, GroupID: group.GroupID, Person: plugin.ChatPerson{ID: r.Viewer.UserID, Name: r.Viewer.Name},
	})
	return decisionReply(l, action, c, err), nil
}
