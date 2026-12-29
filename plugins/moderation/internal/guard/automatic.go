package guard

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/rules"
	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

// punish applies only the non-destructive part of a proposed high-risk action.
func (g *Guard) punish(ctx context.Context, set Settings, group Group, m plugin.ChatMessage, v rules.Verdict, version uint64) bool {
	now := g.now()
	id := caseID(now)
	c, deleted, err := g.enforceAd(ctx, set, group, m, v, version, now, id)
	if err != nil {
		warn("没有完成自动广告处理", err)
		return deleted
	}
	switch {
	case c.State == Waiting:
		g.tellReview(ctx, set, id, &c)
	case c.State == Done && c.Action == Warn:
		g.noticePerson(ctx, c, "按此群的广告规则记了一次警告。请查看群规；如有疑问，请联系该群管理员。")
	case c.State == Done && c.Action == Mute:
		if g.tell(ctx, set, id, &c) {
			g.attach(ctx, id, c.Cards)
		}
		g.tellPenalty(ctx, c)
	}
	return deleted
}

func (g *Guard) enforceAd(ctx context.Context, set Settings, group Group, m plugin.ChatMessage, v rules.Verdict, version uint64, now time.Time, id string) (Case, bool, error) {
	key := group.person(m.Sender.ID)
	lock := g.checkLock(key)
	lock.Lock()
	defer lock.Unlock()

	// 消息里附带的身份可能过时；处罚前查当前成员，不在群里的人只处理消息本身。
	list, err := g.host.ChatPeople(ctx, plugin.ChatPeopleParams{Room: m.Room, ID: m.Sender.ID})
	if err != nil || len(list) > 1 || len(list) > 0 && (list[0].ID != m.Sender.ID || list[0].Manage || list[0].Self || list[0].Automated) {
		return Case{}, false, err
	}
	c := newCase(KindAd, group, m, now)
	c.Hits, c.StrikeTrial = v.Hits, !set.Enforce
	var times int
	if err := people.Update(ctx, g.host, key, func(p *Person) error {
		times, c.StrikeAt = p.strike(set, now)
		return nil
	}); err != nil {
		return Case{}, false, err
	}
	c.Action = Delete
	if times > 0 {
		c.Action = set.Steps[min(times, len(set.Steps))-1]
	}
	if len(list) == 0 || channel(m.Sender.ID) && c.Action != Ban {
		c.Action = Delete
	}
	if c.Action == Mute {
		c.Hours = set.MuteHours
	}
	if !set.Enforce {
		c.State = Trial
		c.record(now, "自动规则", fmt.Sprintf("试运行 · 第 %d 次 · %s", times, c.Action))
		return c, false, cases.Put(ctx, g.host, id, c)
	}

	if requiresReview(c) {
		other, err := g.waitingReview(ctx, c)
		if err != nil {
			return c, false, err
		}
		if other {
			c.Action, c.Hours = Delete, 0
			c.record(now, "自动规则", "同群同一成员已有高危处置待确认")
		}
	}
	deleted := g.remove(ctx, &c, m, version)
	deleteError := c.Note
	switch {
	case requiresReview(c):
		c.State, c.Note = Waiting, "高危自动建议，须由管理员确认；尚未对成员执行处罚。"
	case c.Action == Mute:
		if err := g.shortMute(ctx, key, id, &c); err != nil {
			c.State, c.Note = Failed, err.Error()
		}
	default:
		if deleted || c.Action == Warn {
			c.State = Done
		}
	}
	if !deleted && (c.State == Done || c.State == Waiting) {
		if c.Note != "" && c.Note != deleteError {
			c.Note += " "
		} else {
			c.Note = ""
		}
		c.Note += "消息没有删掉：" + deleteError
	}
	c.record(now, "自动规则", fmt.Sprintf("第 %d 次 · %s · %s", times, c.Action, c.State))
	return c, deleted, cases.Put(ctx, g.host, id, c)
}

func (g *Guard) tellReview(ctx context.Context, set Settings, id string, c *Case) {
	if set.Tell == TellNone {
		return
	}
	set.Tell = TellAdmins // 高危待办与消息原文只发给管理员。
	if g.tell(ctx, set, id, c) {
		g.attach(ctx, id, c.Cards)
	}
}

func requiresReview(c Case) bool {
	return highRisk(c.Action, int64(c.Hours)*3600)
}

func (g *Guard) waitingReview(ctx context.Context, c Case) (bool, error) {
	found := false
	err := each(ctx, g, cases, "", func(e plugin.Entry[Case]) bool {
		v := e.Value
		found = v.Kind == c.Kind && v.State == Waiting && v.Group == c.Group && v.Person.ID == c.Person.ID && requiresReview(v)
		return !found
	})
	return found, err
}

func (g *Guard) shortMute(ctx context.Context, key, id string, c *Case) error {
	return g.overrideCheckHeld(ctx, key, func() error {
		// 未拿到平台结果时保留尝试标记，不能让旧案撤销这次可能已执行的禁言。
		c.Mutation, c.AppliedAt = Mute, g.now().UnixNano()
		reserved := *c
		reserved.State = Waiting
		if err := cases.Put(ctx, g.host, id, reserved); err != nil {
			c.Mutation, c.AppliedAt = "", 0
			return fmt.Errorf("%w：%w", plugin.ErrRefused, err)
		}
		in := plugin.ChatModerateParams{Room: c.Room, Action: plugin.ModerateMute, Person: c.Person.ID, Seconds: int64(c.Hours) * 3600}
		err := g.host.ChatModerate(ctx, in)
		if err == nil {
			c.State, c.Note, c.Mutation = Done, "", ""
			c.setApplied(g.now(), in.Seconds)
		} else if errors.Is(err, plugin.ErrUnsupported) || errors.Is(err, plugin.ErrRefused) {
			c.Mutation, c.AppliedAt = "", 0
		}
		return err
	})
}
