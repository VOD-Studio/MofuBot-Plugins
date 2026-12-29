package guard

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

func externalChange(p plugin.MemberParams) (action, detail string) {
	if p.By.ID == "" || p.By.Self || p.By.ID == p.Person.ID {
		return "", ""
	}
	switch p.Change {
	case "restricted":
		return Mute, "平台报告发言权限受限，具体期限未知"
	case "unrestricted":
		return plugin.ModerateUnmute, "平台报告解除发言限制"
	case plugin.MemberBanned:
		return Ban, "平台报告成员状态为已封禁，具体期限未知"
	case "unbanned":
		return plugin.ModerateUnban, "平台报告解除封禁"
	case plugin.MemberChanged:
		return plugin.MemberChanged, "平台报告成员身份或权限变化"
	case plugin.MemberLeft:
		return plugin.MemberChanged, "平台报告由其他账户触发成员离群，未推断具体操作"
	}
	return "", ""
}

func (g *Guard) auditExternal(ctx context.Context, group Group, p plugin.MemberParams, action, detail string) error {
	now := g.now()
	actor := strings.TrimSpace(p.By.Name)
	if actor == "" {
		actor = p.By.ID
	}
	c := Case{Group: group, Room: p.Room, RoomName: p.RoomName, At: now.Unix(), AppliedAt: now.UnixNano(), Kind: KindExternal,
		Person: p.Person, ActorID: p.By.ID, Last: actor, State: Done, Action: action, Note: detail}
	c.record(now, "Telegram 外部操作 · "+strings.Join(strings.Fields(actor), " "), detail)
	return cases.Put(ctx, g.host, caseID(now), c)
}

func (c Case) due(now time.Time) bool {
	return c.Kind != KindExternal && c.State == Done && c.Mutation == "" && c.Until > 0 && c.Until <= now.Unix() && (c.Action == Mute || c.Action == Ban)
}

func (g *Guard) expireCases(ctx context.Context, now time.Time) {
	warn("没有读取到期记录", each(ctx, g, cases, "", func(e plugin.Entry[Case]) bool {
		if e.Value.due(now) {
			c, err := g.markExpired(ctx, e.Key, now)
			warn("没有记录期限结束", err)
			if c.Kind != "" && err == nil {
				g.tellExpired(ctx, e.Key, c)
			}
		}
		return ctx.Err() == nil
	}))
}

func (g *Guard) tellExpired(ctx context.Context, id string, c Case) {
	g.policy.RLock()
	defer g.policy.RUnlock()
	set, _, err := settings.Get(ctx, g.host, everywhere)
	if err == nil && !set.GlobalPause {
		g.notifyLift(ctx, c)
		g.refresh(ctx, id, c)
	}
}

var errNotDue = errors.New("该案未到期")

func (g *Guard) markExpired(ctx context.Context, id string, now time.Time) (Case, error) {
	g.deciding.Lock()
	defer g.deciding.Unlock()
	var c Case
	// 先确定通知唯一归属。崩溃或平台返回不明确时宁可漏发，也不重复私信。
	err := cases.Update(ctx, g.host, id, func(v *Case) error {
		if !v.due(now) {
			return errNotDue
		}
		v.State = Expired
		v.record(now, "期限", "记录的期限已到；未请求平台解除限制")
		c = *v
		return nil
	})
	if errors.Is(err, errNotDue) {
		return Case{}, nil
	}
	return c, err
}

// notifyLift 只私信当事人。期限到达不代表 Telegram 当前已无其他限制。
func (g *Guard) notifyLift(ctx context.Context, c Case) {
	if c.Kind == KindExternal || (c.Action != Mute && c.Action != Hold && c.Action != Ban) {
		return
	}
	switch c.State {
	case Expired:
		g.noticePerson(ctx, c, "记录中的处罚期限已到。这不代表 Telegram 上的其他限制已经解除；如仍受限，请联系该群管理员。")
	case Undone:
		g.noticePerson(ctx, c, "管理员已解除这条处罚。如仍受限，请联系该群管理员。")
	}
}

func (g *Guard) noticePerson(ctx context.Context, c Case, text string) {
	if c.Person.ID == "" || channel(c.Person.ID) || c.Person.Automated || c.Person.Self {
		return
	}
	group := clip(strings.Join(strings.Fields(c.RoomName), " "), 80)
	if group != "" {
		text = fmt.Sprintf("群「%s」：%s", group, text)
	}
	// 没有和机器人私聊过的人收不到私信，不在群里补发。
	_, _ = g.host.ChatSend(ctx, plugin.ChatSendParams{Room: c.Room, Person: c.Person.ID, Text: text})
}
