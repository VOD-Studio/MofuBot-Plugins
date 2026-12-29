package review

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/present"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

const confirmFor = 2 * time.Minute

var errConfirmationExpired = errors.New("确认已失效，请重新发起。")

type confirmation struct {
	actor, action, id string
	source            string
	seconds           int64
	until             time.Time
	card              record.Card
	caseBefore        record.Case
	manual            manualOrder
}

// askConfirm 的调用方持有 deciding；房间与消息编号来自真实发送回执。
func (g *Desk) askConfirm(ctx context.Context, c confirmation) error {
	now := g.now()
	for token, p := range g.confirmations {
		if !now.Before(p.until) {
			delete(g.confirmations, token)
		}
	}
	if len(g.confirmations) >= 512 {
		return fmt.Errorf("待确认的操作太多，请稍后重试")
	}
	if telegram.IsChannel(c.actor) {
		return fmt.Errorf("请关闭匿名发言，再用自己的 Telegram 身份发起操作")
	}
	token := rand.Text()
	target := c.caseBefore.Person
	op := present.Label(c.action)
	switch {
	case c.seconds > 0:
		op += " " + present.Duration(time.Duration(c.seconds)*time.Second)
	case c.action == record.Ban || c.action == record.Hold || c.action == record.Mute:
		op += "（无到期时间）"
	}
	text := fmt.Sprintf("仅发起操作的管理员可以确认。\n群：%s\n对象：%s · %s\n操作：%s\n2 分钟内有效，取消或不确认都不会执行。",
		plugin.EscapeChat(c.caseBefore.RoomName), present.ChatName(target), plugin.EscapeChat(target.ID), op)
	if c.action == record.Ban && !telegram.IsChannel(target.ID) {
		text += "\n封禁也可能删除对方在超级群里的历史消息，解封不能恢复消息。"
	}
	in := plugin.ChatSendParams{
		Room: c.caseBefore.Room, Person: c.actor, Text: text, ChatStyle: quiet,
		Buttons: [][]plugin.ChatButton{{{Text: "确认执行", Data: "q:y:" + token}, {Text: "取消", Data: "q:n:" + token}}},
	}
	sent, err := g.host.ChatSend(ctx, in)
	if err != nil {
		// 群内没有原消息、举报信息或理由，只列出需明确确认的操作和目标。
		in.Person = ""
		sent, err = g.host.ChatSend(ctx, in)
	}
	if err != nil {
		return err
	}
	if sent.Room.SiteID != c.caseBefore.SiteID || sent.Room.RoomID == "" || sent.MessageID == "" {
		return fmt.Errorf("无法确认按钮发到了哪里")
	}
	c.card = record.Card{Room: sent.Room, MessageID: sent.MessageID}
	c.until = g.now().Add(confirmFor)
	if g.confirmations == nil {
		g.confirmations = make(map[string]confirmation)
	}
	for old, p := range g.confirmations {
		if p.actor == c.actor && p.action == c.action && p.id == c.id && p.caseBefore.Group == c.caseBefore.Group && p.caseBefore.Person.ID == target.ID {
			delete(g.confirmations, old)
		}
	}
	g.confirmations[token] = c
	return nil
}

func (g *Desk) confirmPress(ctx context.Context, p plugin.PressParams, data string) (plugin.PressResult, error) {
	choice, token, ok := strings.Cut(data, ":")
	gone := plugin.PressResult{Toast: errConfirmationExpired.Error(), Alert: true}
	if !ok || choice != "y" && choice != "n" {
		return gone, nil
	}
	g.deciding.Lock()
	c, found := g.confirmations[token]
	if !found || c.actor != p.Person.ID || c.card.Room != p.Room || c.card.MessageID != p.MessageID ||
		(c.card.Room == c.caseBefore.Room && p.GroupID != c.caseBefore.GroupID) {
		g.deciding.Unlock()
		return gone, nil
	}
	delete(g.confirmations, token)
	if !g.now().Before(c.until) {
		g.deciding.Unlock()
		return gone, nil
	}
	if choice == "n" {
		g.deciding.Unlock()
		return plugin.PressResult{Toast: "已取消，没有执行。"}, nil
	}
	roomOK, err := telegram.ModerationRoom(ctx, g.host, c.caseBefore.Room, c.caseBefore.GroupID)
	if err != nil || !roomOK {
		g.deciding.Unlock()
		return gone, nil
	}
	if c.id == "" {
		c.manual.c.Last = cmp.Or(p.Person.Name, c.manual.c.Last)
		out, applied, err := g.executeManual(ctx, c.manual, c.until)
		g.deciding.Unlock()
		if applied != nil {
			g.tellPenalty(ctx, *applied)
		}
		if err != nil {
			return plugin.PressResult{Toast: record.Clip(err.Error(), 180), Alert: true}, nil
		}
		return plugin.PressResult{Toast: record.Clip(out.Text, 180)}, nil
	}

	bound := plugin.PressParams{Room: c.caseBefore.Room, GroupID: c.caseBefore.GroupID, Person: p.Person}
	out, effect, err := g.decideLocked(ctx, c.id, c.action, p.Person.Name, c.source, &bound, &c)
	if effect.penalized {
		for other, attempt := range g.confirmations {
			if attempt.id == c.id {
				delete(g.confirmations, other)
			}
		}
	}
	g.deciding.Unlock()
	g.afterDecision(ctx, c.id, out, effect)
	return decisionToast(out, err), nil
}

func (g *Desk) tellPenalty(ctx context.Context, c record.Case) {
	g.noticePerson(ctx, c, present.Status(c)+"。"+present.AppealTip)
}
