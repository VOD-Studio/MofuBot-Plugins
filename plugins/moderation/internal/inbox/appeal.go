package inbox

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/present"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/storage"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

const maxAppeal = 600

// Appeal 在私聊中列出本人的处罚，或提交一次申诉。
func (g *Inbox) Appeal(ctx context.Context, args string, s plugin.Scope) (plugin.Result, error) {
	l := present.Language(s.Lang)
	m := s.Message
	if m == nil || !m.Direct || m.Room.SiteID != s.SiteID || m.Room.RoomID != s.RoomID {
		return plugin.Result{Text: l.Say("请私聊这个机器人使用 /appeal，不要在群里发送申诉内容。", "Use /appeal in a private chat with this bot. Don't post your appeal in the group.", "このボットとの個別チャットで /appeal を使ってください。グループには申立ての内容を書かないでください。")}, nil
	}
	account, ok := telegram.DirectAccount(m.Room, m.Sender)
	if !ok {
		return plugin.Result{Text: appealUnavailable(l)}, nil
	}
	args = strings.TrimSpace(args)
	if args == "" {
		var rows []string
		err := storage.Each(ctx, g.host, record.Cases, "", func(e plugin.Entry[record.Case]) bool {
			if e.Value.BelongsToAppealer(m.Room, account, m.Sender.ID) {
				rows = append(rows, l.AppealLine(e.Key, e.Value))
			}
			return len(rows) < 10
		})
		if err != nil {
			return plugin.Result{}, err
		}
		if len(rows) == 0 {
			return plugin.Result{Text: appealUnavailable(l)}, nil
		}
		return plugin.Result{Text: strings.Join(rows, "\n") + "\n\n" + appealHelp(l)}, nil
	}
	cut := strings.IndexFunc(args, unicode.IsSpace)
	if cut < 0 {
		return plugin.Result{Text: appealHelp(l)}, nil
	}
	id, body := args[:cut], strings.TrimSpace(args[cut:])
	if body == "" || utf8.RuneCountInString(body) > maxAppeal {
		return plugin.Result{Text: appealHelp(l)}, nil
	}
	var saved record.Case
	err := func() error {
		g.deciding.Lock()
		defer g.deciding.Unlock()
		return record.Cases.Update(ctx, g.host, id, func(c *record.Case) error {
			// 被踢或封禁后可能已查不到群成员，用当前私聊的身份和原处罚记录核对。
			if !c.BelongsToAppealer(m.Room, account, m.Sender.ID) {
				return record.ErrGone
			}
			saved = *c
			if c.AppealState != "" {
				return record.ErrHandled
			}
			now := g.now()
			c.Appeal, c.AppealAt, c.AppealState = body, now.Unix(), record.AppealPending
			c.Audit(now, m.Sender.ID, "提交申诉")
			saved = *c
			return nil
		})
	}()
	switch {
	case errors.Is(err, record.ErrGone):
		return plugin.Result{Text: appealUnavailable(l)}, nil
	case errors.Is(err, record.ErrHandled):
		return plugin.Result{Text: l.AppealLine(id, saved)}, nil
	case err != nil:
		return plugin.Result{}, err
	}
	text := l.Say("申诉已交给本群管理员。", "Your appeal is awaiting the group's admins.", "申立てをグループの管理者に提出しました。") + "\n" + l.AppealLine(id, saved)
	if len("a:"+id) <= plugin.MaxButtonData {
		_, err := g.host.ChatSend(ctx, plugin.ChatSendParams{
			Room: m.Room, Text: text,
			Buttons: [][]plugin.ChatButton{{{Text: l.Say("查看申诉状态", "Check appeal status", "申立ての状態を確認"), Data: "a:" + id}}},
		})
		if err == nil {
			return plugin.Result{}, nil
		}
	}
	return plugin.Result{Text: text}, nil
}

// AppealPress 仅向原申诉人展示当前进度。
func (g *Inbox) AppealPress(ctx context.Context, p plugin.PressParams, id string) (plugin.PressResult, error) {
	l := present.Language(p.Scope.Lang)
	account, ok := telegram.DirectAccount(p.Room, p.Person)
	if !ok || id == "" {
		return plugin.PressResult{Toast: appealUnavailable(l)}, nil
	}
	c, found, err := record.Cases.Get(ctx, g.host, id)
	if err != nil {
		return plugin.PressResult{}, err
	}
	if !found || !c.BelongsToAppealer(p.Room, account, p.Person.ID) || c.AppealState == "" {
		return plugin.PressResult{Toast: appealUnavailable(l)}, nil
	}
	return plugin.PressResult{Toast: l.AppealStatus(c.AppealState), Alert: true}, nil
}

func appealHelp(l present.Language) string {
	return l.Say("格式：/appeal 记录编号 申诉理由（最多 600 字）", "Use /appeal CASE_ID REASON (up to 600 characters).", "形式：/appeal 記録番号 理由（600 文字以内）")
}

func appealUnavailable(l present.Language) string {
	return l.Say("没有找到你可申诉的处罚记录。", "No eligible moderation case was found for you.", "申立てできる処分の記録は見つかりませんでした。")
}
