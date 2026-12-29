package review

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/policy"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/present"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

const (
	originGroupCard   = "群卡"
	originPrivateCard = "管理员私信卡"
)

// Decide 从后台或群管理面板复核案件。
func (g *Desk) Decide(ctx context.Context, id, action, by string, button *plugin.PressParams) (record.Case, error) {
	origin := "后台"
	if button != nil {
		origin = "群管理面板"
	}
	g.deciding.Lock()
	c, effect, err := g.decideLocked(ctx, id, action, by, origin, button, nil)
	g.deciding.Unlock()
	g.afterDecision(ctx, id, c, effect)
	return c, err
}

type decisionEffect struct {
	saved, lifted, penalized bool
}

func (g *Desk) afterDecision(ctx context.Context, id string, c record.Case, effect decisionEffect) {
	if effect.saved {
		g.refresh(ctx, id, c)
	}
	if effect.lifted {
		g.notifyLift(ctx, c)
	}
	if effect.penalized {
		g.tellPenalty(ctx, c)
	}
}

func (g *Desk) decideLocked(ctx context.Context, id, requested, by, origin string, button *plugin.PressParams, confirmed *confirmation) (record.Case, decisionEffect, error) {
	c, found, err := record.Cases.Get(ctx, g.host, id)
	var effect decisionEffect
	if err != nil {
		return c, effect, err
	}
	if !found || button != nil && (c.SiteID != button.Room.SiteID || c.GroupID != button.GroupID) {
		return c, effect, record.ErrGone
	}
	// 私信回调和房间应用在入口绑定原群；真正处置时再查权限。
	checkManager := func() error {
		if button != nil && !telegram.Manages(ctx, g.host, c.Room, button.Person.ID) {
			return fmt.Errorf("%w: %w", plugin.ErrRefused, record.ErrManager)
		}
		return nil
	}
	if err := checkManager(); err != nil {
		return c, effect, err
	}
	if c.Mutation != "" {
		return c, effect, record.ErrMutation
	}
	reviewBasis := c
	if c.LiftAction() != "" && c.ActiveLift(g.now()) == "" {
		reviewBasis.State = record.Expired
	}
	action, err := record.ReviewChoice(reviewBasis, requested)
	if err != nil {
		return c, effect, err
	}
	if action != record.ReviewOnly && !slices.Contains(c.Choices(), action) {
		return c, effect, record.ErrHandled
	}
	before := c
	seconds, err := g.caseSeconds(ctx, c, action)
	if err != nil {
		return c, effect, err
	}
	if confirmed == nil && (origin == originGroupCard || origin == originPrivateCard) && record.HighRisk(action, seconds) {
		return c, effect, record.ErrStale
	}
	if confirmed != nil && (confirmed.caseBefore.Group != c.Group || confirmed.caseBefore.Room != c.Room ||
		confirmed.caseBefore.Person.ID != c.Person.ID || confirmed.caseBefore.MessageID != c.MessageID ||
		confirmed.caseBefore.AppliedAt != c.AppliedAt || confirmed.caseBefore.State != c.State ||
		confirmed.caseBefore.Action != c.Action || confirmed.seconds != seconds) {
		return c, effect, record.ErrStale
	}
	var partial error
	actorID := ""
	if button != nil {
		actorID = button.Person.ID
	}
	actor := record.AuditActor(by, actorID)
	run := func() error {
		if err := checkManager(); err != nil {
			return err
		}
		if action != record.Ignore && action != record.ReviewOnly {
			p, err := telegram.ConfirmTarget(ctx, g.host, c.Room, c.Person, action == record.Undo || action == record.Trust)
			if err != nil {
				return fmt.Errorf("%w: %w", plugin.ErrRefused, err)
			}
			c.Person = p
		}
		c.Last, c.ActorID = by, actorID
		switch action {
		case record.ReviewOnly:
			if requested == record.AcceptAppeal && c.State != record.Undone {
				return g.forgive(ctx, c, false)
			}
		case record.Ignore:
			c.State = record.Ignored
		case record.Undo, record.Trust:
			if err := g.lift(ctx, id, c, actor); err != nil {
				return err
			}
			effect.lifted = c.LiftAction() != ""
			if err := g.forgive(ctx, c, action == record.Trust); err != nil {
				if !effect.lifted {
					return err
				}
				partial = fmt.Errorf("处罚已解除，但未能更新累计次数：%w", err)
			}
			if c.State == record.Done {
				c.State = record.Undone
			} else {
				c.State = record.Ignored
			}
		default:
			if confirmed != nil && !g.now().Before(confirmed.until) {
				return fmt.Errorf("%w: %w", plugin.ErrRefused, errConfirmationExpired)
			}
			var appliedAt time.Time
			if err := g.mutateCase(ctx, id, action, actor, func() error {
				appliedAt = g.now()
				if confirmed != nil && !appliedAt.Before(confirmed.until) {
					return fmt.Errorf("%w: %w", plugin.ErrRefused, errConfirmationExpired)
				}
				if action == record.Delete {
					return g.host.ChatModerate(ctx, plugin.ChatModerateParams{
						Room: c.Room, Action: plugin.ModerateDelete, MessageIDs: []string{c.MessageID},
					})
				}
				op := action
				if action == record.Hold {
					op = plugin.ModerateMute
				}
				return g.host.ChatModerate(ctx, plugin.ChatModerateParams{Room: c.Room, Action: op, Person: c.Person.ID, Seconds: seconds})
			}); err != nil {
				return err
			}
			c.State, c.Action, c.Note = record.Done, action, ""
			c.SetApplied(appliedAt, seconds)
			effect.penalized = action != record.Delete
			if effect.penalized && c.MessageID != "" && before.State != record.Done {
				// 处罚获准后仅清理仍在的原消息。自动拦下的广告和封禁已清理的消息不再请求。
				list, err := g.host.ChatMessages(ctx, plugin.ChatMessagesParams{Room: c.Room, IDs: []string{c.MessageID}})
				if err == nil && len(list) == 1 && list[0].Room == c.Room && list[0].GroupID == c.GroupID &&
					list[0].ID == c.MessageID && list[0].Sender.ID == c.Person.ID {
					err = g.host.ChatModerate(ctx, plugin.ChatModerateParams{
						Room: c.Room, Action: plugin.ModerateDelete, MessageIDs: []string{c.MessageID},
					})
				}
				if err != nil {
					c.Note = "未能清理原消息：" + record.Clip(err.Error(), 120)
				}
			}
		}
		return nil
	}

	lift := c.LiftAction()
	switch {
	case action == record.Mute || action == record.Hold || action == record.Kick || action == record.Ban,
		(action == record.Undo || action == record.Trust) && lift == plugin.ModerateUnmute:
		err = g.withMember(ctx, c.Group, c.Person.ID, true, run)
	case (action == record.Undo || action == record.Trust) && lift != "":
		err = g.withMember(ctx, c.Group, c.Person.ID, false, run)
	default:
		err = run()
	}
	if err != nil {
		return before, effect, err
	}
	now := g.now()
	c.FinishReview(now, requested, by)
	auditAction := present.Label(action)
	switch requested {
	case record.AcceptAppeal:
		auditAction = "通过申诉，记为误判"
		if action == record.Undo {
			auditAction += "并撤销处罚"
		}
	case record.RejectAppeal:
		auditAction = "驳回申诉"
	}
	if origin != actor {
		auditAction = origin + "：" + auditAction
	}
	c.Audit(now, actor, auditAction)
	c.Mutation = ""
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err := record.Cases.Update(finish, g.host, id, func(latest *record.Case) error {
		if latest.Kind == "" {
			return record.ErrGone
		}
		c.Cards = latest.Cards
		*latest = c
		return nil
	}); err != nil {
		if effect.penalized || effect.lifted || action == record.Delete {
			return c, effect, fmt.Errorf("平台已执行，但未能更新记录：%w", err)
		}
		return c, effect, err
	}
	effect.saved = true
	return c, effect, partial
}

// lift 在目标成员的锁内检查更晚的处罚。外部管理员的动作不能被旧记录覆盖。
func (g *Desk) lift(ctx context.Context, id string, c record.Case, actor string) error {
	op := c.LiftAction()
	if op == "" {
		return nil
	}
	if c.ActiveLift(g.now()) == "" {
		return fmt.Errorf("%w: %w", plugin.ErrRefused, record.ErrExpired)
	}

	if err := record.CheckLift(ctx, g.host, id, c, op, g.now); err != nil {
		return err
	}
	return g.mutateCase(ctx, id, op, actor, func() error {
		return g.host.ChatModerate(ctx, plugin.ChatModerateParams{Room: c.Room, Action: op, Person: c.Person.ID})
	})
}

func denied(err error) bool {
	return errors.Is(err, plugin.ErrRefused) || errors.Is(err, plugin.ErrUnsupported)
}

// mutateCase 在请求平台之前写下执行标记。结果不明确时保留标记，避免重复处罚或解除。
func (g *Desk) mutateCase(ctx context.Context, id, action, actor string, run func() error) error {
	err := record.Cases.Update(ctx, g.host, id, func(c *record.Case) error {
		if c.Kind == "" {
			return record.ErrGone
		}
		if c.Mutation != "" {
			return record.ErrMutation
		}
		c.Mutation = action
		c.Audit(g.now(), actor, "请求平台操作："+action)
		return nil
	})
	if err != nil {
		return fmt.Errorf("%w: %w", plugin.ErrRefused, err)
	}
	err = run()
	if denied(err) {
		finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		g.warn("没有清除平台操作标记", record.Cases.Update(finish, g.host, id, func(c *record.Case) error {
			c.Mutation = ""
			c.Audit(g.now(), actor, "平台拒绝操作："+action)
			return nil
		}))
	}
	return err
}

func (g *Desk) caseSeconds(ctx context.Context, c record.Case, action string) (int64, error) {
	if action != record.Mute {
		return 0, nil
	}
	set, _, err := policy.Read(ctx, g.host, c.Group)
	return int64(set.MuteHours) * 3600, err
}

// forgive 去掉这条记录记下的一次，trusted 时以后都放行。
func (g *Desk) forgive(ctx context.Context, c record.Case, trusted bool) error {
	return policy.People.Update(ctx, g.host, c.PersonKey(c.Person.ID), func(p *policy.Person) error {
		p.Forgive(c)
		p.Trusted = p.Trusted || trusted
		p.Name, p.Username = c.Person.Name, c.Person.Username
		if p.First == 0 {
			p.First, p.Seen = g.now().Unix(), g.now().Unix()
		}
		return nil
	})
}
