package guard

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/rules"
	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

func (g *Guard) member(ctx context.Context, p plugin.MemberParams) error {
	if p.Person.Self || p.Person.ID == "" {
		return nil
	}
	group := Group{p.Room.SiteID, p.Room.RoomID} // 进出的是整个群，不是哪个话题
	set, _, err := g.Settings(ctx, group)
	if err != nil || set.Off {
		return err
	}
	switch p.Change {
	case plugin.MemberJoined:
		return g.joined(ctx, set, group, p)
	case plugin.MemberLeft, plugin.MemberBanned:
		key := group.person(p.Person.ID)
		waiting, found, err := pending.Get(ctx, g.host, key)
		if err != nil || !found {
			return err
		}
		g.unsay(ctx, waiting)
		return pending.Delete(ctx, g.host, key)
	case plugin.MemberAnnounced:
		return g.announced(ctx, set, group, p)
	}
	return nil
}

func (g *Guard) joined(ctx context.Context, set Settings, group Group, p plugin.MemberParams) error {
	now := g.now()
	if p.Person.Automated || p.Person.Manage {
		return nil
	}
	var who Person
	err := people.Update(ctx, g.host, group.person(p.Person.ID), func(v *Person) error {
		// 管理员拉进来的、老成员和放行的人回来时不用再点。先记下原来的样子。
		who = *v
		if v.First == 0 {
			v.First = now.Unix()
		}
		v.Joined, v.Seen, v.Name, v.Username = now.Unix(), now.Unix(), p.Person.Name, p.Person.Username
		return nil
	})
	if err != nil {
		return err
	}
	invited := p.By.ID != "" && p.By.ID != p.Person.ID && (p.By.Manage || g.manages(ctx, p.Room, p.By.ID))
	if !set.Check || !set.Enforce || invited || who.Trusted || who.old(set, now) {
		return nil
	}
	wait := time.Duration(set.CheckMinutes) * time.Minute
	// 多留一天就自动解开：万一插件停了，不会把人一直关着。
	err = g.host.ChatModerate(ctx, plugin.ChatModerateParams{Room: p.Room, Action: plugin.ModerateMute, Person: p.Person.ID, Seconds: int64((wait + 24*time.Hour).Seconds())})
	if err != nil {
		return err
	}
	then := "否则会被移出群"
	if set.CheckKeep {
		then = "否则一直不能说话"
	}
	in := Pending{Group: group, Room: p.Room, RoomName: p.RoomName, Person: p.Person, Until: now.Add(wait).Unix(), Keep: set.CheckKeep}
	sent, err := g.host.ChatSend(ctx, plugin.ChatSendParams{Room: p.Room, Mentions: []plugin.ChatPerson{p.Person},
		Text:    fmt.Sprintf("<@%s> 欢迎！%d 分钟内点一下下面的按钮，就可以说话了，%s。", p.Person.ID, set.CheckMinutes, then),
		Buttons: [][]plugin.ChatButton{{{Text: "我不是机器人", Data: "j:" + p.Person.ID}}}})
	if err == nil {
		in.MessageID = sent.MessageID
		err = pending.Put(ctx, g.host, group.person(p.Person.ID), in)
	}
	if err != nil {
		// 没有地方可点，就不能关着他。
		g.unsay(ctx, in)
		return errors.Join(err, g.host.ChatModerate(ctx, plugin.ChatModerateParams{Room: p.Room, Action: plugin.ModerateUnmute, Person: p.Person.ID}))
	}
	return nil
}

// pass 处理新人点的按钮。
func (g *Guard) pass(ctx context.Context, p plugin.PressParams, person string) (plugin.PressResult, error) {
	if person != p.Person.ID {
		return plugin.PressResult{Toast: "这是给新来的人点的"}, nil
	}
	key := Group{p.Room.SiteID, p.GroupID}.person(person)
	waiting, found, err := pending.Get(ctx, g.host, key)
	if err != nil {
		return plugin.PressResult{}, err
	}
	if !found || waiting.MessageID != p.MessageID {
		return plugin.PressResult{Toast: "已经过期了"}, nil
	}
	if err := g.host.ChatModerate(ctx, plugin.ChatModerateParams{Room: waiting.Room, Action: plugin.ModerateUnmute, Person: person}); err != nil {
		return plugin.PressResult{Toast: "没有解开，请找管理员：" + clip(err.Error(), 100), Alert: true}, nil
	}
	if err := pending.Delete(ctx, g.host, key); err != nil {
		return plugin.PressResult{}, err
	}
	g.unsay(ctx, waiting)
	return plugin.PressResult{Toast: "好了，可以说话了"}, nil
}

// announced 处理群里“某人加入了群组”那条消息，不少广告就写在名字里。
func (g *Guard) announced(ctx context.Context, set Settings, group Group, p plugin.MemberParams) error {
	ad := rules.AdName(set.rules(), p.Person.Name)
	if p.MessageID == "" || p.Person.Manage || set.Notices == NoticeKeep || set.Notices == NoticeAds && !ad {
		return nil
	}
	c := Case{Group: group, Room: p.Room, RoomName: p.RoomName, At: g.now().Unix(), Kind: KindName, Person: p.Person, MessageID: p.MessageID, Action: Delete, State: Trial}
	if ad {
		c.Hits = []rules.Hit{{Rule: rules.Name, Detail: p.Person.Name, Score: 2}}
	}
	if set.Enforce {
		c.State = Done
		if err := g.host.ChatModerate(ctx, plugin.ChatModerateParams{Room: p.Room, Action: plugin.ModerateDelete, MessageIDs: []string{p.MessageID}}); err != nil {
			c.State, c.Note = Failed, err.Error()
		}
	}
	if !ad && c.State != Failed {
		return nil // 正常的进群提示删掉就好，不用记
	}
	return cases.Put(ctx, g.host, caseID(g.now()), c)
}
