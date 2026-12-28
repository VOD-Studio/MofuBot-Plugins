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
		{CommandInfo: info("ban", "Group admins: reply to a message to ban its sender, e.g. /ban or /ban 7d", "群管理员用：回复一条消息封禁对方，例如 /ban 或 /ban 7d", "グループ管理者用：返信した相手を BAN。例 /ban、/ban 7d"), Run: g.order(Ban)},
		{CommandInfo: info("mute", "Group admins: reply to a message to mute its sender, e.g. /mute 2h", "群管理员用：回复一条消息禁言对方，例如 /mute 2h", "グループ管理者用：返信した相手をミュート。例 /mute 2h"), Run: g.order(Mute)},
		{CommandInfo: info("kick", "Group admins: reply to a message to remove its sender, who can rejoin", "群管理员用：回复一条消息把对方移出群，还能再进来", "グループ管理者用：返信した相手を退出させる。再参加は可能"), Run: g.order(Kick)},
		{CommandInfo: info("pardon", "Group admins: reply to a message, enter @username, or use the Telegram ID from a case to lift a ban or mute", "群管理员用：回复一条消息、写 @用户名或处罚记录里的 Telegram 编号，解除禁言和封禁", "グループ管理者用：返信、@ユーザー名、または処分記録の Telegram ID でミュートと BAN を解除"), Run: g.pardon},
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

func (g *Guard) replied(ctx context.Context, m *plugin.ChatMessage) (*plugin.ChatMessage, error) {
	list, err := g.host.ChatMessages(ctx, plugin.ChatMessagesParams{Room: m.Room, IDs: []string{m.ReplyTo}})
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errors.New("找不到那条消息，可能已经删掉，或者是我来之前发的。写上 @用户名 再试试。")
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

// order 是管理员亲自下的处罚，试运行时也执行。
func (g *Guard) order(action string) func(context.Context, string, plugin.Scope) (plugin.Result, error) {
	return func(ctx context.Context, args string, s plugin.Scope) (plugin.Result, error) {
		g.deciding.Lock()
		defer g.deciding.Unlock()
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
		now := g.now()
		c := Case{Group: group, Room: m.Room, RoomName: m.RoomName, At: now.Unix(), Kind: KindManual, Action: action, Person: person, Last: m.Sender.Name}
		if said != nil {
			c.MessageID, c.Text = said.ID, excerpt(*said)
		}
		if len(rest) > 0 && action != Kick {
			if d, ok := duration(rest[0]); ok {
				seconds, rest = int64(d.Seconds()), rest[1:]
			}
		}
		if err := g.overrideCheck(ctx, group, person.ID, func() error {
			p, err := g.recheckCommand(ctx, m, person, words, false)
			if err != nil {
				return err
			}
			c.Person = p
			return g.host.ChatModerate(ctx, plugin.ChatModerateParams{Room: c.Room, Action: action, Person: p.ID, Seconds: seconds})
		}); err != nil {
			return plugin.Result{Text: "没有成功：" + err.Error()}, nil
		}
		c.State, c.Note, c.Hours = Done, clip(strings.Join(rest, " "), 200), int((seconds+3599)/3600)
		text := map[string]string{Ban: "封禁", Mute: "禁言", Kick: "移出群"}[action]
		if seconds > 0 {
			text += " " + spoken(time.Duration(seconds)*time.Second)
		}
		text = "已把 " + cmp.Or(clip(c.Person.Name, 40), c.Person.ID) + " " + text + "。"
		if err := cases.Put(ctx, g.host, caseID(now), c); err != nil {
			warn("没有写进记录", err)
			text += "处罚已执行，但没能写入记录。"
		} else if action == Ban {
			text += "解除封禁可用 /pardon " + person.ID + "。"
		}
		return plugin.Result{Text: text}, nil
	}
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
		if c.Group == group && c.Person.ID == id && c.liftAction() != "" {
			out = append(out, e)
		}
		return true
	})
	return out, err
}

func (g *Guard) pardon(ctx context.Context, args string, s plugin.Scope) (plugin.Result, error) {
	g.deciding.Lock()
	defer g.deciding.Unlock()
	if no := g.admin(ctx, s); no != "" {
		return plugin.Result{Text: no}, nil
	}
	m := s.Message
	group := Group{m.Room.SiteID, m.GroupID}
	words := strings.Fields(args)
	var person plugin.ChatPerson
	var records []plugin.Entry[Case]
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
		person, _, _, err = g.target(ctx, m, words)
		if err != nil {
			if errors.Is(err, errWho) {
				return plugin.Result{Text: "请回复对方的消息，或写上 @用户名、处罚记录中的 Telegram 编号。"}, nil
			}
			return plugin.Result{Text: err.Error()}, nil
		}
		records, err = g.activeCases(ctx, group, person.ID)
		if err != nil {
			return plugin.Result{}, err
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
		if byID && !slices.ContainsFunc(records, func(e plugin.Entry[Case]) bool { return e.Value.liftAction() == op.action }) {
			continue
		}
		run := func() error {
			p, err := g.recheckCommand(ctx, m, person, words, true)
			if err != nil {
				return err
			}
			person = p
			return g.host.ChatModerate(ctx, plugin.ChatModerateParams{Room: m.Room, Action: op.action, Person: p.ID})
		}
		var err error
		if op.action == plugin.ModerateUnmute {
			err = g.overrideCheck(ctx, group, person.ID, run)
		} else {
			err = run()
		}
		if err != nil {
			text += op.label + "失败：" + err.Error() + "。"
			all = false
			continue
		}
		text += op.label + "成功。"
		for _, e := range records {
			if e.Value.liftAction() != op.action {
				continue
			}
			var changed Case
			if err := cases.Update(ctx, g.host, e.Key, func(c *Case) error {
				if c.liftAction() != op.action {
					return errGone
				}
				c.State, c.Last = Undone, m.Sender.Name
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
		p.Strikes, p.Trial, p.Burst = nil, nil, 0
		return nil
	}); err != nil {
		warn("没有清除处罚次数", err)
		text += "没能清除之前的处罚次数。"
	} else {
		text += "之前的次数也清掉了。"
	}
	return plugin.Result{Text: text}, nil
}

func (g *Guard) report(ctx context.Context, _ string, s plugin.Scope) (plugin.Result, error) {
	m := s.Message
	if m == nil || m.Direct || m.GroupID == "" {
		return plugin.Result{Text: telegramGroups}, nil
	}
	ok, err := g.moderationRoom(ctx, m.Room, m.GroupID)
	if err != nil {
		return plugin.Result{}, err
	}
	if !ok {
		return plugin.Result{Text: telegramGroups}, nil
	}
	if m.ReplyTo == "" {
		return plugin.Result{Text: "回复要举报的那条消息，再发 /report。"}, nil
	}
	group := Group{m.Room.SiteID, m.GroupID}
	set, _, err := g.Settings(ctx, group)
	if err != nil {
		return plugin.Result{}, err
	}
	if set.Off {
		return plugin.Result{Text: "这个群没有打开群管理。"}, nil
	}
	key := group.person(m.ReplyTo)
	g.mu.Lock()
	if _, busy := g.reporting[key]; busy {
		g.mu.Unlock()
		return plugin.Result{Text: "正在处理这条举报，请稍后再试。"}, nil
	}
	g.reporting[key] = struct{}{}
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		delete(g.reporting, key)
		g.mu.Unlock()
	}()

	// 去重以已保存的记录为准，通知失败的原记录可以再次发送。
	var id string
	var c Case
	err = each(ctx, g, cases, "", func(e plugin.Entry[Case]) bool {
		if e.Value.Kind == KindReport && e.Value.Group == group && e.Value.MessageID == m.ReplyTo {
			id, c = e.Key, e.Value
			return false
		}
		return true
	})
	if err != nil {
		return plugin.Result{}, err
	}
	const thanks = "已经告诉管理员，谢谢。"
	if len(c.Cards) > 0 {
		return plugin.Result{Text: thanks}, nil
	}
	if id != "" && c.State != Waiting {
		return plugin.Result{Text: "这条举报已经处理过了。"}, nil
	}
	var said *plugin.ChatMessage
	if id == "" {
		said, err = g.replied(ctx, m)
		if err != nil {
			return plugin.Result{Text: err.Error()}, nil
		}
		if said.Sender.Self || said.Sender.Manage {
			return plugin.Result{Text: "群主、管理员和我说的话不用举报，直接说就好。"}, nil
		}
	}
	now := g.now()
	g.mu.Lock()
	often := g.count(g.reports, group.person(m.Sender.ID), 10*time.Minute, now) > 3
	g.mu.Unlock()
	if often {
		return plugin.Result{Text: "举报太多了，过一会儿再来。"}, nil
	}
	if id == "" {
		c = newCase(KindReport, group, *said, now)
		c.State, c.By = Waiting, m.Sender.Name
		id = caseID(now)
		if err := cases.Put(ctx, g.host, id, c); err != nil {
			return plugin.Result{}, err
		}
	}

	// 举报要有人看到，设成不通知时也发。私信到不了就发在群里。
	set.Tell = TellAdmins
	if g.tell(ctx, set, id, &c) || g.post(ctx, id, &c) {
		g.attach(ctx, id, c.Cards)
		return plugin.Result{Text: thanks}, nil
	}
	return plugin.Result{Text: "举报已登记，但没能通知管理员。可以再用 /report 重试。"}, nil
}
