package guard

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

const panelLifetime = 15 * time.Minute

type panelSession struct {
	group   Group
	origin  plugin.RoomRef
	name    string
	owner   string
	locale  tongue
	link    string
	until   time.Time
	message plugin.ChatSent
}

func (g *Guard) panel(ctx context.Context, _ string, s plugin.Scope) (plugin.Result, error) {
	l := tongue(s.Lang)
	m := s.Message
	if m == nil || m.Direct || m.GroupID == "" || m.Room.SiteID != s.SiteID || m.Room.RoomID != s.RoomID {
		return plugin.Result{Text: l.say("请在要管理的 Telegram 群里使用 /moderation。", "Use /moderation in the Telegram group you want to manage.", "管理する Telegram グループで /moderation を使ってください。")}, nil
	}
	if _, human := telegramHuman(m.Sender); !human {
		return plugin.Result{Text: l.panelDenied()}, nil
	}
	group, err := g.boundGroup(ctx, m.Room)
	if err != nil || group != (Group{m.Room.SiteID, m.GroupID}) || !g.manages(ctx, m.Room, m.Sender.ID) {
		return plugin.Result{Text: l.panelDenied()}, nil
	}
	now := g.now()
	session := panelSession{group: group, origin: m.Room, name: m.RoomName, owner: m.Sender.ID, locale: l, until: now.Add(panelLifetime)}
	session.link, _ = g.host.Link(ctx, "room", plugin.Route{Path: "/"})
	text, err := g.panelContent(ctx, session, "overview", now)
	if err != nil {
		return plugin.Result{}, err
	}
	// The button data carries no case ID, group ID, or login credential.
	token := rand.Text()
	if !g.manages(ctx, m.Room, m.Sender.ID) {
		return plugin.Result{Text: l.panelDenied()}, nil
	}
	session.message, err = g.host.ChatSend(ctx, plugin.ChatSendParams{Room: m.Room, Person: m.Sender.ID, Text: text, Buttons: session.buttons(token), ChatStyle: plugin.ChatStyle{NoPreview: true}})
	if err != nil {
		return plugin.Result{Text: l.say("私信发不过去。请先私聊机器人，或在本群用 /apps 打开群管理。", "I couldn't send a private message. Start a private chat with me, or open Group moderation via /apps in this group.", "個別メッセージを送信できません。先にボットとの個別チャットを開くか、このグループで /apps からグループ管理を開いてください。")}, nil
	}
	g.mu.Lock()
	if g.panels == nil {
		g.panels = make(map[string]panelSession)
	}
	for k, old := range g.panels {
		if !now.Before(old.until) || old.owner == session.owner && old.group == group {
			delete(g.panels, k)
		}
	}
	g.panels[token] = session
	g.mu.Unlock()
	return plugin.Result{Text: l.say("管理面板已私信给你。也可在本群用 /apps 打开。", "I sent the panel privately. You can also open it through /apps in this group.", "管理パネルを個別に送りました。このグループの /apps からも開けます。")}, nil
}

func (g *Guard) panelPress(ctx context.Context, p plugin.PressParams) (plugin.PressResult, error) {
	kind, rest, ok := strings.Cut(p.Data, ":")
	l := tongue(p.Scope.Lang)
	if ok && kind == "a" {
		return g.appealPress(ctx, p, rest, l)
	}
	page, token, ok := strings.Cut(rest, ":")
	if kind != "m" || !ok || (page != "overview" && page != "queue" && page != "daily") {
		return plugin.PressResult{Toast: l.panelDenied()}, nil
	}
	if _, dm := telegramDM(p.Room, p.Person); !dm {
		return plugin.PressResult{Toast: l.panelDenied()}, nil
	}
	g.mu.Lock()
	s, found := g.panels[token]
	g.mu.Unlock()
	now := g.now()
	if !found || s.owner != p.Person.ID || s.message.Room != p.Room || s.message.MessageID != p.MessageID || !now.Before(s.until) {
		return plugin.PressResult{Toast: l.panelDenied()}, nil
	}
	l = s.locale
	group, err := g.boundGroup(ctx, s.origin)
	if err != nil || group != s.group || !g.manages(ctx, s.origin, p.Person.ID) {
		_ = g.host.ChatEdit(ctx, plugin.ChatEditParams{Room: p.Room, MessageID: p.MessageID, Text: l.panelDenied()})
		return plugin.PressResult{Toast: l.panelDenied(), Alert: true}, nil
	}
	text, err := g.panelContent(ctx, s, page, now)
	if err != nil {
		return plugin.PressResult{}, err
	}
	if !g.manages(ctx, s.origin, p.Person.ID) {
		return plugin.PressResult{Toast: l.panelDenied(), Alert: true}, nil
	}
	if err := g.host.ChatEdit(ctx, plugin.ChatEditParams{Room: p.Room, MessageID: p.MessageID, Text: text, Buttons: s.buttons(token), ChatStyle: plugin.ChatStyle{NoPreview: true}}); err != nil {
		// Some hosts restrict editing private rooms even if sending from a group is allowed.
		_, err = g.host.ChatSend(ctx, plugin.ChatSendParams{Room: s.origin, Person: s.owner, Text: text, ChatStyle: plugin.ChatStyle{NoPreview: true}})
		if err != nil {
			return plugin.PressResult{Toast: l.panelDenied(), Alert: true}, nil
		}
	}
	return plugin.PressResult{}, nil
}

func (s panelSession) buttons(token string) [][]plugin.ChatButton {
	l := s.locale
	rows := [][]plugin.ChatButton{{
		{Text: l.say("概况", "Overview", "概要"), Data: "m:overview:" + token},
		{Text: l.say("待办", "Queue", "確認待ち"), Data: "m:queue:" + token},
		{Text: l.say("昨日简报", "Yesterday", "昨日の集計"), Data: "m:daily:" + token},
	}}
	if strings.HasPrefix(s.link, "https://") {
		rows = append(rows, []plugin.ChatButton{{Text: l.say("打开群管理应用", "Open group moderation", "グループ管理を開く"), URL: s.link}})
	}
	return rows
}

func (l tongue) panelDenied() string {
	return l.say("无法打开面板。请让本群管理员重新使用 /moderation。", "Panel unavailable. A current group admin can reopen it with /moderation.", "パネルを開けません。現在のグループ管理者が /moderation で開き直してください。")
}

func (g *Guard) panelContent(ctx context.Context, s panelSession, page string, now time.Time) (string, error) {
	l := s.locale
	body := clip(s.name, 80) + "\n"
	var summary guardSummary
	switch page {
	case "queue":
		var rows []string
		err := each(ctx, g, cases, "", func(e plugin.Entry[Case]) bool {
			c := e.Value
			if c.Group == s.group {
				var status string
				switch {
				case c.AppealState == appealPending:
					status = l.appealStatus(appealPending)
				case c.State == Waiting:
					status = l.say("待处理", "Needs action", "対応待ち")
				}
				if status != "" {
					rows = append(rows, e.Key+" · "+status+" · "+l.kind(c.Kind))
				}
			}
			return len(rows) < 8
		})
		if err != nil {
			return "", err
		}
		if len(rows) == 0 {
			rows = append(rows, l.say("没有待办。", "Nothing is pending.", "確認待ちはありません。"))
		}
		body += strings.Join(rows, "\n")
	default:
		from, to := now.UTC().AddDate(0, 0, -7), now.UTC()
		title := l.say("最近 7 天", "Last 7 days", "過去 7 日間")
		if page == "daily" {
			from, to = yesterday(now)
			title = l.dailyTitle(from)
		}
		var err error
		summary, err = g.summarize(ctx, s.group, from, to)
		if err != nil {
			return "", err
		}
		body += title + "\n" + strings.Join(summary.lines(l), "\n") + "\n" + fmt.Sprintf(l.say("当前待处理记录：%d · 待复核申诉：%d", "Current queue: %d cases · %d appeals", "現在の確認待ち：記録 %d 件・申立て %d 件"), summary.waiting, summary.pending)
	}
	if !strings.HasPrefix(s.link, "https://") {
		body += "\n\n" + l.say("在原群用 /apps 打开群管理。", "Use /apps in the original group to open Group moderation.", "元のグループで /apps からグループ管理を開いてください。")
	}
	return strings.TrimSpace(body), nil
}

var errRoomBinding = errors.New("moderation room unavailable")

func (g *Guard) boundGroup(ctx context.Context, room plugin.RoomRef) (Group, error) {
	account, chat, ok := telegramRoomAccount(room)
	if !ok {
		return Group{}, errRoomBinding
	}
	rooms, err := g.host.ChatRooms(ctx, plugin.ChatRoomsParams{Room: &room})
	if err != nil {
		return Group{}, err
	}
	chat, _, _ = strings.Cut(chat, "/")
	for _, v := range rooms {
		if v.RoomRef != room || !supportsModeration(v) {
			continue
		}
		group := Group{v.SiteID, v.GroupID}
		groupAccount, groupChat, ok := telegramRoomAccount(plugin.RoomRef{SiteID: v.SiteID, RoomID: v.GroupID})
		if ok && account == groupAccount && chat == groupChat && strings.HasPrefix(groupChat, "-") {
			return group, nil
		}
	}
	return Group{}, errRoomBinding
}
