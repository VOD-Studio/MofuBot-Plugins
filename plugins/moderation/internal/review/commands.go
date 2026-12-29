package review

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/policy"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/present"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/storage"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

// Commands 将受理、管理面板和管理员处置命令注册给宿主。
func (g *Desk) Commands() []plugin.Command {
	info := func(name, en, zh, ja string) plugin.CommandInfo {
		return plugin.CommandInfo{Name: name, Description: en, Locales: map[string]string{"zh": zh, "ja": ja}}
	}
	return []plugin.Command{
		{CommandInfo: info("report", "Reply to a message to report it to the group admins", "回复一条消息，向管理员举报", "メッセージに返信して管理者に通報"), Run: g.inbox.Report},
		{CommandInfo: info("moderation", "Open group moderation (group admins only)", "打开群管理面板（仅群管理员）", "グループ管理を開く（管理者のみ）"), Run: g.inbox.Panel},
		{CommandInfo: info("appeal", "Appeal a moderation action in a private chat with the bot", "私聊机器人申诉群处罚", "ボットとの個別チャットで処分に異議を申し立てる"), Run: g.inbox.Appeal},
		{CommandInfo: info("ban", "Group admins: reply to request a ban, e.g. /ban or /ban 7d; confirmation required", "群管理员用：回复一条消息发起封禁，例如 /ban 或 /ban 7d；须二次确认", "グループ管理者用：返信した相手の BAN を申請。例 /ban、/ban 7d。確認が必要"), Run: g.order(record.Ban)},
		{CommandInfo: info("mute", "Group admins: reply to mute, e.g. /mute 2h; 24 hours or longer requires confirmation", "群管理员用：回复一条消息禁言，例如 /mute 2h；至少 24 小时须二次确认", "グループ管理者用：返信した相手をミュート。例 /mute 2h。24 時間以上は確認が必要"), Run: g.order(record.Mute)},
		{CommandInfo: info("kick", "Group admins: reply to request removal (confirmation required); the member may rejoin", "群管理员用：回复一条消息发起移出，须二次确认；对方仍可重新加入", "グループ管理者用：返信した相手の退出を申請。確認が必要。相手は再参加可能"), Run: g.order(record.Kick)},
		{CommandInfo: info("pardon", "Group admins: reply, use @username, or use the Telegram ID to lift a recorded ban or mute", "群管理员用：回复一条消息、写 @用户名或 Telegram 编号来解除本群记录中的封禁或禁言", "グループ管理者用：返信、@ユーザー名、または Telegram ID で記録済みのミュートと BAN を解除"), Run: g.pardon},
	}
}

type manualOrder struct {
	message plugin.ChatMessage
	words   []string
	c       record.Case
	seconds int64
}

// order 是管理员亲自下的处罚，试运行时也执行。
func (g *Desk) order(action string) func(context.Context, string, plugin.Scope) (plugin.Result, error) {
	return func(ctx context.Context, args string, s plugin.Scope) (plugin.Result, error) {
		if no := telegram.CommandDenial(ctx, g.host, s); no != "" {
			return plugin.Result{Text: no}, nil
		}
		m := s.Message
		group := telegram.Group{SiteID: m.Room.SiteID, GroupID: m.GroupID}
		seconds := int64(0)
		if action == record.Mute {
			set, _, err := policy.Read(ctx, g.host, group)
			if err != nil {
				return plugin.Result{}, err
			}
			seconds = int64(set.MuteHours) * 3600
		}
		words := strings.Fields(args)
		person, said, rest, err := telegram.Target(ctx, g.host, m, words, policy.EachUsername)
		if err != nil {
			return plugin.Result{Text: err.Error()}, nil
		}
		if said != nil && telegram.IsReport(*said) {
			return plugin.Result{Text: telegram.ReplyToOriginal}, nil
		}
		if len(rest) > 0 {
			word, used := rest[0], 1
			if len(rest) > 1 && (rest[1] == "分钟" || rest[1] == "小时" || rest[1] == "天") {
				word, used = word+rest[1], 2
			}
			d, ok := telegram.Duration(word)
			if action == record.Kick || !ok || d > time.Duration(telegram.MaxSeconds)*time.Second {
				return plugin.Result{Text: "处罚时长无效，没有执行。禁言或封禁可填写 1m 至 365d；移出群不接受时长。"}, nil
			}
			seconds, rest = int64(d/time.Second), rest[used:]
		}
		if telegram.IsChannel(person.ID) && (action != record.Ban || seconds != 0) {
			return plugin.Result{Text: "频道身份只支持无期限封禁，没有执行。"}, nil
		}
		c := record.Case{
			Group: group, Room: m.Room, RoomName: m.RoomName, Kind: record.KindManual, Action: action, RequestID: m.ID,
			Person: person, Last: m.Sender.Name, ActorID: m.Sender.ID, StrikeAt: -1, Note: record.Clip(strings.Join(rest, " "), 200),
		}
		if said != nil {
			c.MessageID, c.Text = said.ID, record.Excerpt(*said)
		}
		in := manualOrder{message: *m, words: words, c: c, seconds: seconds}
		g.deciding.Lock()
		if record.HighRisk(action, seconds) {
			err := g.checkManualRequest(ctx, in.c)
			var p plugin.ChatPerson
			if err == nil {
				p, err = telegram.RecheckCommand(ctx, g.host, m, person, words, false)
			}
			if err == nil {
				in.c.Person = p
				err = g.askConfirm(ctx, confirmation{actor: m.Sender.ID, action: action, seconds: seconds, caseBefore: in.c, manual: in})
			}
			g.deciding.Unlock()
			if err != nil {
				return plugin.Result{Text: "没有执行：" + err.Error()}, nil
			}
			return plugin.Result{Text: "请在确认卡片上确认或取消，未确认不会执行。"}, nil
		}
		out, applied, err := g.executeManual(ctx, in, time.Time{})
		g.deciding.Unlock()
		if applied != nil {
			g.tellPenalty(ctx, *applied)
		}
		if err != nil {
			return plugin.Result{Text: "没有成功：" + err.Error()}, nil
		}
		return out, nil
	}
}

func (g *Desk) checkManualRequest(ctx context.Context, c record.Case) error {
	if c.RequestID == "" {
		return nil
	}
	seen := false
	if err := storage.Each(ctx, g.host, record.Cases, "", func(e plugin.Entry[record.Case]) bool {
		v := e.Value
		seen = v.Kind == record.KindManual && v.Group == c.Group && v.Room == c.Room && v.RequestID == c.RequestID
		return !seen
	}); err != nil {
		return err
	}
	if seen {
		return record.ErrHandled
	}
	return nil
}

func (g *Desk) executeManual(ctx context.Context, in manualOrder, expiry time.Time) (plugin.Result, *record.Case, error) {
	c := in.c
	if err := g.checkManualRequest(ctx, c); err != nil {
		return plugin.Result{}, nil, err
	}
	now := g.now()
	id := record.ID(now)
	c.At, c.State, c.Mutation = now.Unix(), record.Waiting, c.Action
	var started bool
	var appliedAt time.Time
	actor := record.AuditActor(c.Last, c.ActorID)
	err := g.withMember(ctx, c.Group, c.Person.ID, true, func() error {
		if c.MessageID != "" {
			m, err := telegram.Replied(ctx, g.host, &in.message)
			if err != nil || m.Sender.ID != c.Person.ID || telegram.IsReport(*m) {
				return fmt.Errorf("%w: 无法再次确认原消息和发送者", plugin.ErrRefused)
			}
		}
		p, err := telegram.RecheckCommand(ctx, g.host, &in.message, c.Person, in.words, false)
		if err != nil {
			return err
		}
		c.Person = p
		if !expiry.IsZero() && !g.now().Before(expiry) {
			return fmt.Errorf("%w: %w", plugin.ErrRefused, errConfirmationExpired)
		}
		c.Audit(g.now(), actor, "指令："+present.Label(c.Action))
		if err := record.Cases.Put(ctx, g.host, id, c); err != nil {
			return fmt.Errorf("%w: %w", plugin.ErrRefused, err)
		}
		started = true
		appliedAt = g.now()
		if !expiry.IsZero() && !appliedAt.Before(expiry) {
			return fmt.Errorf("%w: %w", plugin.ErrRefused, errConfirmationExpired)
		}
		return g.host.ChatModerate(ctx, plugin.ChatModerateParams{Room: c.Room, Action: c.Action, Person: p.ID, Seconds: in.seconds})
	})
	if !started {
		return plugin.Result{}, nil, err
	}
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err != nil {
		c.State, c.Note = record.Failed, record.Clip(err.Error(), 180)
		if denied(err) {
			c.Mutation = ""
		}
		c.Audit(g.now(), actor, "指令处置未确认完成")
		g.warn("没有更新人工处罚记录", record.Cases.Put(finish, g.host, id, c))
		return plugin.Result{}, nil, err
	}
	c.State, c.Mutation = record.Done, ""
	c.SetApplied(appliedAt, in.seconds)
	c.Audit(g.now(), actor, "指令处置完成："+present.Label(c.Action))
	text := present.Label(c.Action)
	if in.seconds > 0 {
		text += " " + present.Duration(time.Duration(in.seconds)*time.Second)
	}
	text = "已把 " + cmp.Or(record.Clip(c.Person.Name, 40), c.Person.ID) + " " + text + "。"
	if err := record.Cases.Put(finish, g.host, id, c); err != nil {
		g.warn("没有写进记录", err)
		text += "处罚已执行，但没能更新记录。"
	} else if c.Action == record.Ban {
		text += "解除封禁可用 /pardon " + c.Person.ID + "。"
	}
	return plugin.Result{Text: text + present.AppealTip}, &c, nil
}
