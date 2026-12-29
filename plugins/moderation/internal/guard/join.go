package guard

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/policy"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/rules"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/storage"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

const (
	checkGrace       = 15 * time.Minute // 无法解禁时，Telegram 仍会自动结束这次验证禁言。
	legacyCheckGrace = 24 * time.Hour   // 旧版本已经发出的平台期限不随升级缩短。
	checkRelease     = "release"
	checkPassed      = "passed"
	checkDone        = "done"
)

// Pending 是还没有点按钮的新人。
type Pending struct {
	telegram.Group
	Room      plugin.RoomRef    `json:"room"`
	RoomName  string            `json:"room_name,omitempty"`
	Person    plugin.ChatPerson `json:"person"`
	MessageID string            `json:"message_id,omitempty"`
	Until     int64             `json:"until"`
	MuteUntil int64             `json:"mute_until,omitempty"`
	Keep      bool              `json:"keep,omitempty"`
	// 空值是等待点按钮；一旦进入解禁流程，就不再创建超时待办。
	Resolution string `json:"resolution,omitempty"`
}

var pending = plugin.Collection[Pending]{Name: "pending", Scope: plugin.PerPlugin}

func (g *Guard) unsay(ctx context.Context, p Pending) {
	if p.MessageID != "" {
		warn("没有删掉进群提示", g.host.ChatDelete(ctx, plugin.ChatDeleteParams{Room: p.Room, MessageIDs: []string{p.MessageID}}))
	}
}

func (g *Guard) member(ctx context.Context, p plugin.MemberParams) error {
	// 宿主在 Telegram 原生成员事件里补上这些身份。群还没有普通消息时，
	// 或只在分话题的聊天室发过消息，ChatRooms 不一定已经列出主群。
	if p.Person.Self || !strings.HasPrefix(p.Person.ID, "telegram:") || !strings.HasPrefix(p.Room.RoomID, "platform:") {
		return nil
	}
	group := telegram.Group{SiteID: p.Room.SiteID, GroupID: p.Room.RoomID} // 进出的是整个群，不是哪个话题
	g.policy.RLock()
	defer g.policy.RUnlock()
	if p.Change == plugin.MemberAnnounced {
		set, _, err := policy.Read(ctx, g.host, group)
		if err != nil || !set.Automatic() {
			return err
		}
		return g.announced(ctx, set, group, p)
	}
	key := group.PersonKey(p.Person.ID)
	lock := g.checkLock(key)
	lock.Lock()
	defer lock.Unlock()
	if p.Change == plugin.MemberJoined {
		set, _, err := policy.Read(ctx, g.host, group)
		if err != nil || !set.Automatic() {
			return err
		}
		return g.joined(ctx, set, group, p)
	}

	if p.By.Self {
		return nil
	}
	action, detail := telegram.ExternalChange(p)
	if p.Change == plugin.MemberLeft || p.Change == plugin.MemberBanned || p.Person.Manage || action != "" {
		// 退群或别的管理员主动处理后，旧按钮不能解除他们之后的限制。
		waiting, found, err := pending.Get(ctx, g.host, key)
		if err == nil && found {
			err = g.finishCheck(ctx, key, waiting)
		}
		if action != "" {
			err = errors.Join(err, g.review.AuditExternal(ctx, group, p, action, detail))
		}
		return err
	}
	return nil
}

func (g *Guard) joined(ctx context.Context, set policy.Settings, group telegram.Group, p plugin.MemberParams) error {
	now := g.now()
	if p.Person.Automated || p.Person.Manage {
		return nil
	}
	var who policy.Person
	err := policy.People.Update(ctx, g.host, group.PersonKey(p.Person.ID), func(v *policy.Person) error {
		// 管理员拉进来的、老成员和放行的人回来时不用再点。先记下原来的样子。
		who = *v
		if v.First == 0 {
			v.First = now.Unix()
		}
		v.Joined, v.Seen, v.Name, v.Username = now.Unix(), now.Unix(), p.Person.Name, p.Person.Username
		v.Observing = !who.Trusted && !who.Old(set, now)
		return nil
	})
	if err != nil {
		return err
	}
	if !set.Verifies() || who.Trusted || who.Old(set, now) {
		return nil
	}
	if p.By.ID != "" && p.By.ID != p.Person.ID && (p.By.Manage || telegram.Manages(ctx, g.host, p.Room, p.By.ID)) {
		return nil
	}
	key := group.PersonKey(p.Person.ID)
	if _, found, err := pending.Get(ctx, g.host, key); found || err != nil {
		return err
	}
	wait := time.Duration(set.CheckMinutes) * time.Minute
	in := Pending{
		Group: group, Room: p.Room, RoomName: p.RoomName, Person: p.Person, Until: now.Add(wait).Unix(), MuteUntil: now.Add(wait + checkGrace).Unix(),
		Keep: set.CheckKeep, Resolution: checkRelease,
	}
	// 先留下恢复记录。只有禁言和按钮都成功，才开始等待验证。
	if err := pending.Put(ctx, g.host, key, in); err != nil {
		return err
	}
	err = g.host.ChatModerate(ctx, plugin.ChatModerateParams{Room: p.Room, Action: plugin.ModerateMute, Person: p.Person.ID, Seconds: int64((wait + checkGrace).Seconds())})
	if errors.Is(err, plugin.ErrRefused) || errors.Is(err, plugin.ErrUnsupported) {
		return errors.Join(err, g.finishCheck(ctx, key, in))
	}
	if err != nil {
		return err
	}
	sent, err := g.host.ChatSend(ctx, plugin.ChatSendParams{
		Room: p.Room, Mentions: []plugin.ChatPerson{p.Person},
		Text:    fmt.Sprintf("<@%s> 欢迎！请在 %d 分钟内点击按钮完成验证，解除临时禁言。超时会交给群管理员确认，不会自动移出或长期禁言。", p.Person.ID, set.CheckMinutes),
		Buttons: [][]plugin.ChatButton{{{Text: "我不是机器人", Data: "j:" + p.Person.ID}}},
	})
	if err == nil {
		in.MessageID, in.Resolution = sent.MessageID, ""
		err = pending.Put(ctx, g.host, key, in)
	}
	if err != nil {
		// 没有地方可点，就不能关着他；解不开时保留恢复记录。
		if in.MessageID != "" {
			return errors.Join(err, g.cancelCheck(ctx, key, in))
		}
		return errors.Join(err, g.releaseCheck(ctx, key, in))
	}
	return nil
}

// pass 处理新人点的按钮。
func (g *Guard) pass(ctx context.Context, p plugin.PressParams, person string) (plugin.PressResult, error) {
	if person != p.Person.ID {
		return plugin.PressResult{Toast: "这是给新来的人点的"}, nil
	}
	group := telegram.Group{SiteID: p.Room.SiteID, GroupID: p.GroupID}
	key := group.PersonKey(person)
	g.policy.RLock()
	defer g.policy.RUnlock()
	lock := g.checkLock(key)
	lock.Lock()
	defer lock.Unlock()
	waiting, found, err := pending.Get(ctx, g.host, key)
	if err != nil {
		return plugin.PressResult{}, err
	}
	expired := plugin.PressResult{Toast: "已经过期了"}
	if !found || waiting.MessageID == "" || waiting.MessageID != p.MessageID || g.now().Unix() >= waiting.Until ||
		(waiting.Resolution != "" && waiting.Resolution != checkPassed) {
		return expired, nil
	}
	set, _, err := policy.Read(ctx, g.host, group)
	if err != nil {
		return plugin.PressResult{}, err
	}
	if !set.Verifies() || set.CheckKeep != waiting.Keep {
		err := g.cancelCheck(ctx, key, waiting)
		return expired, err
	}
	if waiting.Resolution != checkPassed {
		waiting.Resolution = checkPassed // 解禁失败也不能再踢已按时点击的人。
		if err := pending.Put(ctx, g.host, key, waiting); err != nil {
			return plugin.PressResult{}, err
		}
	}
	if err := g.releaseCheck(ctx, key, waiting); err != nil {
		return plugin.PressResult{Toast: "没有解开，会再次尝试；也可以找管理员：" + record.Clip(err.Error(), 100), Alert: true}, nil
	}
	return plugin.PressResult{Toast: "好了，可以说话了"}, nil
}

// withMember 和自动群管使用相同的锁顺序。解封不撤掉新人验证；新的禁言不能由旧按钮解除。
func (g *Guard) withMember(ctx context.Context, group telegram.Group, person string, replaceCheck bool, act func() error) error {
	g.policy.RLock()
	defer g.policy.RUnlock()
	key := group.PersonKey(person)
	lock := g.checkLock(key)
	lock.Lock()
	defer lock.Unlock()
	if replaceCheck {
		return g.overrideCheckHeld(ctx, key, act)
	}
	return act()
}

// overrideCheckHeld 在同一成员锁下关闭旧验证并执行处罚。
func (g *Guard) overrideCheckHeld(ctx context.Context, key string, act func() error) error {
	before, found, err := pending.Get(ctx, g.host, key)
	if err != nil {
		return err
	}
	if !found || before.Resolution == checkDone {
		return act()
	}

	// 先让旧按钮失效；处置成功但之后无法写存储时，旧按钮也不能解开新禁言。
	closed := before
	closed.Resolution = checkDone
	if err := pending.Put(ctx, g.host, key, closed); err != nil {
		return err
	}
	err = act()
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err != nil {
		// 只有明确没执行才恢复。例如封禁成功、宿主清理历史失败时，旧按钮仍须失效。
		if errors.Is(err, plugin.ErrRefused) || errors.Is(err, plugin.ErrUnsupported) {
			return errors.Join(err, pending.Put(finish, g.host, key, before))
		}
		return err
	}
	warn("没有清理被替代的新人验证", g.finishCheck(finish, key, closed))
	return nil
}

func (g *Guard) finishCheck(ctx context.Context, key string, p Pending) error {
	if err := pending.Delete(ctx, g.host, key); err != nil {
		p.Resolution = checkDone // 已处理，不因清理失败再重做平台操作。
		return errors.Join(err, pending.Put(ctx, g.host, key, p))
	}
	g.unsay(ctx, p)
	return nil
}

func (p Pending) muteEnded(now time.Time) bool {
	until := p.MuteUntil
	if until == 0 {
		until = p.Until + int64(legacyCheckGrace/time.Second)
	}
	return now.Unix() >= until
}

func (g *Guard) releaseCheck(ctx context.Context, key string, p Pending) error {
	if !p.muteEnded(g.now()) {
		list, err := g.host.ChatPeople(ctx, plugin.ChatPeopleParams{Room: p.Room, ID: p.Person.ID})
		if err != nil {
			return err
		}
		if len(list) == 1 && list[0].ID == p.Person.ID && !list[0].Manage && !list[0].Self {
			if err := g.host.ChatModerate(ctx, plugin.ChatModerateParams{Room: p.Room, Action: plugin.ModerateUnmute, Person: p.Person.ID}); err != nil {
				return err
			}
		}
	}
	warn("没有清理已解开的新人验证", g.finishCheck(ctx, key, p))
	return nil
}

func (g *Guard) cancelCheck(ctx context.Context, key string, p Pending) error {
	p.Resolution = checkRelease
	if err := pending.Put(ctx, g.host, key, p); err != nil {
		return err
	}
	return g.releaseCheck(ctx, key, p)
}

// expire 处理过期验证，也重试没有解开的临时禁言。
func (g *Guard) expire(ctx context.Context) {
	now := g.now().Unix()
	active := map[telegram.Group]policy.Settings{}
	err := storage.Each(ctx, g.host, pending, "", func(e plugin.Entry[Pending]) bool {
		p := e.Value
		if p.Resolution == "" && now < p.Until {
			set, ok := active[p.Group]
			if !ok {
				var err error
				set, _, err = policy.Read(ctx, g.host, p.Group)
				if err != nil {
					warn("没有读到新人验证规则", err)
					return ctx.Err() == nil
				}
				active[p.Group] = set
			}
			if set.Verifies() && set.CheckKeep == p.Keep {
				return true
			}
		}
		warn("没有处理完新人验证", g.settleCheck(ctx, e.Key))
		return ctx.Err() == nil
	})
	warn("没有读到等待验证的人", err)
}

func (g *Guard) settleCheck(ctx context.Context, key string) error {
	g.policy.RLock()
	defer g.policy.RUnlock()
	lock := g.checkLock(key)
	lock.Lock()
	defer lock.Unlock()
	p, found, err := pending.Get(ctx, g.host, key)
	if err != nil || !found {
		return err
	}
	now := g.now()
	if p.Resolution == checkDone || p.muteEnded(now) {
		return g.finishCheck(ctx, key, p)
	}
	if p.Resolution != "" {
		return g.releaseCheck(ctx, key, p)
	}
	set, _, err := policy.Read(ctx, g.host, p.Group)
	if err != nil {
		return err
	}
	if !set.Verifies() || set.CheckKeep != p.Keep {
		return g.cancelCheck(ctx, key, p)
	}
	if now.Unix() < p.Until {
		return nil
	}
	who, _, err := policy.People.Get(ctx, g.host, key)
	if err != nil {
		return err
	}
	if who.Trusted {
		return g.cancelCheck(ctx, key, p)
	}
	list, err := g.host.ChatPeople(ctx, plugin.ChatPeopleParams{Room: p.Room, ID: p.Person.ID})
	if err != nil {
		return err
	}
	if len(list) != 1 || list[0].ID != p.Person.ID || list[0].Manage || list[0].Self || p.muteEnded(g.now()) {
		return g.finishCheck(ctx, key, p)
	}
	return g.reviewTimedOutCheck(ctx, key, p, set, now)
}

func (g *Guard) reviewTimedOutCheck(ctx context.Context, key string, p Pending, set policy.Settings, now time.Time) error {
	// 先让旧按钮失效并持久化释放流程。即使解禁要重试，也不会重复生成待办。
	p.Resolution = checkRelease
	if err := pending.Put(ctx, g.host, key, p); err != nil {
		return err
	}
	c := record.Case{
		Group: p.Group, Room: p.Room, RoomName: p.RoomName, At: now.Unix(), Kind: record.KindCheck, Person: p.Person, Action: record.Kick, State: record.Waiting,
		Note: "入群验证超时，建议由管理员确认；尚未执行长期处罚。",
	}
	if p.Keep {
		c.Action = record.Hold
	}
	c.Audit(now, "入群验证", "验证超时 · 建议 "+c.Action+" · 未执行")
	id := record.ID(now)
	already, err := g.waitingReview(ctx, c)
	if err == nil && !already {
		err = record.Cases.Put(ctx, g.host, id, c)
	}
	release := g.releaseCheck(ctx, key, p)
	if err == nil && !already {
		g.review.Notify(ctx, set, id, &c)
	}
	return errors.Join(err, release)
}

// announced 处理群里“某人加入了群组”那条消息，不少广告就写在名字里。
func (g *Guard) announced(ctx context.Context, set policy.Settings, group telegram.Group, p plugin.MemberParams) error {
	ad := rules.AdName(set.Rules(), p.Person.Name)
	if p.MessageID == "" || p.Person.Manage || set.Notices == policy.NoticeKeep || set.Notices == policy.NoticeAds && !ad {
		return nil
	}
	c := record.Case{Group: group, Room: p.Room, RoomName: p.RoomName, At: g.now().Unix(), Kind: record.KindName, Person: p.Person, MessageID: p.MessageID, Action: record.Delete, State: record.Trial}
	if ad {
		c.Hits = []rules.Hit{{Rule: rules.Name, Detail: p.Person.Name, Score: 2}}
	}
	if set.Enforce {
		c.State = record.Done
		if err := g.host.ChatModerate(ctx, plugin.ChatModerateParams{Room: p.Room, Action: plugin.ModerateDelete, MessageIDs: []string{p.MessageID}}); err != nil {
			c.State, c.Note = record.Failed, err.Error()
		}
	}
	if !ad && c.State != record.Failed {
		return nil // 正常的进群提示删掉就好，不用记
	}
	now := g.now()
	c.Audit(now, "自动规则", "进群提示 · "+c.State)
	return record.Cases.Put(ctx, g.host, record.ID(now), c)
}
