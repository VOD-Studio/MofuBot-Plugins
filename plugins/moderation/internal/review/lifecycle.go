package review

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/policy"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/storage"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

// AuditExternal 记录 Telegram 中由其他人作出的处置，供撤销时核对。
func (g *Desk) AuditExternal(ctx context.Context, group telegram.Group, p plugin.MemberParams, action, detail string) error {
	now := g.now()
	actor := strings.TrimSpace(p.By.Name)
	if actor == "" {
		actor = p.By.ID
	}
	c := record.Case{
		Group: group, Room: p.Room, RoomName: p.RoomName, At: now.Unix(), AppliedAt: now.UnixNano(), Kind: record.KindExternal,
		Person: p.Person, ActorID: p.By.ID, Last: actor, State: record.Done, Action: action, Note: detail,
	}
	c.Audit(now, "Telegram 外部操作 · "+strings.Join(strings.Fields(actor), " "), detail)
	return record.Cases.Put(ctx, g.host, record.ID(now), c)
}

// Expire 关闭已到期的案件，不向平台发起解禁。
func (g *Desk) Expire(ctx context.Context, now time.Time) {
	g.inbox.Prune(now)
	g.warn("没有读取到期记录", storage.Each(ctx, g.host, record.Cases, "", func(e plugin.Entry[record.Case]) bool {
		if e.Value.Due(now) {
			c, err := g.markExpired(ctx, e.Key, now)
			g.warn("没有记录期限结束", err)
			if c.Kind != "" && err == nil {
				g.tellExpired(ctx, e.Key, c)
			}
		}
		return ctx.Err() == nil
	}))
}

func (g *Desk) tellExpired(ctx context.Context, id string, c record.Case) {
	g.readPolicy.Lock()
	defer g.readPolicy.Unlock()
	set, _, err := policy.SettingsStore.Get(ctx, g.host, policy.SharedKey)
	if err == nil && !set.GlobalPause {
		g.notifyLift(ctx, c)
		g.refresh(ctx, id, c)
	}
}

var errNotDue = errors.New("该案未到期")

func (g *Desk) markExpired(ctx context.Context, id string, now time.Time) (record.Case, error) {
	g.deciding.Lock()
	defer g.deciding.Unlock()
	var c record.Case
	// 先确定通知唯一归属。崩溃或平台返回不明确时宁可漏发，也不重复私信。
	err := record.Cases.Update(ctx, g.host, id, func(v *record.Case) error {
		if !v.Due(now) {
			return errNotDue
		}
		v.State = record.Expired
		v.Audit(now, "期限", "记录的期限已到；未请求平台解除限制")
		c = *v
		return nil
	})
	if errors.Is(err, errNotDue) {
		return record.Case{}, nil
	}
	return c, err
}

// notifyLift 只私信当事人。期限到达不代表 Telegram 当前已无其他限制。
func (g *Desk) notifyLift(ctx context.Context, c record.Case) {
	if c.Kind == record.KindExternal || (c.Action != record.Mute && c.Action != record.Hold && c.Action != record.Ban) {
		return
	}
	switch c.State {
	case record.Expired:
		g.noticePerson(ctx, c, "记录中的处罚期限已到。这不代表 Telegram 上的其他限制已经解除；如仍受限，请联系该群管理员。")
	case record.Undone:
		g.noticePerson(ctx, c, "管理员已解除这条处罚。如仍受限，请联系该群管理员。")
	}
}

func (g *Desk) noticePerson(ctx context.Context, c record.Case, text string) {
	if c.Person.ID == "" || telegram.IsChannel(c.Person.ID) || c.Person.Automated || c.Person.Self {
		return
	}
	group := record.Clip(strings.Join(strings.Fields(c.RoomName), " "), 80)
	if group != "" {
		text = fmt.Sprintf("群「%s」：%s", group, text)
	}
	// 没有和机器人私聊过的人收不到私信，不在群里补发。
	_, _ = g.host.ChatSend(ctx, plugin.ChatSendParams{Room: c.Room, Person: c.Person.ID, Text: text})
}
