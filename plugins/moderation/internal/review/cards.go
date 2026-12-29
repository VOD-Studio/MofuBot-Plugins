package review

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/policy"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/present"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

var quiet = plugin.ChatStyle{Markdown: true, NoPreview: true}

// Notify 只向管理员展示高危待办和原文，警告和申诉提示只发给当事人。
func (g *Desk) Notify(ctx context.Context, set policy.Settings, id string, c *record.Case) {
	switch {
	case c.State == record.Waiting:
		if set.Tell == policy.TellNone {
			return
		}
		set.Tell = policy.TellAdmins
	case c.State == record.Done && c.Action == record.Warn:
		g.noticePerson(ctx, *c, "按此群的广告规则记了一次警告。请查看群规；如有疑问，请联系该群管理员。")
		return
	case c.State != record.Done || c.Action != record.Mute:
		return
	}
	if g.tell(ctx, set, id, c) {
		g.attach(ctx, id, c.Cards)
	}
	if c.State == record.Done {
		g.tellPenalty(ctx, *c)
	}
}

func (g *Desk) deliverReport(ctx context.Context, id string, c *record.Case) {
	if g.tell(ctx, policy.Settings{Tell: policy.TellAdmins}, id, c) || g.post(ctx, id, c) {
		g.deciding.Lock()
		g.attach(ctx, id, c.Cards)
		g.deciding.Unlock()
	}
}

// tell 把记录发给管理员，发出去的写进 c.Cards，返回有没有人收到。
func (g *Desk) tell(ctx context.Context, set policy.Settings, id string, c *record.Case) bool {
	switch set.Tell {
	case policy.TellNone:
		return false
	case policy.TellRoom:
		return g.post(ctx, id, c)
	}
	managers, err := g.host.ChatPeople(ctx, plugin.ChatPeopleParams{Room: c.Room})
	if err != nil {
		g.warn("没有找到管理员", err)
		return false
	}
	now := g.now()
	for _, p := range managers {
		if !p.Manage || p.ID == "" || p.Automated || p.Self || telegram.IsChannel(p.ID) || len(c.Cards) >= 10 {
			continue
		}
		key := c.SiteID + "|" + p.ID
		if c.Kind != record.KindReport {
			g.mu.Lock()
			skip := now.Sub(g.silent[key]) < time.Hour
			g.mu.Unlock()
			if skip {
				continue
			}
		}
		sent, err := g.host.ChatSend(ctx, plugin.ChatSendParams{Room: c.Room, Person: p.ID, Text: present.Card(*c), Buttons: present.Buttons(*c, id), ChatStyle: quiet})
		if err != nil {
			// 自动通知别反复找收不到私信的人；手工重试举报不等这一个小时。
			if c.Kind != record.KindReport {
				g.mu.Lock()
				g.silent[key] = now
				g.mu.Unlock()
			}
			continue
		}
		c.Cards = append(c.Cards, record.Card{Room: sent.Room, MessageID: sent.MessageID, Recipient: p.ID})
	}
	return len(c.Cards) > 0
}

// attach 记下卡片发到了哪里。发出去以后可能马上就有人点，所以只改这一项。
func (g *Desk) attach(ctx context.Context, id string, cards []record.Card) {
	var now record.Case
	if err := record.Cases.Update(ctx, g.host, id, func(c *record.Case) error {
		if c.Kind == "" {
			return record.ErrGone
		}
		c.Cards = cards
		now = *c
		return nil
	}); err != nil {
		g.warn("没有记下卡片", err)
		return
	}
	if now.State != record.Waiting && now.Last != "" {
		g.refresh(ctx, id, now)
	}
}

// post 把记录发在群里，按钮只有管理员点得动。广告的内容不再说一遍。
func (g *Desk) post(ctx context.Context, id string, c *record.Case) bool {
	public := *c
	public.Text, public.Hits, public.By = "", nil, ""
	sent, err := g.host.ChatSend(ctx, plugin.ChatSendParams{Room: c.Room, Text: present.Card(public), Buttons: present.Buttons(*c, id), ChatStyle: quiet})
	if err != nil {
		g.warn("没有在群里说明", err)
		return false
	}
	c.Cards = append(c.Cards, record.Card{Room: sent.Room, MessageID: sent.MessageID})
	return true
}

// refresh 改掉发出去的卡片，别的管理员就知道已经处理过了。
func (g *Desk) refresh(ctx context.Context, id string, c record.Case) {
	for _, card := range c.Cards {
		shown := c
		if card.Room == c.Room {
			shown.Text, shown.Hits, shown.By = "", nil, ""
		}
		g.warn("没有改掉卡片", g.host.ChatEdit(ctx, plugin.ChatEditParams{Room: card.Room, MessageID: card.MessageID, Text: present.Card(shown), Buttons: present.Buttons(c, id), ChatStyle: quiet}))
	}
}

// Press 分派复核、二次确认和私聊面板的按钮。
func (g *Desk) Press(ctx context.Context, p plugin.PressParams, kind, rest string) (plugin.PressResult, error) {
	switch kind {
	case "m":
		return g.inbox.PanelPress(ctx, p, rest)
	case "a":
		return g.inbox.AppealPress(ctx, p, rest)
	case "q":
		return g.confirmPress(ctx, p, rest)
	case "c":
		action, id, _ := strings.Cut(rest, ":")
		return g.pressCase(ctx, p, id, action), nil
	default:
		return plugin.PressResult{Toast: record.ErrGone.Error()}, nil
	}
}

func (g *Desk) pressCase(ctx context.Context, p plugin.PressParams, id, action string) plugin.PressResult {
	g.deciding.Lock()
	c, found, err := record.Cases.Get(ctx, g.host, id)
	if err != nil {
		g.deciding.Unlock()
		return decisionToast(c, err)
	}
	if !found || c.SiteID != p.Room.SiteID || (p.Room == c.Room && p.GroupID != c.GroupID) {
		g.deciding.Unlock()
		return decisionToast(c, record.ErrGone)
	}
	if !slices.ContainsFunc(c.Cards, func(card record.Card) bool {
		return card.Room == p.Room && card.MessageID == p.MessageID && (card.Recipient == "" || card.Recipient == p.Person.ID)
	}) {
		g.deciding.Unlock()
		return decisionToast(c, record.ErrGone)
	}
	if !telegram.Manages(ctx, g.host, c.Room, p.Person.ID) {
		g.deciding.Unlock()
		return decisionToast(c, record.ErrManager)
	}
	if c.Mutation != "" {
		g.deciding.Unlock()
		return decisionToast(c, record.ErrMutation)
	}
	if action == record.Trust || !slices.Contains(c.Choices(), action) {
		g.deciding.Unlock()
		return decisionToast(c, record.ErrHandled)
	}
	seconds, err := g.caseSeconds(ctx, c, action)
	if err != nil {
		g.deciding.Unlock()
		return decisionToast(c, err)
	}
	origin := originGroupCard
	if p.Room != c.Room {
		origin = originPrivateCard
	}
	if record.HighRisk(action, seconds) {
		roomOK, err := telegram.ModerationRoom(ctx, g.host, c.Room, c.GroupID)
		if err == nil && !roomOK {
			err = errors.New(telegram.GroupRequired)
		}
		if err == nil {
			c.Person, err = telegram.ConfirmTarget(ctx, g.host, c.Room, c.Person, false)
		}
		if err == nil {
			err = g.askConfirm(ctx, confirmation{actor: p.Person.ID, action: action, id: id, source: origin, seconds: seconds, caseBefore: c})
		}
		g.deciding.Unlock()
		if err != nil {
			return decisionToast(c, err)
		}
		return plugin.PressResult{Toast: "请在确认卡片上确认或取消，未确认不会执行。"}
	}
	p.Room, p.GroupID = c.Room, c.GroupID
	c, effect, err := g.decideLocked(ctx, id, action, p.Person.Name, origin, &p, nil)
	g.deciding.Unlock()
	g.afterDecision(ctx, id, c, effect)
	return decisionToast(c, err)
}

func decisionToast(c record.Case, err error) plugin.PressResult {
	if errors.Is(err, record.ErrHandled) {
		return plugin.PressResult{Toast: err.Error() + "：" + present.Status(c)}
	}
	if err != nil {
		return plugin.PressResult{Toast: record.Clip(err.Error(), 180), Alert: true}
	}
	return plugin.PressResult{Toast: present.Status(c)}
}
