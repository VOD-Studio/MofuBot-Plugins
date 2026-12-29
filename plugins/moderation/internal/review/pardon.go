package review

import (
	"cmp"
	"context"
	"errors"
	"strings"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/policy"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/storage"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

func (g *Desk) activeCases(ctx context.Context, group telegram.Group, id string) (out []plugin.Entry[record.Case], err error) {
	err = storage.Each(ctx, g.host, record.Cases, "", func(e plugin.Entry[record.Case]) bool {
		c := e.Value
		if c.Group == group && c.Person.ID == id && c.ActiveLift(g.now()) != "" {
			out = append(out, e)
		}
		return true
	})
	return out, err
}

func (g *Desk) pardon(ctx context.Context, args string, s plugin.Scope) (plugin.Result, error) {
	g.deciding.Lock()
	var notices []record.Case
	out, err := g.pardonLocked(ctx, args, s, &notices)
	g.deciding.Unlock()
	for _, c := range notices {
		g.notifyLift(ctx, c)
	}
	return out, err
}

func (g *Desk) pardonLocked(ctx context.Context, args string, s plugin.Scope, notices *[]record.Case) (plugin.Result, error) {
	if no := telegram.CommandDenial(ctx, g.host, s); no != "" {
		return plugin.Result{Text: no}, nil
	}
	m := s.Message
	group := telegram.Group{SiteID: m.Room.SiteID, GroupID: m.GroupID}
	words := strings.Fields(args)
	var person plugin.ChatPerson
	var records []plugin.Entry[record.Case]
	clearThrough := g.now()
	byID := m.ReplyTo == "" && len(words) > 0 && strings.HasPrefix(words[0], "telegram:")
	if byID {
		var err error
		records, err = g.activeCases(ctx, group, words[0])
		if err != nil {
			return plugin.Result{}, err
		}
		if len(records) == 0 {
			return plugin.Result{Text: "这个群没有该编号对应的待解除记录。请回复对方的消息或写上现在的 @用户名。"}, nil
		}
		person = records[0].Value.Person
	} else {
		var err error
		var said *plugin.ChatMessage
		person, said, _, err = telegram.Target(ctx, g.host, m, words, policy.EachUsername)
		if err != nil {
			if errors.Is(err, telegram.ErrTargetRequired) {
				return plugin.Result{Text: "请回复对方的消息，或写上 @用户名、处罚记录中的 Telegram 编号。"}, nil
			}
			return plugin.Result{Text: err.Error()}, nil
		}
		if said != nil && telegram.IsReport(*said) {
			return plugin.Result{Text: telegram.ReplyToOriginal}, nil
		}
		if _, err := telegram.RecheckCommand(ctx, g.host, m, person, words, true); err != nil {
			return plugin.Result{Text: err.Error()}, nil
		}
		records, err = g.activeCases(ctx, group, person.ID)
		if err != nil {
			return plugin.Result{}, err
		}
		if len(records) == 0 {
			return plugin.Result{Text: "这个群没有可解除的处罚记录。"}, nil
		}
	}

	text := ""
	all := true
	for _, op := range [...]struct{ action, label string }{
		{plugin.ModerateUnban, "解除封禁"}, {plugin.ModerateUnmute, "解除禁言"},
	} {
		if op.action == plugin.ModerateUnmute && telegram.IsChannel(person.ID) {
			continue
		}
		var latest record.Case
		var latestID string
		for _, e := range records {
			if e.Value.ActiveLift(g.now()) == op.action && (latestID == "" || record.NewerDecision(e.Value, e.Key, latest, latestID)) {
				latest, latestID = e.Value, e.Key
			}
		}
		if latestID == "" {
			continue
		}
		run := func() error {
			p, err := telegram.RecheckCommand(ctx, g.host, m, person, words, true)
			if err != nil {
				return err
			}
			person = p
			return g.lift(ctx, latestID, latest, record.AuditActor(m.Sender.Name, m.Sender.ID))
		}
		err := g.withMember(ctx, group, person.ID, op.action == plugin.ModerateUnmute, run)
		if err != nil {
			text += op.label + "失败：" + err.Error() + "。"
			all = false
			continue
		}
		text += op.label + "成功。"
		latest.State = record.Undone
		*notices = append(*notices, latest)
		for _, e := range records {
			if e.Value.LiftAction() != op.action {
				continue
			}
			var changed record.Case
			if err := record.Cases.Update(ctx, g.host, e.Key, func(c *record.Case) error {
				if c.LiftAction() != op.action {
					return record.ErrGone
				}
				c.State, c.Last, c.ActorID, c.Mutation = record.Undone, m.Sender.Name, m.Sender.ID, ""
				c.Audit(g.now(), record.AuditActor(c.Last, c.ActorID), "指令："+op.label)
				changed = *c
				return nil
			}); err != nil {
				if !errors.Is(err, record.ErrGone) {
					g.warn("没有改记录", err)
					text += "没能更新" + op.label + "的记录。"
					all = false
				}
				continue
			}
			g.refresh(ctx, e.Key, changed)
		}
	}
	text = cmp.Or(record.Clip(person.Name, 40), person.ID) + "：" + text
	if !all {
		return plugin.Result{Text: text}, nil
	}
	if err := policy.People.Update(ctx, g.host, group.PersonKey(person.ID), func(p *policy.Person) error {
		p.ClearStrikes(clearThrough)
		return nil
	}); err != nil {
		g.warn("没有清除处罚次数", err)
		text += "没能清除之前的处罚次数。"
	} else {
		text += "之前的次数也清掉了。"
	}
	return plugin.Result{Text: text}, nil
}
