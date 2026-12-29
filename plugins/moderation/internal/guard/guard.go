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

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/board"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/policy"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/review"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/rules"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/storage"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/summary"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

const (
	keepDays  = 90
	keepCases = 2000
	// keepPeople 天没见过的人忘掉，下次当作新人。
	keepPeople = 180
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
	policy       sync.RWMutex
	policySeq    uint64
	pauseVersion uint64
	changes      map[string]uint64
	checks       [64]sync.Mutex
	review       review.Desk
	repeats      map[string][]time.Time
	albums       map[string]time.Time
	blind        time.Time
}

// New 创建群管理。
func New() *Guard {
	return &Guard{
		now: time.Now, ready: make(chan struct{}), looks: make(chan struct{}, 2),
		changes: map[string]uint64{}, repeats: map[string][]time.Time{},
		albums: map[string]time.Time{},
	}
}

// Plugin 是交给 MofuBot 运行的插件。
func (g *Guard) Plugin() *plugin.Plugin {
	var screens board.Board
	return &plugin.Plugin{
		Init: func(_ context.Context, h *plugin.Host, p plugin.InitializeParams) error {
			g.host, g.models = h, slices.Contains(p.Granted, plugin.PermissionModels)
			g.review.Init(h, g.now, g.withMember, g.policy.RLocker(), warn)
			screens = board.New(h, g.now, g.review.Decide, g.changePolicy)
			close(g.ready)
			return nil
		},
		Message:  g.message,
		Member:   g.member,
		Press:    g.press,
		Commands: g.review.Commands(),
		Health:   g.health,
		UI:       screens.Handlers(),
	}
}

func (g *Guard) press(ctx context.Context, p plugin.PressParams) (plugin.PressResult, error) {
	kind, rest, _ := strings.Cut(p.Data, ":")
	if kind == "j" {
		return g.pass(ctx, p, rest)
	}
	return g.review.Press(ctx, p, kind, rest)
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
	var tidied, expired time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		g.expire(ctx)
		now := g.now()
		if now.Sub(expired) >= time.Minute {
			expired = now
			g.review.Expire(ctx, now)
		}
		if now.Sub(tidied) >= time.Hour {
			tidied = now
			summary.SendDaily(ctx, g.host, g.now(), warn)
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
	if m.Direct || m.GroupID == "" || m.Sender.ID == "" || m.Sender.Self || m.Sender.Automated || m.Sender.Manage || telegram.IsReport(m) {
		return plugin.MessageResult{}, nil
	}
	if ok, err := telegram.ModerationRoom(ctx, g.host, m.Room, m.GroupID); err != nil || !ok {
		return plugin.MessageResult{}, err
	}
	group := telegram.Group{SiteID: m.Room.SiteID, GroupID: m.GroupID}
	g.policy.RLock()
	defer g.policy.RUnlock()
	set, own, err := policy.Read(ctx, g.host, group)
	if err != nil || !set.Automatic() {
		return plugin.MessageResult{}, err
	}
	now := g.now()
	who, err := g.meet(ctx, group, m)
	if err != nil {
		return plugin.MessageResult{}, err
	}
	if who.Trusted || who.Old(set, now) {
		return plugin.MessageResult{}, nil
	}
	version := g.policyVersion(group, own)
	// 相册的说明只写在一张上，那张删了，其他几张也不留。
	if set.Enforce && m.Album != "" && g.gone(albumKey(m, version), now) {
		err := g.host.ChatModerate(ctx, plugin.ChatModerateParams{Room: m.Room, Action: plugin.ModerateDelete, MessageIDs: []string{m.ID}})
		return plugin.MessageResult{Handled: err == nil}, err
	}
	in := input(m)
	in.New = who.Fresh(set, now)
	in.Repeats = g.repeated(group, m, now)
	v := rules.Check(set.Rules(), in)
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
func (g *Guard) meet(ctx context.Context, group telegram.Group, m plugin.ChatMessage) (policy.Person, error) {
	key := group.PersonKey(m.Sender.ID)
	who, found, err := policy.People.Get(ctx, g.host, key)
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
	err = policy.People.Update(ctx, g.host, key, func(p *policy.Person) error {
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
func (g *Guard) fine(ctx context.Context, set policy.Settings, group telegram.Group, m plugin.ChatMessage, now time.Time) error {
	if m.Edited {
		return nil
	}
	return policy.People.Update(ctx, g.host, group.PersonKey(m.Sender.ID), func(p *policy.Person) error {
		p.Seen = now.Unix()
		p.Count = min(p.Count+1, max(set.OldMessages, 3))
		return nil
	})
}

func (g *Guard) repeated(group telegram.Group, m plugin.ChatMessage, now time.Time) int {
	text := strings.Join(strings.Fields(rules.Fold(m.Text)), "")
	if text == "" || m.Edited {
		return 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.count(g.repeats, group.PersonKey(text), repeatFor, now)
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

func (g *Guard) policyVersion(group telegram.Group, own bool) uint64 {
	v := g.changes[group.Key()]
	if !own {
		v = max(v, g.changes[policy.SharedKey])
	}
	return max(v, g.pauseVersion)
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

func (g *Guard) suspect(ctx context.Context, group telegram.Group, m plugin.ChatMessage, v rules.Verdict) error {
	now := g.now()
	c := record.New(record.KindSuspect, group, m, now)
	c.State, c.Hits = record.Waiting, v.Hits
	c.Audit(now, "自动规则", "可疑消息，交由管理员判断")
	return record.Cases.Put(ctx, g.host, record.ID(now), c)
}

// remove 删掉这条消息和同一个相册的其他几张。
func (g *Guard) remove(ctx context.Context, c *record.Case, m plugin.ChatMessage, version uint64) bool {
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
		c.State, c.Note = record.Failed, err.Error()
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

// tidy 去掉太久以前的记录和很久没见过的人。
func (g *Guard) tidy(ctx context.Context) {
	now := g.now()
	var old []string
	n := 0
	err := storage.Each(ctx, g.host, record.Cases, "", func(e plugin.Entry[record.Case]) bool {
		c := e.Value
		if c.State == record.Done && c.Until > 0 || c.AppealState == record.AppealPending {
			return true
		}
		if n++; n > keepCases || now.Unix()-c.At > keepDays*86400 {
			old = append(old, e.Key)
		}
		return true
	})
	warn("没有清理旧记录", err)
	for _, key := range old {
		warn("没有清理旧记录", record.Cases.Delete(ctx, g.host, key))
	}
	old = nil
	err = storage.Each(ctx, g.host, policy.People, "", func(e plugin.Entry[policy.Person]) bool {
		if !e.Value.Trusted && now.Unix()-max(e.Value.Seen, e.Value.Joined) > keepPeople*86400 {
			old = append(old, e.Key)
		}
		return true
	})
	warn("没有清理很久没见的人", err)
	for _, key := range old {
		warn("没有清理很久没见的人", policy.People.Delete(ctx, g.host, key))
	}
}

// health 看看机器人在要动手的群里有没有权限，没有时后台会提醒。
func (g *Guard) health(ctx context.Context) []plugin.Health {
	groups, err := telegram.Groups(ctx, g.host)
	if err != nil {
		return nil
	}
	var missing []string
	watching := false
	for _, room := range groups {
		set, _, err := policy.Read(ctx, g.host, telegram.Group{SiteID: room.SiteID, GroupID: room.GroupID})
		if err != nil || !set.Automatic() || !set.Enforce || !room.Online || len(missing) >= 5 {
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
