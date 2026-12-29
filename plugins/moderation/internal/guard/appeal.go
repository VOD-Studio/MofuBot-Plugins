package guard

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

const (
	appealPending  = "pending"
	appealAccepted = "accepted"
	appealRejected = "rejected"
	acceptAppeal   = "accept_appeal"
	rejectAppeal   = "reject_appeal"
	reviewOnly     = "review_only"
	maxAppeal      = 600
)

// telegramRoomAccount distinguishes different bots at the same site. The SDK's
// room reference contains the host's platform account ID before the chat ID.
func telegramRoomAccount(room plugin.RoomRef) (account, chat string, ok bool) {
	plain, prefixed := strings.CutPrefix(room.RoomID, "platform:")
	account, chat, split := strings.Cut(plain, ":")
	return account, chat, prefixed && split && room.SiteID != "" && account != "" && chat != ""
}

func telegramHuman(p plugin.ChatPerson) (string, bool) {
	id, ok := strings.CutPrefix(p.ID, "telegram:")
	n, err := strconv.ParseInt(id, 10, 64)
	return id, ok && err == nil && n > 0 && strconv.FormatInt(n, 10) == id && !p.Automated && !p.Self
}

func telegramDM(room plugin.RoomRef, p plugin.ChatPerson) (string, bool) {
	account, chat, roomOK := telegramRoomAccount(room)
	id, personOK := telegramHuman(p)
	return account, roomOK && personOK && chat == id
}

func (c Case) appealable() bool {
	if c.Kind == KindExternal || c.Kind == "" || c.GroupID == "" || c.SiteID != c.Room.SiteID {
		return false
	}
	switch c.State {
	case Done, Expired, Undone:
		return c.Action == Delete || c.Action == Mute || c.Action == Hold || c.Action == Kick || c.Action == Ban || c.Action == Warn
	default:
		return false
	}
}

func (c Case) belongsToAppealer(dm plugin.RoomRef, account, person string) bool {
	caseAccount, _, roomOK := telegramRoomAccount(c.Room)
	groupAccount, _, groupOK := telegramRoomAccount(plugin.RoomRef{SiteID: c.SiteID, RoomID: c.GroupID})
	return roomOK && groupOK && c.SiteID == dm.SiteID && account == caseAccount && account == groupAccount && c.Person.ID == person && c.appealable()
}

func (g *Guard) appeal(ctx context.Context, args string, s plugin.Scope) (plugin.Result, error) {
	l := tongue(s.Lang)
	m := s.Message
	if m == nil || !m.Direct || m.Room.SiteID != s.SiteID || m.Room.RoomID != s.RoomID {
		return plugin.Result{Text: l.say("请私聊这个机器人使用 /appeal，不要在群里发送申诉内容。", "Use /appeal in a private chat with this bot. Don't post your appeal in the group.", "このボットとの個別チャットで /appeal を使ってください。グループには申立ての内容を書かないでください。")}, nil
	}
	account, ok := telegramDM(m.Room, m.Sender)
	if !ok {
		return plugin.Result{Text: l.appealUnavailable()}, nil
	}
	args = strings.TrimSpace(args)
	if args == "" {
		var rows []string
		err := each(ctx, g, cases, "", func(e plugin.Entry[Case]) bool {
			if e.Value.belongsToAppealer(m.Room, account, m.Sender.ID) {
				rows = append(rows, l.appealLine(e.Key, e.Value))
			}
			return len(rows) < 10
		})
		if err != nil {
			return plugin.Result{}, err
		}
		if len(rows) == 0 {
			return plugin.Result{Text: l.appealUnavailable()}, nil
		}
		return plugin.Result{Text: strings.Join(rows, "\n") + "\n\n" + l.appealHelp()}, nil
	}
	cut := strings.IndexFunc(args, unicode.IsSpace)
	if cut < 0 {
		return plugin.Result{Text: l.appealHelp()}, nil
	}
	id, body := args[:cut], strings.TrimSpace(args[cut:])
	if body == "" || utf8.RuneCountInString(body) > maxAppeal {
		return plugin.Result{Text: l.appealHelp()}, nil
	}
	var saved Case
	err := func() error {
		g.deciding.Lock()
		defer g.deciding.Unlock()
		return cases.Update(ctx, g.host, id, func(c *Case) error {
			// Telegram may return no group membership for a kicked or banned
			// user. The proof is the live private sender and this exact case.
			if !c.belongsToAppealer(m.Room, account, m.Sender.ID) {
				return errGone
			}
			saved = *c
			if c.AppealState != "" {
				return errHandled
			}
			now := g.now()
			c.Appeal, c.AppealAt, c.AppealState = body, now.Unix(), appealPending
			c.record(now, m.Sender.ID, "提交申诉")
			saved = *c
			return nil
		})
	}()
	switch {
	case errors.Is(err, errGone):
		return plugin.Result{Text: l.appealUnavailable()}, nil
	case errors.Is(err, errHandled):
		return plugin.Result{Text: l.appealLine(id, saved)}, nil
	case err != nil:
		return plugin.Result{}, err
	}
	text := l.say("申诉已交给本群管理员。", "Your appeal is awaiting the group's admins.", "申立てをグループの管理者に提出しました。") + "\n" + l.appealLine(id, saved)
	if len("a:"+id) <= plugin.MaxButtonData {
		_, err := g.host.ChatSend(ctx, plugin.ChatSendParams{
			Room: m.Room, Text: text,
			Buttons: [][]plugin.ChatButton{{{Text: l.say("查看申诉状态", "Check appeal status", "申立ての状態を確認"), Data: "a:" + id}}},
		})
		if err == nil {
			return plugin.Result{}, nil
		}
	}
	return plugin.Result{Text: text}, nil
}

func (g *Guard) appealPress(ctx context.Context, p plugin.PressParams, id string, l tongue) (plugin.PressResult, error) {
	account, ok := telegramDM(p.Room, p.Person)
	if !ok || id == "" {
		return plugin.PressResult{Toast: l.appealUnavailable()}, nil
	}
	c, found, err := cases.Get(ctx, g.host, id)
	if err != nil {
		return plugin.PressResult{}, err
	}
	if !found || !c.belongsToAppealer(p.Room, account, p.Person.ID) || c.AppealState == "" {
		return plugin.PressResult{Toast: l.appealUnavailable()}, nil
	}
	return plugin.PressResult{Toast: l.appealStatus(c.AppealState), Alert: true}, nil
}

func (l tongue) appealHelp() string {
	return l.say("格式：/appeal 记录编号 申诉理由（最多 600 字）", "Use /appeal CASE_ID REASON (up to 600 characters).", "形式：/appeal 記録番号 理由（600 文字以内）")
}

func (l tongue) appealUnavailable() string {
	return l.say("没有找到你可申诉的处罚记录。", "No eligible moderation case was found for you.", "申立てできる処分の記録は見つかりませんでした。")
}

func (l tongue) appealStatus(state string) string {
	switch state {
	case appealPending:
		return l.say("等待复核", "Awaiting review", "審査待ち")
	case appealAccepted:
		return l.say("申诉通过", "Appeal accepted", "申立てを承認")
	case appealRejected:
		return l.say("申诉驳回", "Appeal denied", "申立てを却下")
	default:
		return l.say("可申诉", "Can appeal", "申立て可能")
	}
}

func (l tongue) appealLine(id string, c Case) string {
	return fmt.Sprintf("%s · %s UTC · %s · %s · %s", id, time.Unix(c.At, 0).UTC().Format("2006-01-02 15:04"), clip(c.RoomName, 60), l.action(c, false), l.appealStatus(c.AppealState))
}

// Called by the shared decision path under g.deciding, after scope checks.
func reviewChoice(c Case, action string) (string, error) {
	if action == reviewOnly {
		return "", errHandled
	}
	if action != acceptAppeal && action != rejectAppeal {
		return action, nil
	}
	if !c.appealable() || c.AppealState != appealPending {
		return "", errHandled
	}
	if action == acceptAppeal && c.State == Done && (c.liftAction() != "" || c.Action == Warn) {
		return Undo, nil
	}
	return reviewOnly, nil
}

func (c *Case) finishReview(now time.Time, action, by string) {
	switch action {
	case acceptAppeal:
		c.AppealState, c.Misjudged = appealAccepted, true
	case rejectAppeal:
		c.AppealState = appealRejected
	default:
		return
	}
	c.Reviewer, c.AppealReviewedAt = by, now.Unix()
}
