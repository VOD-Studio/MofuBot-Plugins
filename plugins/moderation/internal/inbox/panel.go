package inbox

import (
	"context"
	"crypto/rand"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/present"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/storage"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/summary"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

const panelLifetime = 15 * time.Minute

type panelSession struct {
	group   telegram.Group
	origin  plugin.RoomRef
	name    string
	owner   string
	locale  present.Language
	link    string
	until   time.Time
	message plugin.ChatSent
}

// Panel 将群管理面板私发给发起命令的管理员。
func (g *Inbox) Panel(ctx context.Context, _ string, s plugin.Scope) (plugin.Result, error) {
	l := present.Language(s.Lang)
	m := s.Message
	if m == nil || m.Direct || m.GroupID == "" || m.Room.SiteID != s.SiteID || m.Room.RoomID != s.RoomID {
		return plugin.Result{Text: l.Say("请在要管理的 Telegram 群里使用 /moderation。", "Use /moderation in the Telegram group you want to manage.", "管理する Telegram グループで /moderation を使ってください。")}, nil
	}
	if _, human := telegram.Human(m.Sender); !human {
		return plugin.Result{Text: l.PanelDenied()}, nil
	}
	group, err := telegram.BoundGroup(ctx, g.host, m.Room)
	if err != nil || group != (telegram.Group{SiteID: m.Room.SiteID, GroupID: m.GroupID}) || !telegram.Manages(ctx, g.host, m.Room, m.Sender.ID) {
		return plugin.Result{Text: l.PanelDenied()}, nil
	}
	now := g.now()
	session := panelSession{group: group, origin: m.Room, name: m.RoomName, owner: m.Sender.ID, locale: l, until: now.Add(panelLifetime)}
	session.link, _ = g.host.Link(ctx, "room", plugin.Route{Path: "/"})
	text, err := g.panelContent(ctx, session, "overview", now)
	if err != nil {
		return plugin.Result{}, err
	}
	// 按钮不携带案件编号、群号或登录凭证。
	token := rand.Text()
	if !telegram.Manages(ctx, g.host, m.Room, m.Sender.ID) {
		return plugin.Result{Text: l.PanelDenied()}, nil
	}
	session.message, err = g.host.ChatSend(ctx, plugin.ChatSendParams{Room: m.Room, Person: m.Sender.ID, Text: text, Buttons: session.buttons(token), ChatStyle: plugin.ChatStyle{NoPreview: true}})
	if err != nil {
		return plugin.Result{Text: l.Say("私信发不过去。请先私聊机器人，或在本群用 /apps 打开群管理。", "I couldn't send a private message. Start a private chat with me, or open Group moderation via /apps in this group.", "個別メッセージを送信できません。先にボットとの個別チャットを開くか、このグループで /apps からグループ管理を開いてください。")}, nil
	}
	g.mu.Lock()
	for k, old := range g.panels {
		if !now.Before(old.until) || old.owner == session.owner && old.group == group {
			delete(g.panels, k)
		}
	}
	g.panels[token] = session
	g.mu.Unlock()
	return plugin.Result{Text: l.Say("管理面板已私信给你。也可在本群用 /apps 打开。", "I sent the panel privately. You can also open it through /apps in this group.", "管理パネルを個別に送りました。このグループの /apps からも開けます。")}, nil
}

// PanelPress 每次切换面板都重新核实当前的群管理员身份。
func (g *Inbox) PanelPress(ctx context.Context, p plugin.PressParams, rest string) (plugin.PressResult, error) {
	l := present.Language(p.Scope.Lang)
	page, token, ok := strings.Cut(rest, ":")
	if !ok || (page != "overview" && page != "queue" && page != "daily") {
		return plugin.PressResult{Toast: l.PanelDenied()}, nil
	}
	if _, dm := telegram.DirectAccount(p.Room, p.Person); !dm {
		return plugin.PressResult{Toast: l.PanelDenied()}, nil
	}
	g.mu.Lock()
	s, found := g.panels[token]
	g.mu.Unlock()
	now := g.now()
	if !found || s.owner != p.Person.ID || s.message.Room != p.Room || s.message.MessageID != p.MessageID || !now.Before(s.until) {
		return plugin.PressResult{Toast: l.PanelDenied()}, nil
	}
	l = s.locale
	group, err := telegram.BoundGroup(ctx, g.host, s.origin)
	if err != nil || group != s.group || !telegram.Manages(ctx, g.host, s.origin, p.Person.ID) {
		_ = g.host.ChatEdit(ctx, plugin.ChatEditParams{Room: p.Room, MessageID: p.MessageID, Text: l.PanelDenied()})
		return plugin.PressResult{Toast: l.PanelDenied(), Alert: true}, nil
	}
	text, err := g.panelContent(ctx, s, page, now)
	if err != nil {
		return plugin.PressResult{}, err
	}
	if !telegram.Manages(ctx, g.host, s.origin, p.Person.ID) {
		return plugin.PressResult{Toast: l.PanelDenied(), Alert: true}, nil
	}
	if err := g.host.ChatEdit(ctx, plugin.ChatEditParams{Room: p.Room, MessageID: p.MessageID, Text: text, Buttons: s.buttons(token), ChatStyle: plugin.ChatStyle{NoPreview: true}}); err != nil {
		// 有些宿主允许从群里发私信，但不允许编辑私聊消息。
		_, err = g.host.ChatSend(ctx, plugin.ChatSendParams{Room: s.origin, Person: s.owner, Text: text, ChatStyle: plugin.ChatStyle{NoPreview: true}})
		if err != nil {
			return plugin.PressResult{Toast: l.PanelDenied(), Alert: true}, nil
		}
	}
	return plugin.PressResult{}, nil
}

func (s panelSession) buttons(token string) [][]plugin.ChatButton {
	l := s.locale
	rows := [][]plugin.ChatButton{{
		{Text: l.Say("概况", "Overview", "概要"), Data: "m:overview:" + token},
		{Text: l.Say("待办", "Queue", "確認待ち"), Data: "m:queue:" + token},
		{Text: l.Say("昨日简报", "Yesterday", "昨日の集計"), Data: "m:daily:" + token},
	}}
	if strings.HasPrefix(s.link, "https://") {
		rows = append(rows, []plugin.ChatButton{{Text: l.Say("打开群管理应用", "Open group moderation", "グループ管理を開く"), URL: s.link}})
	}
	return rows
}

func (g *Inbox) panelContent(ctx context.Context, s panelSession, page string, now time.Time) (string, error) {
	l := s.locale
	body := record.Clip(s.name, 80) + "\n"
	switch page {
	case "queue":
		var rows []string
		err := storage.Each(ctx, g.host, record.Cases, "", func(e plugin.Entry[record.Case]) bool {
			c := e.Value
			if c.Group == s.group {
				var status string
				switch {
				case c.AppealState == record.AppealPending:
					status = l.AppealStatus(record.AppealPending)
				case c.State == record.Waiting:
					status = l.Say("待处理", "Needs action", "対応待ち")
				}
				if status != "" {
					rows = append(rows, e.Key+" · "+status+" · "+l.Kind(c.Kind))
				}
			}
			return len(rows) < 8
		})
		if err != nil {
			return "", err
		}
		if len(rows) == 0 {
			rows = append(rows, l.Say("没有待办。", "Nothing is pending.", "確認待ちはありません。"))
		}
		body += strings.Join(rows, "\n")
	default:
		from, to := now.UTC().AddDate(0, 0, -7), now.UTC()
		title := l.Say("最近 7 天", "Last 7 days", "過去 7 日間")
		if page == "daily" {
			from, to = summary.Yesterday(now)
			title = summary.Title(l, from)
		}
		counts, err := summary.Summarize(ctx, g.host, s.group, from, to)
		if err != nil {
			return "", err
		}
		body += title + "\n" + strings.Join(counts.Lines(l), "\n") + "\n" + counts.Queue(l)
	}
	if !strings.HasPrefix(s.link, "https://") {
		body += "\n\n" + l.Say("在原群用 /apps 打开群管理。", "Use /apps in the original group to open Group moderation.", "元のグループで /apps からグループ管理を開いてください。")
	}
	return strings.TrimSpace(body), nil
}
