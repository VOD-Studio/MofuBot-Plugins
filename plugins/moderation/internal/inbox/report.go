package inbox

import (
	"context"
	"slices"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/policy"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/storage"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

// Report 只登记回复所指的原消息，不执行处罚。
func (g *Inbox) Report(ctx context.Context, _ string, s plugin.Scope) (plugin.Result, error) {
	m := s.Message
	if m == nil || m.Direct || m.GroupID == "" {
		return plugin.Result{Text: telegram.GroupRequired}, nil
	}
	ok, err := telegram.ModerationRoom(ctx, g.host, m.Room, m.GroupID)
	if err != nil {
		return plugin.Result{}, err
	}
	if !ok {
		return plugin.Result{Text: telegram.GroupRequired}, nil
	}
	if m.ReplyTo == "" {
		return plugin.Result{Text: "没有提交举报。请先回复要举报的原消息，再手动输入举报命令。"}, nil
	}
	if m.Sender.ID == "" || m.Sender.Self || m.Sender.Automated || telegram.IsChannel(m.Sender.ID) {
		return plugin.Result{Text: "请以自己的 Telegram 账号举报。"}, nil
	}
	group := telegram.Group{SiteID: m.Room.SiteID, GroupID: m.GroupID}
	set, _, err := policy.Read(ctx, g.host, group)
	if err != nil {
		return plugin.Result{}, err
	}
	if set.Off {
		return plugin.Result{Text: "这个群没有打开群管理。"}, nil
	}

	g.deciding.Lock()
	id, c, reply, err := g.registerReport(ctx, m, group)
	deliver := id != "" && g.startReportDelivery(id)
	g.deciding.Unlock()
	if reply != "" || err != nil {
		return plugin.Result{Text: reply}, err
	}
	// 回执只确认收到了合法格式的请求，不公开案件状态、举报人数、是否限频或送达。
	out := plugin.Result{Text: "举报请求已收到，谢谢。"}
	if !deliver {
		return out, nil
	}
	defer func() {
		g.mu.Lock()
		delete(g.reporting, id)
		g.mu.Unlock()
	}()
	g.deliver(ctx, id, &c)
	return out, nil
}

// registerReport 持有 deciding；不同举报人的请求与管理动作串行写案，通知在锁外。
func (g *Inbox) registerReport(ctx context.Context, m *plugin.ChatMessage, group telegram.Group) (string, record.Case, string, error) {
	var id string
	var c record.Case
	if err := storage.Each(ctx, g.host, record.Cases, "", func(e plugin.Entry[record.Case]) bool {
		v := e.Value
		if v.Kind == record.KindReport && v.Group == group && v.Room == m.Room && v.MessageID == m.ReplyTo {
			id, c = e.Key, v
			return false
		}
		return true
	}); err != nil {
		return "", c, "", err
	}
	now := g.now()
	if id == "" {
		said, err := telegram.Replied(ctx, g.host, m)
		if err != nil {
			return "", c, err.Error(), nil
		}
		if telegram.IsReport(*said) {
			return "", c, telegram.ReplyToOriginal, nil
		}
		if said.Sender.Self || said.Sender.Manage {
			return "", c, "群主、管理员和我说的话不用举报，直接说就好。", nil
		}
		c = record.New(record.KindReport, group, *said, now)
		c.State, c.StrikeAt = record.Waiting, -1
	}
	if c.Person.ID == m.Sender.ID {
		return "", c, "不能举报自己的消息。请先回复对方的原消息。", nil
	}
	if c.State != record.Waiting {
		return "", c, "", nil
	}
	if !slices.Contains(c.Reporters, m.Sender.ID) {
		// 防止同一条消息的存储无限增长；管理员处理不以举报人数作为处罚依据。
		if len(c.Reporters) >= 100 || !g.reportSlot("report|"+group.PersonKey(m.Sender.ID), now, 10*time.Minute, 3) {
			return "", c, "", nil
		}
		c.Reporters = append(c.Reporters, m.Sender.ID)
		c.Audit(now, "", "收到举报")
		if id == "" {
			id = record.ID(now)
		}
		if err := record.Cases.Put(ctx, g.host, id, c); err != nil {
			return "", c, "", err
		}
	}
	if len(c.Cards) > 0 {
		return "", c, "", nil
	}
	return id, c, "", nil
}

func (g *Inbox) reportSlot(key string, now time.Time, within time.Duration, maxReports int) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.reportSlotLocked(key, now, within, maxReports)
}

func (g *Inbox) reportSlotLocked(key string, now time.Time, within time.Duration, maxReports int) bool {
	at := slices.DeleteFunc(g.reports[key], func(at time.Time) bool { return now.Sub(at) >= within })
	if len(at) >= maxReports {
		return false
	}
	g.reports[key] = append(at, now)
	return true
}

func (g *Inbox) startReportDelivery(id string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, sending := g.reporting[id]; sending || !g.reportSlotLocked("delivery|"+id, g.now(), 20*time.Second, 1) {
		return false
	}
	g.reporting[id] = struct{}{}
	return true
}
