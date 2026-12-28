package guard

import (
	"context"
	"errors"
	"fmt"
	"hash/maphash"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/rules"
	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

const (
	keepDays  = 90
	keepCases = 2000
	// keepPeople 天没见过的人忘掉，下次当作新人。
	keepPeople = 180
	maxText    = 300
	// repeatFor 里同样的话出现几次算刷屏。
	repeatFor = 10 * time.Minute
)

// Guard 是群管理。
type Guard struct {
	host *plugin.Host
	now  func() time.Time
	// ready 在启动好以后关闭。
	ready chan struct{}
	// models 表示能用模型读图片里的字。
	models bool
	looks  chan struct{}

	mu sync.Mutex
	// policy 把实际处置和规则变更排好顺序；下载和读图不占这个锁。
	policy    sync.RWMutex
	policySeq uint64
	changes   map[string]uint64
	checks    [64]sync.Mutex
	// deciding 让同一条记录不会被两个管理员同时处理。
	deciding  sync.Mutex
	repeats   map[string][]time.Time
	albums    map[string]time.Time
	reports   map[string][]time.Time
	reporting map[string]struct{}
	silent    map[string]time.Time
	blind     time.Time
}

// New 创建群管理。
func New() *Guard {
	return &Guard{now: time.Now, ready: make(chan struct{}), looks: make(chan struct{}, 2), changes: map[string]uint64{}, repeats: map[string][]time.Time{}, albums: map[string]time.Time{}, reports: map[string][]time.Time{},
		reporting: map[string]struct{}{}, silent: map[string]time.Time{}}
}

// Plugin 是交给 MofuBot 运行的插件。
func (g *Guard) Plugin() *plugin.Plugin {
	return &plugin.Plugin{
		Init: func(_ context.Context, h *plugin.Host, p plugin.InitializeParams) error {
			g.host, g.models = h, slices.Contains(p.Granted, plugin.PermissionModels)
			close(g.ready)
			return nil
		},
		Message:  g.message,
		Member:   g.member,
		Press:    g.press,
		Commands: g.commands(),
		Health:   g.health,
		UI:       []plugin.UIHandler{{ID: "desk", Open: g.open, Act: g.act}},
	}
}

// Watch 处理到时间没有点按钮的新人，并清理旧记录，直到 ctx 结束。
func (g *Guard) Watch(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-g.ready:
	}
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	var tidied time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		g.expire(ctx)
		if now := g.now(); now.Sub(tidied) > time.Hour {
			tidied = now
			g.tidy(ctx)
		}
	}
}

func warn(what string, err error) {
	if err != nil && !errors.Is(err, context.Canceled) {
		log.Printf("%s：%v", what, err)
	}
}

func (g *Guard) message(ctx context.Context, p plugin.MessageParams) (plugin.MessageResult, error) {
	m := p.Message
	if m.Direct || m.GroupID == "" || m.Sender.ID == "" || m.Sender.Self || m.Sender.Automated || m.Sender.Manage {
		return plugin.MessageResult{}, nil
	}
	if ok, err := g.moderationRoom(ctx, m.Room, m.GroupID); err != nil || !ok {
		return plugin.MessageResult{}, err
	}
	group := Group{m.Room.SiteID, m.GroupID}
	g.policy.RLock()
	defer g.policy.RUnlock()
	set, own, err := g.Settings(ctx, group)
	if err != nil || set.Off {
		return plugin.MessageResult{}, err
	}
	now := g.now()
	who, err := g.meet(ctx, group, m)
	if err != nil {
		return plugin.MessageResult{}, err
	}
	if who.Trusted || who.old(set, now) {
		return plugin.MessageResult{}, nil
	}
	version := g.policyVersion(group, own)
	// 相册的说明只写在一张上，那张删了，其他几张也不留。
	if set.Enforce && m.Album != "" && g.gone(albumKey(m, version), now) {
		err := g.host.ChatModerate(ctx, plugin.ChatModerateParams{Room: m.Room, Action: plugin.ModerateDelete, MessageIDs: []string{m.ID}})
		return plugin.MessageResult{Handled: err == nil}, err
	}
	in := input(m)
	in.New = who.fresh(set, now)
	in.Repeats = g.repeated(group, m, now)
	v := rules.Check(set.rules(), in)
	if v.Ad {
		return plugin.MessageResult{Handled: g.punish(ctx, set, group, m, v, version)}, nil
	}
	if ref := picture(m); ref != "" {
		err := g.host.Background(ctx, func(ctx context.Context) { g.look(ctx, group, m, in, ref, version, set.Enforce) })
		if err == nil {
			return plugin.MessageResult{}, g.fine(ctx, set, group, m, now)
		}
		warn("没有看图片", err)
	}
	if v.Suspect {
		return plugin.MessageResult{}, g.suspect(ctx, group, m, v)
	}
	return plugin.MessageResult{}, g.fine(ctx, set, group, m, now)
}

func input(m plugin.ChatMessage) rules.Message {
	in := rules.Message{Text: m.Text, Name: m.Sender.Name, Quote: m.Quote, Links: m.Links, Forward: m.Forward != nil, Via: m.Via != ""}
	for _, a := range m.Attachments {
		switch a.Kind {
		case plugin.AttachContact:
			in.Card = true
			in.Text += "\n" + a.Name
		case plugin.AttachStory:
			in.Story = true
		case plugin.AttachPoll:
			in.Poll = true
			in.Text += "\n" + a.Name
		case plugin.AttachFile:
			in.Text += "\n" + a.Name
		}
	}
	return in
}

// meet 找到这个人的情况。第一次见到时翻一翻聊天记录，免得把早就在的人当作新人。
func (g *Guard) meet(ctx context.Context, group Group, m plugin.ChatMessage) (Person, error) {
	key := group.person(m.Sender.ID)
	who, found, err := people.Get(ctx, g.host, key)
	if err != nil {
		return who, err
	}
	now := g.now()
	if found && who.First != 0 && who.Name == m.Sender.Name && who.Username == m.Sender.Username && now.Unix()-who.Seen < 86400 {
		return who, nil
	}
	first, count := now.Unix(), 0
	if !found {
		if list, err := g.host.ChatMessages(ctx, plugin.ChatMessagesParams{Room: m.Room, Sender: m.Sender.ID, Before: m.ID, Limit: 50}); err == nil && len(list) > 0 {
			first, count = list[0].SentAt, len(list)
		}
	}
	err = people.Update(ctx, g.host, key, func(p *Person) error {
		if p.First == 0 {
			p.First, p.Count = first, count
		}
		p.Name, p.Username, p.Seen = m.Sender.Name, m.Sender.Username, now.Unix()
		who = *p
		return nil
	})
	return who, err
}

// fine 记下说过一句没有问题的话。
func (g *Guard) fine(ctx context.Context, set Settings, group Group, m plugin.ChatMessage, now time.Time) error {
	if m.Edited {
		return nil
	}
	return people.Update(ctx, g.host, group.person(m.Sender.ID), func(p *Person) error {
		p.Seen = now.Unix()
		p.Count = min(p.Count+1, max(set.OldMessages, 3))
		return nil
	})
}

func (g *Guard) repeated(group Group, m plugin.ChatMessage, now time.Time) int {
	text := strings.Join(strings.Fields(rules.Fold(m.Text)), "")
	if text == "" || m.Edited {
		return 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.count(g.repeats, group.person(text), repeatFor, now)
}

// count 记一次，返回这段时间里一共几次。
func (g *Guard) count(in map[string][]time.Time, key string, within time.Duration, now time.Time) int {
	if len(in) > 5000 {
		clear(in)
	}
	list := slices.DeleteFunc(in[key], func(at time.Time) bool { return now.Sub(at) > within })
	in[key] = append(list, now)
	return len(in[key])
}

func (g *Guard) policyVersion(group Group, own bool) uint64 {
	v := g.changes[group.key()]
	if !own {
		v = max(v, g.changes[everywhere])
	}
	return v
}

var checkSeed = maphash.MakeSeed()

func (g *Guard) checkLock(key string) *sync.Mutex {
	return &g.checks[maphash.String(checkSeed, key)%uint64(len(g.checks))]
}

func albumKey(m plugin.ChatMessage, version uint64) string {
	return fmt.Sprintf("%s|%s|%s|%s|%d", m.Room.SiteID, m.Room.RoomID, m.Sender.ID, m.Album, version)
}

func (g *Guard) gone(key string, now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	at, ok := g.albums[key]
	return ok && now.Sub(at) < repeatFor
}

func newCase(kind string, group Group, m plugin.ChatMessage, at time.Time) Case {
	return Case{Group: group, Room: m.Room, RoomName: m.RoomName, At: at.Unix(), Kind: kind, Person: m.Sender, MessageID: m.ID, Text: excerpt(m)}
}

// excerpt 是写进记录里的内容，附件只写有什么。
func excerpt(m plugin.ChatMessage) string {
	parts := []string{strings.TrimSpace(m.Text), strings.TrimSpace(m.Quote)}
	for _, a := range m.Attachments {
		label := map[string]string{plugin.AttachImage: "图片", plugin.AttachVideo: "视频", plugin.AttachAnimation: "动图", plugin.AttachFile: "文件", plugin.AttachContact: "联系人", plugin.AttachPoll: "投票",
			plugin.AttachStory: "动态", plugin.AttachVoice: "语音", plugin.AttachAudio: "音频", plugin.AttachSticker: "贴纸"}[a.Kind]
		parts = append(parts, strings.TrimSpace("［"+label+"］"+a.Name))
	}
	parts = slices.DeleteFunc(parts, func(s string) bool { return s == "" })
	return clip(strings.Join(parts, "\n"), maxText)
}

func clip(s string, most int) string {
	if r := []rune(s); len(r) > most {
		return string(r[:most]) + "…"
	}
	return s
}

func (g *Guard) suspect(ctx context.Context, group Group, m plugin.ChatMessage, v rules.Verdict) error {
	now := g.now()
	c := newCase(KindSuspect, group, m, now)
	c.State, c.Hits = Waiting, v.Hits
	return cases.Put(ctx, g.host, caseID(now), c)
}

// punish 处理一条广告，返回消息是不是已经删掉。
func (g *Guard) punish(ctx context.Context, set Settings, group Group, m plugin.ChatMessage, v rules.Verdict, version uint64) bool {
	// 消息里的身份来自留了一会儿的名单，查名单出错时也会当作普通人。动手前现查一次，查不到就不动手。
	list, err := g.host.ChatPeople(ctx, plugin.ChatPeopleParams{Room: m.Room, ID: m.Sender.ID})
	if err != nil {
		warn("查不到对方是不是管理员，没有处罚", err)
		return false
	}
	if len(list) > 0 && (list[0].Manage || list[0].Self) {
		return false
	}
	now := g.now()
	c := newCase(KindAd, group, m, now)
	c.Hits = v.Hits
	times := 0
	err = people.Update(ctx, g.host, group.person(m.Sender.ID), func(p *Person) error {
		times = p.strike(set, now)
		return nil
	})
	warn("没有记下次数", err)
	if c.Action = Delete; times > 0 {
		c.Action = set.Steps[min(times, len(set.Steps))-1]
	}
	// 以频道的身份说话的不能禁言，也移不出去。
	if channel(m.Sender.ID) && c.Action != Ban {
		c.Action = Delete
	}
	if c.Action == Mute {
		c.Hours = set.MuteHours
	}
	if !set.Enforce {
		c.State = Trial
		warn("没有写进记录", cases.Put(ctx, g.host, caseID(now), c))
		return false
	}
	deleted := g.remove(ctx, &c, m, version)
	problem := c.Note
	if c.Action == Delete {
		g.apply(ctx, &c)
	} else if err := g.overrideCheckLocked(ctx, group, m.Sender.ID, func() error { return g.apply(ctx, &c) }); err != nil {
		c.State, c.Note = Failed, err.Error()
	}
	if !deleted && c.State == Done {
		c.Note = "消息没有删掉：" + problem
	}
	id := caseID(now)
	warn("没有写进记录", cases.Put(ctx, g.host, id, c))
	if c.Action != Delete && c.State == Done && g.tell(ctx, set, id, &c) {
		g.attach(ctx, id, c.Cards)
	}
	return deleted
}

func channel(person string) bool { return strings.Contains(person, ":-") }

// remove 删掉这条消息和同一个相册的其他几张。
func (g *Guard) remove(ctx context.Context, c *Case, m plugin.ChatMessage, version uint64) bool {
	ids := []string{m.ID}
	if m.Album != "" {
		if list, err := g.host.ChatMessages(ctx, plugin.ChatMessagesParams{Room: m.Room, Album: m.Album, Sender: m.Sender.ID}); err == nil {
			for _, v := range list {
				if v.ID != m.ID {
					ids = append(ids, v.ID)
				}
			}
		}
	}
	err := g.host.ChatModerate(ctx, plugin.ChatModerateParams{Room: m.Room, Action: plugin.ModerateDelete, MessageIDs: ids})
	if err != nil {
		c.State, c.Note = Failed, err.Error()
		return false
	}
	if m.Album != "" {
		g.mu.Lock()
		if len(g.albums) > 1000 {
			clear(g.albums)
		}
		g.albums[albumKey(m, version)] = g.now()
		g.mu.Unlock()
	}
	return true
}

// apply 执行 c.Action 里对人的处罚，删消息不在这里。
func (g *Guard) apply(ctx context.Context, c *Case) error {
	in := plugin.ChatModerateParams{Room: c.Room, Person: c.Person.ID}
	switch c.Action {
	case Mute:
		in.Action, in.Seconds = plugin.ModerateMute, int64(c.Hours)*3600
	case Hold:
		in.Action = plugin.ModerateMute
	case Kick:
		in.Action = plugin.ModerateKick
	case Ban:
		in.Action = plugin.ModerateBan
	default:
		if c.State == "" {
			c.State = Done
		}
		return nil
	}
	if err := g.host.ChatModerate(ctx, in); err != nil {
		c.State, c.Note = Failed, err.Error()
		return err
	}
	c.State, c.Note = Done, ""
	return nil
}

func (g *Guard) unsay(ctx context.Context, p Pending) {
	if p.MessageID != "" {
		warn("没有删掉进群提示", g.host.ChatDelete(ctx, plugin.ChatDeleteParams{Room: p.Room, MessageIDs: []string{p.MessageID}}))
	}
}

// tidy 去掉太久以前的记录和很久没见过的人。
func (g *Guard) tidy(ctx context.Context) {
	now := g.now()
	var old []string
	n := 0
	err := each(ctx, g, cases, "", func(e plugin.Entry[Case]) bool {
		if n++; n > keepCases || now.Unix()-e.Value.At > keepDays*86400 {
			old = append(old, e.Key)
		}
		return true
	})
	warn("没有清理旧记录", err)
	for _, key := range old {
		warn("没有清理旧记录", cases.Delete(ctx, g.host, key))
	}
	old = nil
	err = each(ctx, g, people, "", func(e plugin.Entry[Person]) bool {
		if !e.Value.Trusted && now.Unix()-max(e.Value.Seen, e.Value.Joined) > keepPeople*86400 {
			old = append(old, e.Key)
		}
		return true
	})
	warn("没有清理很久没见的人", err)
	for _, key := range old {
		warn("没有清理很久没见的人", people.Delete(ctx, g.host, key))
	}
}

// health 看看机器人在要动手的群里有没有权限，没有时后台会提醒。
func (g *Guard) health(ctx context.Context) []plugin.Health {
	groups, err := g.Groups(ctx)
	if err != nil {
		return nil
	}
	var missing []string
	watching := false
	for _, room := range groups {
		set, _, err := g.Settings(ctx, Group{room.SiteID, room.GroupID})
		if err != nil || set.Off || !set.Enforce || !room.Online || len(missing) >= 5 {
			continue
		}
		watching = true
		list, err := g.host.ChatRooms(ctx, plugin.ChatRoomsParams{Room: &room.RoomRef, Rights: true})
		if err != nil || len(list) == 0 || list[0].Rights == nil {
			continue
		}
		if r := list[0].Rights; !r.Delete || !r.Restrict {
			missing = append(missing, room.Name)
		}
	}
	if !watching {
		return nil
	}
	out := plugin.Health{Name: "管群的权限", OK: len(missing) == 0}
	if !out.OK {
		out.Note = fmt.Sprintf("机器人在这些群里不能删消息或封禁用户，把它设为管理员并打开这两项：%s", strings.Join(missing, "、"))
	}
	return []plugin.Health{out}
}

// Groups 列出能管的群，分话题的只算一个。
func (g *Guard) Groups(ctx context.Context) ([]plugin.ChatRoom, error) {
	list, err := g.host.ChatRooms(ctx, plugin.ChatRoomsParams{})
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	return slices.DeleteFunc(list, func(r plugin.ChatRoom) bool {
		key := Group{r.SiteID, r.GroupID}.key()
		if !supportsModeration(r) || seen[key] {
			return true
		}
		seen[key] = true
		return false
	}), nil
}

func supportsModeration(r plugin.ChatRoom) bool {
	return !r.Direct && r.Moderation && r.Platform == "Telegram"
}
