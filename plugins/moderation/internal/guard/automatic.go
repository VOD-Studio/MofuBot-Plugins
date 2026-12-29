package guard

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/policy"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/rules"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/storage"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

// punish 自动处理广告，高风险处置只生成待复核的建议。
func (g *Guard) punish(ctx context.Context, set policy.Settings, group telegram.Group, m plugin.ChatMessage, v rules.Verdict, version uint64) bool {
	now := g.now()
	id := record.ID(now)
	c, deleted, err := g.enforceAd(ctx, set, group, m, v, version, now, id)
	if err != nil {
		warn("没有完成自动广告处理", err)
		return deleted
	}
	g.review.Notify(ctx, set, id, &c)
	return deleted
}

func (g *Guard) enforceAd(ctx context.Context, set policy.Settings, group telegram.Group, m plugin.ChatMessage, v rules.Verdict, version uint64, now time.Time, id string) (record.Case, bool, error) {
	key := group.PersonKey(m.Sender.ID)
	lock := g.checkLock(key)
	lock.Lock()
	defer lock.Unlock()

	// 消息里附带的身份可能过时；处罚前查当前成员，不在群里的人只处理消息本身。
	list, err := g.host.ChatPeople(ctx, plugin.ChatPeopleParams{Room: m.Room, ID: m.Sender.ID})
	if err != nil || len(list) > 1 || len(list) > 0 && (list[0].ID != m.Sender.ID || list[0].Manage || list[0].Self || list[0].Automated) {
		return record.Case{}, false, err
	}
	c := record.New(record.KindAd, group, m, now)
	c.Hits, c.StrikeTrial = v.Hits, !set.Enforce
	var times int
	if err := policy.People.Update(ctx, g.host, key, func(p *policy.Person) error {
		times, c.StrikeAt = p.Strike(set, now)
		return nil
	}); err != nil {
		return record.Case{}, false, err
	}
	c.Action = record.Delete
	if times > 0 {
		c.Action = set.Steps[min(times, len(set.Steps))-1]
	}
	if len(list) == 0 || telegram.IsChannel(m.Sender.ID) && c.Action != record.Ban {
		c.Action = record.Delete
	}
	if c.Action == record.Mute {
		c.Hours = set.MuteHours
	}
	if !set.Enforce {
		c.State = record.Trial
		c.Audit(now, "自动规则", fmt.Sprintf("试运行 · 第 %d 次 · %s", times, c.Action))
		return c, false, record.Cases.Put(ctx, g.host, id, c)
	}

	if requiresReview(c) {
		other, err := g.waitingReview(ctx, c)
		if err != nil {
			return c, false, err
		}
		if other {
			c.Action, c.Hours = record.Delete, 0
			c.Audit(now, "自动规则", "同群同一成员已有高危处置待确认")
		}
	}
	deleted := g.remove(ctx, &c, m, version)
	deleteError := c.Note
	switch {
	case requiresReview(c):
		c.State, c.Note = record.Waiting, "高危自动建议，须由管理员确认；尚未对成员执行处罚。"
	case c.Action == record.Mute:
		if err := g.shortMute(ctx, key, id, &c); err != nil {
			c.State, c.Note = record.Failed, err.Error()
		}
	default:
		if deleted || c.Action == record.Warn {
			c.State = record.Done
		}
	}
	if !deleted && (c.State == record.Done || c.State == record.Waiting) {
		if c.Note != "" && c.Note != deleteError {
			c.Note += " "
		} else {
			c.Note = ""
		}
		c.Note += "消息没有删掉：" + deleteError
	}
	c.Audit(now, "自动规则", fmt.Sprintf("第 %d 次 · %s · %s", times, c.Action, c.State))
	return c, deleted, record.Cases.Put(ctx, g.host, id, c)
}

func requiresReview(c record.Case) bool {
	return record.HighRisk(c.Action, int64(c.Hours)*3600)
}

func (g *Guard) waitingReview(ctx context.Context, c record.Case) (bool, error) {
	found := false
	err := storage.Each(ctx, g.host, record.Cases, "", func(e plugin.Entry[record.Case]) bool {
		v := e.Value
		found = v.Kind == c.Kind && v.State == record.Waiting && v.Group == c.Group && v.Person.ID == c.Person.ID && requiresReview(v)
		return !found
	})
	return found, err
}

func (g *Guard) shortMute(ctx context.Context, key, id string, c *record.Case) error {
	return g.overrideCheckHeld(ctx, key, func() error {
		// 未拿到平台结果时保留尝试标记，不能让旧案撤销这次可能已执行的禁言。
		c.Mutation, c.AppliedAt = record.Mute, g.now().UnixNano()
		reserved := *c
		reserved.State = record.Waiting
		if err := record.Cases.Put(ctx, g.host, id, reserved); err != nil {
			c.Mutation, c.AppliedAt = "", 0
			return fmt.Errorf("%w：%w", plugin.ErrRefused, err)
		}
		in := plugin.ChatModerateParams{Room: c.Room, Action: plugin.ModerateMute, Person: c.Person.ID, Seconds: int64(c.Hours) * 3600}
		err := g.host.ChatModerate(ctx, in)
		if err == nil {
			c.State, c.Note, c.Mutation = record.Done, "", ""
			c.SetApplied(g.now(), in.Seconds)
		} else if errors.Is(err, plugin.ErrUnsupported) || errors.Is(err, plugin.ErrRefused) {
			c.Mutation, c.AppliedAt = "", 0
		}
		return err
	})
}
