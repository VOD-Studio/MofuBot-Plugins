package guard

import (
	"cmp"
	"context"
	"errors"
	"regexp"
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
		{CommandInfo: info("pardon", "Group admins: reply to a message, or give a @username, to lift a ban or mute", "群管理员用：回复一条消息或写 @用户名，解除禁言和封禁", "グループ管理者用：返信するか @ユーザー名 を書いて、ミュートと BAN を解除"), Run: g.pardon},
	}
}

const adminsOnly = "只有群主和管理员能用这个命令。"

// admin 检查是不是群里的管理员发的。
func admin(s plugin.Scope) string {
	switch m := s.Message; {
	case m == nil || m.Direct || m.GroupID == "":
		return "这个命令要在 Telegram 群里用。"
	case !m.Sender.Manage:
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

// know 记下这个人。他可能在插件看着之前就说过话，封禁以后没有消息可以回复，只能靠用户名找到他。
func (g *Guard) know(ctx context.Context, group Group, said plugin.ChatMessage) {
	_, err := g.meet(ctx, group, said)
	warn("没有记下这个人", err)
}

var errWho = errors.New("回复对方的一条消息再发这个命令，或者写上 @用户名。")

// target 找出说的是谁：先看回复的消息，再看 @用户名 和编号。
func (g *Guard) target(ctx context.Context, m *plugin.ChatMessage, args string) (person plugin.ChatPerson, said *plugin.ChatMessage, rest []string, err error) {
	rest = strings.Fields(args)
	if m.ReplyTo != "" {
		list, err := g.host.ChatMessages(ctx, plugin.ChatMessagesParams{Room: m.Room, IDs: []string{m.ReplyTo}})
		if err != nil {
			return person, nil, rest, err
		}
		if len(list) == 0 {
			return person, nil, rest, errors.New("找不到那条消息，可能已经删掉，或者是我来之前发的。写上 @用户名 再试试。")
		}
		return list[0].Sender, &list[0], rest, nil
	}
	if len(rest) == 0 {
		return person, nil, rest, errWho
	}
	group, word := Group{m.Room.SiteID, m.GroupID}, rest[0]
	rest = rest[1:]
	if handle, ok := strings.CutPrefix(word, "@"); ok && handle != "" {
		err = each(ctx, g, people, group.key()+"|", func(e plugin.Entry[Person]) bool {
			if !strings.EqualFold(e.Value.Username, handle) {
				return true
			}
			person = plugin.ChatPerson{ID: strings.TrimPrefix(e.Key, group.key()+"|"), Name: e.Value.Name, Username: e.Value.Username}
			return false
		})
		if err == nil && person.ID == "" {
			err = errors.New("没见过这个用户名。回复他的一条消息再试试。")
		}
		return person, nil, rest, err
	}
	return person, nil, rest, errWho
}

// order 是管理员亲自下的处罚，试运行时也执行。
func (g *Guard) order(action string) func(context.Context, string, plugin.Scope) (plugin.Result, error) {
	return func(ctx context.Context, args string, s plugin.Scope) (plugin.Result, error) {
		if no := admin(s); no != "" {
			return plugin.Result{Text: no}, nil
		}
		person, said, rest, err := g.target(ctx, s.Message, args)
		if err != nil {
			return plugin.Result{Text: err.Error()}, nil
		}
		if person.Self || person.Manage {
			return plugin.Result{Text: "不能处罚群主、管理员和我自己。"}, nil
		}
		now := g.now()
		group := Group{s.Message.Room.SiteID, s.Message.GroupID}
		c := Case{Group: group, Room: s.Message.Room, RoomName: s.Message.RoomName, At: now.Unix(), Kind: KindManual, Action: action, Person: person, Last: s.Message.Sender.Name}
		if said != nil {
			c.MessageID, c.Text = said.ID, excerpt(*said)
			g.know(ctx, group, *said)
		}
		seconds := int64(0)
		if action == Mute {
			set, _, err := g.Settings(ctx, group)
			if err != nil {
				return plugin.Result{}, err
			}
			seconds = int64(set.MuteHours) * 3600
		}
		if len(rest) > 0 && action != Kick {
			if d, ok := duration(rest[0]); ok {
				seconds, rest = int64(d.Seconds()), rest[1:]
			}
		}
		c.Note = clip(strings.Join(rest, " "), 200)
		note := c.Note
		if err := g.host.ChatModerate(ctx, plugin.ChatModerateParams{Room: c.Room, Action: action, Person: person.ID, Seconds: seconds}); err != nil {
			return plugin.Result{Text: "没有成功：" + err.Error()}, nil
		}
		c.State, c.Note, c.Hours = Done, note, int((seconds+3599)/3600)
		warn("没有写进记录", cases.Put(ctx, g.host, caseID(now), c))
		text := map[string]string{Ban: "封禁", Mute: "禁言", Kick: "移出群"}[action]
		if seconds > 0 {
			text += " " + spoken(time.Duration(seconds)*time.Second)
		}
		return plugin.Result{Text: "已把 " + cmp.Or(clip(person.Name, 40), person.ID) + " " + text + "。"}, nil
	}
}

func spoken(d time.Duration) string {
	if d < time.Hour || d%time.Hour != 0 {
		return strconv.Itoa(int(d.Minutes())) + " 分钟"
	}
	return length(int(d.Hours()))
}

func (g *Guard) pardon(ctx context.Context, args string, s plugin.Scope) (plugin.Result, error) {
	if no := admin(s); no != "" {
		return plugin.Result{Text: no}, nil
	}
	person, _, _, err := g.target(ctx, s.Message, args)
	if err != nil {
		return plugin.Result{Text: err.Error()}, nil
	}
	group := Group{s.Message.Room.SiteID, s.Message.GroupID}
	var fails []error
	for _, action := range []string{plugin.ModerateUnban, plugin.ModerateUnmute} {
		if action == plugin.ModerateUnmute && channel(person.ID) {
			continue
		}
		if err := g.host.ChatModerate(ctx, plugin.ChatModerateParams{Room: s.Message.Room, Action: action, Person: person.ID}); err != nil {
			fails = append(fails, err)
		}
	}
	// 被封禁的人不在群里，解除禁言会失败，有一项成功就行。
	if len(fails) == 2 || len(fails) == 1 && channel(person.ID) {
		return plugin.Result{Text: "没有成功：" + fails[0].Error()}, nil
	}
	err = people.Update(ctx, g.host, group.person(person.ID), func(p *Person) error {
		p.Strikes, p.Trial, p.Burst = nil, nil, 0
		p.Name, p.Username = person.Name, person.Username
		if p.First == 0 {
			p.First, p.Seen = g.now().Unix(), g.now().Unix()
		}
		return nil
	})
	if err != nil {
		return plugin.Result{}, err
	}
	now := g.now().Unix()
	err = each(ctx, g, cases, "", func(e plugin.Entry[Case]) bool {
		c := e.Value
		if now-c.At > 30*86400 {
			return false
		}
		if c.Group == group && c.Person.ID == person.ID && c.State == Done && c.Action != Delete && c.Action != Kick {
			c.State, c.Last = Undone, s.Message.Sender.Name
			warn("没有改记录", cases.Put(ctx, g.host, e.Key, c))
			g.refresh(ctx, e.Key, c)
		}
		return true
	})
	warn("没有改记录", err)
	return plugin.Result{Text: "已经给 " + cmp.Or(clip(person.Name, 40), person.ID) + " 解除禁言和封禁，之前的次数也清掉了。"}, nil
}

func (g *Guard) report(ctx context.Context, _ string, s plugin.Scope) (plugin.Result, error) {
	m := s.Message
	if m == nil || m.Direct || m.GroupID == "" {
		return plugin.Result{Text: "这个命令要在 Telegram 群里用。"}, nil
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
	person, said, _, err := g.target(ctx, m, "")
	if err != nil {
		return plugin.Result{Text: err.Error()}, nil
	}
	if person.Self || person.Manage {
		return plugin.Result{Text: "群主、管理员和我说的话不用举报，直接说就好。"}, nil
	}
	now := g.now()
	const thanks = "已经告诉管理员，谢谢。"
	g.mu.Lock()
	often := g.count(g.reports, group.person(m.Sender.ID), 10*time.Minute, now) > 3
	key := group.person(said.ID)
	_, again := g.reported[key]
	if !often && !again {
		if len(g.reported) > 1000 {
			clear(g.reported)
		}
		g.reported[key] = now
	}
	g.mu.Unlock()
	if again {
		return plugin.Result{Text: thanks}, nil
	}
	if often {
		return plugin.Result{Text: "举报太多了，过一会儿再来。"}, nil
	}
	g.know(ctx, group, *said)
	c := newCase(KindReport, group, *said, now)
	c.State, c.By = Waiting, m.Sender.Name
	id := caseID(now)
	if err := cases.Put(ctx, g.host, id, c); err != nil {
		return plugin.Result{}, err
	}
	// 举报要有人看到，设成不通知时也发。私信到不了就发在群里。
	set.Tell = TellAdmins
	if g.tell(ctx, set, id, &c) || g.post(ctx, id, &c) {
		g.attach(ctx, id, c.Cards)
	}
	return plugin.Result{Text: thanks}, nil
}
