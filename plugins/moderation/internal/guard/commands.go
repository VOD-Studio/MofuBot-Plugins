package guard

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

func (g *Guard) commands() []plugin.Command {
	info := func(name, en, zh, ja string) plugin.CommandInfo {
		return plugin.CommandInfo{Name: name, Description: en, Locales: map[string]string{"zh": zh, "ja": ja}}
	}
	return []plugin.Command{
		{CommandInfo: info("report", "Reply to a message to report it to the group admins", "回复一条消息，向管理员举报", "メッセージに返信して管理者に通報"), Run: g.report},
		{CommandInfo: info("moderation", "Open group moderation (group admins only)", "打开群管理面板（仅群管理员）", "グループ管理を開く（管理者のみ）"), Run: g.panel},
		{CommandInfo: info("appeal", "Appeal a moderation action in a private chat with the bot", "私聊机器人申诉群处罚", "ボットとの個別チャットで処分に異議を申し立てる"), Run: g.appeal},
		{CommandInfo: info("ban", "Group admins: reply to request a ban, e.g. /ban or /ban 7d; confirmation required", "群管理员用：回复一条消息发起封禁，例如 /ban 或 /ban 7d；须二次确认", "グループ管理者用：返信した相手の BAN を申請。例 /ban、/ban 7d。確認が必要"), Run: g.order(Ban)},
		{CommandInfo: info("mute", "Group admins: reply to mute, e.g. /mute 2h; 24 hours or longer requires confirmation", "群管理员用：回复一条消息禁言，例如 /mute 2h；至少 24 小时须二次确认", "グループ管理者用：返信した相手をミュート。例 /mute 2h。24 時間以上は確認が必要"), Run: g.order(Mute)},
		{CommandInfo: info("kick", "Group admins: reply to request removal (confirmation required); the member may rejoin", "群管理员用：回复一条消息发起移出，须二次确认；对方仍可重新加入", "グループ管理者用：返信した相手の退出を申請。確認が必要。相手は再参加可能"), Run: g.order(Kick)},
		{CommandInfo: info("pardon", "Group admins: reply, use @username, or use the Telegram ID to lift a recorded ban or mute", "群管理员用：回复一条消息、写 @用户名或 Telegram 编号来解除本群记录中的封禁或禁言", "グループ管理者用：返信、@ユーザー名、または Telegram ID で記録済みのミュートと BAN を解除"), Run: g.pardon},
	}
}

const (
	adminsOnly     = "只有群主和管理员能用这个命令。"
	telegramGroups = "这个命令要在支持群管理的 Telegram 群里用。"
)

func (g *Guard) moderationRoom(ctx context.Context, room plugin.RoomRef, group string) (bool, error) {
	rooms, err := g.host.ChatRooms(ctx, plugin.ChatRoomsParams{Room: &room})
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(rooms, func(r plugin.ChatRoom) bool {
		return r.RoomRef == room && r.GroupID == group && supportsModeration(r)
	}), nil
}

// admin 现查发指令的人。SDK 只提供管理员身份，不提供他本人的删消息或封禁权限。
func (g *Guard) admin(ctx context.Context, s plugin.Scope) string {
	m := s.Message
	if m == nil || m.Direct || m.GroupID == "" {
		return telegramGroups
	}
	ok, err := g.moderationRoom(ctx, m.Room, m.GroupID)
	if err != nil || !ok {
		return telegramGroups
	}
	// 匿名管理员以群的身份发言；不把关联频道当成能发指令的管理员。
	if channel(m.Sender.ID) && !m.Sender.Manage || !g.manages(ctx, m.Room, m.Sender.ID) {
		return adminsOnly
	}
	return ""
}

var span = regexp.MustCompile(`^(\d{1,4})(m|h|d|分钟|小时|天)$`)

// duration 认出“2h”“3 天”这样的时长。
func duration(word string) (time.Duration, bool) {
	m := span.FindStringSubmatch(strings.ToLower(word))
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	unit := map[string]time.Duration{"m": time.Minute, "分钟": time.Minute, "h": time.Hour, "小时": time.Hour, "d": 24 * time.Hour, "天": 24 * time.Hour}[m[2]]
	return time.Duration(n) * unit, err == nil && n > 0
}

var errWho = errors.New("回复对方的一条消息再发这个命令，或者写上 @用户名。")

// Telegram 菜单会把机器人用户名附在命令后。只有纯命令免检，不能用它给广告打前缀。
var reportCommand = regexp.MustCompile(`(?i)^(?:/report(?:@[a-z0-9_]{1,29}bot)?|@[a-z0-9_]{1,29}bot\s+/?report)$`)

func isReport(m plugin.ChatMessage) bool {
	return m.Forward == nil && m.Via == "" && m.Quote == "" && m.Album == "" && len(m.Links) == 0 && len(m.Attachments) == 0 &&
		reportCommand.MatchString(strings.TrimSpace(m.Text))
}

const replyToOriginal = "你回复的是举报命令。请直接回复被举报的原消息。"

func (g *Guard) replied(ctx context.Context, m *plugin.ChatMessage) (*plugin.ChatMessage, error) {
	list, err := g.host.ChatMessages(ctx, plugin.ChatMessagesParams{Room: m.Room, IDs: []string{m.ReplyTo}})
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errors.New("找不到那条消息，可能已经删掉，或者是我来之前发的。写上 @用户名 再试试。")
	}
	if len(list) != 1 || list[0].ID != m.ReplyTo || list[0].Room != m.Room || list[0].GroupID != m.GroupID || list[0].Sender.ID == "" {
		return nil, errors.New("无法确认原消息和发言人，没有处理。")
	}
	return &list[0], nil
}

func (g *Guard) currentPerson(ctx context.Context, room plugin.RoomRef, id string) (plugin.ChatPerson, error) {
	if id == "" {
		return plugin.ChatPerson{}, errWho
	}
	list, err := g.host.ChatPeople(ctx, plugin.ChatPeopleParams{Room: room, ID: id})
	if err != nil {
		return plugin.ChatPerson{}, err
	}
	if len(list) == 0 {
		return plugin.ChatPerson{}, nil // 已经不在群里，和查询失败不同。
	}
	if len(list) != 1 || list[0].ID != id {
		return plugin.ChatPerson{}, errors.New("没有确认对方现在的身份。")
	}
	return list[0], nil
}

func touchable(p plugin.ChatPerson) error {
	if p.Self || p.Manage {
		return errors.New("不能处罚群主、管理员和我自己。")
	}
	return nil
}

func (g *Guard) confirmTarget(ctx context.Context, room plugin.RoomRef, saved plugin.ChatPerson, allowLeft bool) (plugin.ChatPerson, error) {
	p, err := g.currentPerson(ctx, room, saved.ID)
	if err != nil {
		return p, err
	}
	if p.ID == "" {
		if allowLeft {
			return saved, nil
		}
		return p, errors.New("对方已经不在群里。")
	}
	// 频道的查询结果只有身份和管理状态。
	p.Name = cmp.Or(p.Name, saved.Name)
	return p, touchable(p)
}

var errHandle = errors.New("没法确认现在谁在用这个用户名。请回复对方的消息；解除历史处罚也可以用记录里的 Telegram 编号。")

// named 用历史成员作为候选，只接受平台实时确认的用户名。
func (g *Guard) named(ctx context.Context, group Group, room plugin.RoomRef, handle string) (plugin.ChatPerson, error) {
	var match plugin.ChatPerson
	var lookupErr error
	prefix := group.key() + "|"
	err := each(ctx, g, people, prefix, func(e plugin.Entry[Person]) bool {
		if !strings.EqualFold(e.Value.Username, handle) {
			return true
		}
		p, err := g.currentPerson(ctx, room, strings.TrimPrefix(e.Key, prefix))
		if err != nil {
			lookupErr = err
			return false
		}
		if p.ID != "" && strings.EqualFold(p.Username, handle) {
			if match.ID != "" {
				lookupErr = errHandle
				return false
			}
			match = p
		}
		return true
	})
	if err = cmp.Or(err, lookupErr); err != nil {
		return plugin.ChatPerson{}, err
	}
	if match.ID == "" {
		return match, errHandle
	}
	return match, touchable(match)
}

// target 从回复中取出稳定身份；没有回复时，查找现在使用该用户名的人。
func (g *Guard) target(ctx context.Context, m *plugin.ChatMessage, args []string) (plugin.ChatPerson, *plugin.ChatMessage, []string, error) {
	if m.ReplyTo != "" {
		said, err := g.replied(ctx, m)
		if err != nil {
			return plugin.ChatPerson{}, nil, args, err
		}
		return said.Sender, said, args, nil
	}
	if len(args) > 0 {
		if handle, ok := strings.CutPrefix(args[0], "@"); ok && handle != "" {
			p, err := g.named(ctx, Group{m.Room.SiteID, m.GroupID}, m.Room, handle)
			return p, nil, args[1:], err
		}
	}
	return plugin.ChatPerson{}, nil, args, errWho
}

// recheckCommand 在请求处置前核对身份。复核失败时平台尚未执行，可保留原来的验证。
func (g *Guard) recheckCommand(ctx context.Context, m *plugin.ChatMessage, p plugin.ChatPerson, words []string, allowLeft bool) (plugin.ChatPerson, error) {
	if !g.manages(ctx, m.Room, m.Sender.ID) {
		return p, fmt.Errorf("%w: %s", plugin.ErrRefused, adminsOnly)
	}
	handle := ""
	if m.ReplyTo == "" && len(words) > 0 {
		if given, ok := strings.CutPrefix(words[0], "@"); ok {
			handle = given
		}
	}
	live, err := g.confirmTarget(ctx, m.Room, p, allowLeft && handle == "")
	if err == nil && handle != "" && !strings.EqualFold(live.Username, handle) {
		err = errHandle
	}
	if err != nil {
		return p, fmt.Errorf("%w: %w", plugin.ErrRefused, err)
	}
	return live, nil
}

type manualOrder struct {
	message plugin.ChatMessage
	words   []string
	c       Case
	seconds int64
}

// order 是管理员亲自下的处罚，试运行时也执行。
func (g *Guard) order(action string) func(context.Context, string, plugin.Scope) (plugin.Result, error) {
	return func(ctx context.Context, args string, s plugin.Scope) (plugin.Result, error) {
		if no := g.admin(ctx, s); no != "" {
			return plugin.Result{Text: no}, nil
		}
		m := s.Message
		group := Group{m.Room.SiteID, m.GroupID}
		seconds := int64(0)
		if action == Mute {
			set, _, err := g.Settings(ctx, group)
			if err != nil {
				return plugin.Result{}, err
			}
			seconds = int64(set.MuteHours) * 3600
		}
		words := strings.Fields(args)
		person, said, rest, err := g.target(ctx, m, words)
		if err != nil {
			return plugin.Result{Text: err.Error()}, nil
		}
		if said != nil && isReport(*said) {
			return plugin.Result{Text: replyToOriginal}, nil
		}
		if len(rest) > 0 {
			word, used := rest[0], 1
			if len(rest) > 1 && (rest[1] == "分钟" || rest[1] == "小时" || rest[1] == "天") {
				word, used = word+rest[1], 2
			}
			d, ok := duration(word)
			if action == Kick || !ok || d > time.Duration(maxSeconds)*time.Second {
				return plugin.Result{Text: "处罚时长无效，没有执行。禁言或封禁可填写 1m 至 365d；移出群不接受时长。"}, nil
			}
			seconds, rest = int64(d/time.Second), rest[used:]
		}
		if channel(person.ID) && (action != Ban || seconds != 0) {
			return plugin.Result{Text: "频道身份只支持无期限封禁，没有执行。"}, nil
		}
		c := Case{Group: group, Room: m.Room, RoomName: m.RoomName, Kind: KindManual, Action: action, RequestID: m.ID,
			Person: person, Last: m.Sender.Name, ActorID: m.Sender.ID, StrikeAt: -1, Note: clip(strings.Join(rest, " "), 200)}
		if said != nil {
			c.MessageID, c.Text = said.ID, excerpt(*said)
		}
		in := manualOrder{message: *m, words: words, c: c, seconds: seconds}
		g.deciding.Lock()
		if highRisk(action, seconds) {
			err := g.checkManualRequest(ctx, in.c)
			var p plugin.ChatPerson
			if err == nil {
				p, err = g.recheckCommand(ctx, m, person, words, false)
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

func (g *Guard) checkManualRequest(ctx context.Context, c Case) error {
	if c.RequestID == "" {
		return nil
	}
	seen := false
	if err := each(ctx, g, cases, "", func(e plugin.Entry[Case]) bool {
		v := e.Value
		seen = v.Kind == KindManual && v.Group == c.Group && v.Room == c.Room && v.RequestID == c.RequestID
		return !seen
	}); err != nil {
		return err
	}
	if seen {
		return errHandled
	}
	return nil
}

func (g *Guard) executeManual(ctx context.Context, in manualOrder, expiry time.Time) (plugin.Result, *Case, error) {
	c := in.c
	if err := g.checkManualRequest(ctx, c); err != nil {
		return plugin.Result{}, nil, err
	}
	now := g.now()
	id := caseID(now)
	c.At, c.State, c.Mutation = now.Unix(), Waiting, c.Action
	var started bool
	var appliedAt time.Time
	actor := auditActor(c.Last, c.ActorID)
	err := g.overrideCheck(ctx, c.Group, c.Person.ID, func() error {
		if c.MessageID != "" {
			m, err := g.replied(ctx, &in.message)
			if err != nil || m.Sender.ID != c.Person.ID || isReport(*m) {
				return fmt.Errorf("%w: 无法再次确认原消息和发送者", plugin.ErrRefused)
			}
		}
		p, err := g.recheckCommand(ctx, &in.message, c.Person, in.words, false)
		if err != nil {
			return err
		}
		c.Person = p
		if !expiry.IsZero() && !g.now().Before(expiry) {
			return fmt.Errorf("%w: %w", plugin.ErrRefused, errConfirmationExpired)
		}
		c.record(g.now(), actor, "指令："+labels[c.Action])
		if err := cases.Put(ctx, g.host, id, c); err != nil {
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
		c.State, c.Note = Failed, clip(err.Error(), 180)
		if denied(err) {
			c.Mutation = ""
		}
		c.record(g.now(), actor, "指令处置未确认完成")
		warn("没有更新人工处罚记录", cases.Put(finish, g.host, id, c))
		return plugin.Result{}, nil, err
	}
	c.State, c.Mutation = Done, ""
	c.setApplied(appliedAt, in.seconds)
	c.record(g.now(), actor, "指令处置完成："+labels[c.Action])
	text := labels[c.Action]
	if in.seconds > 0 {
		text += " " + spoken(time.Duration(in.seconds)*time.Second)
	}
	text = "已把 " + cmp.Or(clip(c.Person.Name, 40), c.Person.ID) + " " + text + "。"
	if err := cases.Put(finish, g.host, id, c); err != nil {
		warn("没有写进记录", err)
		text += "处罚已执行，但没能更新记录。"
	} else if c.Action == Ban {
		text += "解除封禁可用 /pardon " + c.Person.ID + "。"
	}
	return plugin.Result{Text: text + appealTip}, &c, nil
}

func spoken(d time.Duration) string {
	if d < time.Hour || d%time.Hour != 0 {
		return strconv.Itoa(int(d.Minutes())) + " 分钟"
	}
	return length(int(d.Hours()))
}

func (g *Guard) activeCases(ctx context.Context, group Group, id string) (out []plugin.Entry[Case], err error) {
	err = each(ctx, g, cases, "", func(e plugin.Entry[Case]) bool {
		c := e.Value
		if c.Group == group && c.Person.ID == id && g.activeLift(c) != "" {
			out = append(out, e)
		}
		return true
	})
	return out, err
}

func (g *Guard) pardon(ctx context.Context, args string, s plugin.Scope) (plugin.Result, error) {
	g.deciding.Lock()
	var notices []Case
	out, err := g.pardonLocked(ctx, args, s, &notices)
	g.deciding.Unlock()
	for _, c := range notices {
		g.notifyLift(ctx, c)
	}
	return out, err
}

func (g *Guard) pardonLocked(ctx context.Context, args string, s plugin.Scope, notices *[]Case) (plugin.Result, error) {
	if no := g.admin(ctx, s); no != "" {
		return plugin.Result{Text: no}, nil
	}
	m := s.Message
	group := Group{m.Room.SiteID, m.GroupID}
	words := strings.Fields(args)
	var person plugin.ChatPerson
	var records []plugin.Entry[Case]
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
		person, said, _, err = g.target(ctx, m, words)
		if err != nil {
			if errors.Is(err, errWho) {
				return plugin.Result{Text: "请回复对方的消息，或写上 @用户名、处罚记录中的 Telegram 编号。"}, nil
			}
			return plugin.Result{Text: err.Error()}, nil
		}
		if said != nil && isReport(*said) {
			return plugin.Result{Text: replyToOriginal}, nil
		}
		if _, err := g.recheckCommand(ctx, m, person, words, true); err != nil {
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
		if op.action == plugin.ModerateUnmute && channel(person.ID) {
			continue
		}
		var latest Case
		var latestID string
		for _, e := range records {
			if g.activeLift(e.Value) == op.action && (latestID == "" || newerDecision(e.Value, e.Key, latest, latestID)) {
				latest, latestID = e.Value, e.Key
			}
		}
		if latestID == "" {
			continue
		}
		run := func() error {
			p, err := g.recheckCommand(ctx, m, person, words, true)
			if err != nil {
				return err
			}
			person = p
			return g.lift(ctx, latestID, latest, auditActor(m.Sender.Name, m.Sender.ID))
		}
		var err error
		if op.action == plugin.ModerateUnmute {
			err = g.overrideCheck(ctx, group, person.ID, run)
		} else {
			err = g.withPersonCheck(latest, run)
		}
		if err != nil {
			text += op.label + "失败：" + err.Error() + "。"
			all = false
			continue
		}
		text += op.label + "成功。"
		latest.State = Undone
		*notices = append(*notices, latest)
		for _, e := range records {
			if e.Value.liftAction() != op.action {
				continue
			}
			var changed Case
			if err := cases.Update(ctx, g.host, e.Key, func(c *Case) error {
				if c.liftAction() != op.action {
					return errGone
				}
				c.State, c.Last, c.ActorID, c.Mutation = Undone, m.Sender.Name, m.Sender.ID, ""
				c.record(g.now(), auditActor(c.Last, c.ActorID), "指令："+op.label)
				changed = *c
				return nil
			}); err != nil {
				if !errors.Is(err, errGone) {
					warn("没有改记录", err)
					text += "没能更新" + op.label + "的记录。"
					all = false
				}
				continue
			}
			g.refresh(ctx, e.Key, changed)
		}
	}
	text = cmp.Or(clip(person.Name, 40), person.ID) + "：" + text
	if !all {
		return plugin.Result{Text: text}, nil
	}
	if err := people.Update(ctx, g.host, group.person(person.ID), func(p *Person) error {
		dropOld := func(at int64) bool { return !strikeTime(at).After(clearThrough) }
		p.Strikes, p.Trial = slices.DeleteFunc(p.Strikes, dropOld), slices.DeleteFunc(p.Trial, dropOld)
		if len(p.Strikes) == 0 {
			p.Burst = 0
		}
		if len(p.Trial) == 0 {
			p.TrialBurst = 0
		}
		return nil
	}); err != nil {
		warn("没有清除处罚次数", err)
		text += "没能清除之前的处罚次数。"
	} else {
		text += "之前的次数也清掉了。"
	}
	return plugin.Result{Text: text}, nil
}
