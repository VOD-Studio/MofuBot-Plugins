// Package guard 看着群里的消息和进出，按规则处罚，并记下做过什么。
package guard

import (
	"cmp"
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/rules"
	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

// 处罚的一步。
const (
	Delete = "delete"
	Mute   = "mute"
	// Hold 一直禁言，等管理员决定要不要封禁。封禁会让对方说过的话全部消失，找不回来，所以默认不自动做。
	Hold = "hold"
	Kick = "kick"
	Ban  = "ban"
)

// 其他的设置。
const (
	NoticeAds  = "ads"
	NoticeAll  = "all"
	NoticeKeep = "keep"

	TellAdmins = "admins"
	TellRoom   = "room"
	TellNone   = "none"
)

// Settings 是一个群的规则，零值不能直接用，从 Defaults 开始改。
type Settings struct {
	// Off 表示不看这个群。
	Off bool `json:"off,omitempty"`
	// Enforce 为假时是试运行：只记录，不动手。
	Enforce  bool     `json:"enforce,omitempty"`
	Level    string   `json:"level"`
	Words    []string `json:"words,omitempty"`
	Allow    []string `json:"allow"`
	NewLinks bool     `json:"new_links,omitempty"`
	// NewHours 是进群多久以内算新人。来了 OldDays 天、说过 OldMessages 句的是老成员，不检查，OldDays 为 0 时没有老成员。
	NewHours    int `json:"new_hours"`
	OldDays     int `json:"old_days"`
	OldMessages int `json:"old_messages"`
	// Steps 是第一次、第二次和第三次以后怎么罚，超过 ForgetDays 天的不算。
	Steps      [3]string `json:"steps"`
	MuteHours  int       `json:"mute_hours"`
	ForgetDays int       `json:"forget_days"`
	// Check 让新人先点一下才能发言，CheckMinutes 分钟没点就移出去，CheckKeep 时留着、一直不能说话。
	Check        bool `json:"check,omitempty"`
	CheckMinutes int  `json:"check_minutes"`
	CheckKeep    bool `json:"check_keep,omitempty"`
	// Notices 是怎么处理“某人加入了群组”，Tell 是处罚以后告诉谁。
	Notices string `json:"notices"`
	Tell    string `json:"tell"`
	// Pictures 是每天最多让模型读几张图片，0 表示不读。二维码不用模型，一直会看。
	Pictures int `json:"pictures"`
}

// Defaults 是刚装上的规则，从宽：先试运行，封禁留给人决定。
func Defaults() Settings {
	return Settings{
		Level: rules.Normal, Allow: slices.Clone(rules.Allowed), NewHours: 24, OldDays: 7, OldMessages: 20,
		Steps: [3]string{Delete, Mute, Hold}, MuteHours: 24, ForgetDays: 30, CheckMinutes: 5, Notices: NoticeAds, Tell: TellAdmins, Pictures: 50,
	}
}

func (s Settings) verifies() bool { return !s.Off && s.Enforce && s.Check }

func (s Settings) rules() rules.Config {
	return rules.Config{Level: s.Level, Words: s.Words, Allow: s.Allow, NewLinks: s.NewLinks}
}

// everywhere 是没有自己规则的群用的那一份。
const everywhere = "default"

// Group 指明一个群。分话题的群每个话题是一个聊天室，规则和处罚按群算。
type Group struct {
	SiteID  string `json:"site_id"`
	GroupID string `json:"group_id"`
}

func (g Group) key() string { return g.SiteID + "|" + g.GroupID }

func (g Group) person(id string) string { return g.key() + "|" + id }

// Person 是群里的一个人，用来判断是新人还是老成员。
type Person struct {
	Name     string `json:"name,omitempty"`
	Username string `json:"username,omitempty"`
	// First 是第一次见到，Joined 是进群的时间，不知道时为 0。
	First  int64 `json:"first"`
	Joined int64 `json:"joined,omitempty"`
	// Count 是说过几句没有问题的话，够老成员以后不再增加。
	Count int   `json:"count,omitempty"`
	Seen  int64 `json:"seen"`
	// Trusted 是管理员说过放行的人。
	Trusted bool `json:"trusted,omitempty"`
	// Strikes 是被罚的时间，Trial 是试运行时本来会罚的。
	Strikes []int64 `json:"strikes,omitempty"`
	Trial   []int64 `json:"trial,omitempty"`
	// Burst 是离上次被罚不久，接着又发了几条。
	Burst int `json:"burst,omitempty"`
}

// burstFor 里接着发的几条算同一次，只删消息，免得一口气发三条就直接到最重的一步。发到 burstMost 条才再算一次。
const (
	burstFor  = 2 * time.Minute
	burstMost = 5
)

// strike 记一次，返回这是第几次。跟着上一次一起发的返回 0。
func (p *Person) strike(s Settings, now time.Time) int {
	list := &p.Trial
	if s.Enforce {
		list = &p.Strikes
	}
	*list = recent(*list, s, now)
	p.Count = min(p.Count, 2) // 发过广告的重新当作新人看
	if n := len(*list); n > 0 && now.Sub(time.Unix((*list)[n-1], 0)) < burstFor {
		if p.Burst++; p.Burst < burstMost {
			return 0
		}
	}
	p.Burst = 0
	*list = append(*list, now.Unix())
	return len(*list)
}

// fresh 表示还算新人。早就进群但没怎么说过话的也算，不少广告号会先躺几天。
func (p Person) fresh(s Settings, now time.Time) bool {
	since := cmp.Or(p.Joined, p.First)
	return p.Count < 3 || now.Unix()-since < int64(s.NewHours)*3600
}

func (p Person) old(s Settings, now time.Time) bool {
	return s.OldDays > 0 && p.Count >= s.OldMessages && now.Unix()-p.First >= int64(s.OldDays)*86400
}

func recent(list []int64, s Settings, now time.Time) []int64 {
	return slices.DeleteFunc(slices.Clone(list), func(at int64) bool { return now.Unix()-at > int64(s.ForgetDays)*86400 })
}

// 一条记录是怎么来的。
const (
	KindAd      = "ad"
	KindSuspect = "suspect"
	KindReport  = "report"
	KindManual  = "manual"
	KindName    = "name"
	KindCheck   = "check"
)

// 一条记录现在怎么样。
const (
	// Trial 是试运行，没有动手。
	Trial = "trial"
	// Waiting 等人看。
	Waiting = "waiting"
	Done    = "done"
	Ignored = "ignored"
	Undone  = "undone"
	// Failed 是平台没有让做，原因在 Note 里。
	Failed = "failed"
)

// Case 是一条处罚记录。
type Case struct {
	Group
	Room      plugin.RoomRef    `json:"room"`
	RoomName  string            `json:"room_name,omitempty"`
	At        int64             `json:"at"`
	Kind      string            `json:"kind"`
	State     string            `json:"state"`
	Action    string            `json:"action,omitempty"`
	Hours     int               `json:"hours,omitempty"`
	Person    plugin.ChatPerson `json:"person"`
	MessageID string            `json:"message_id,omitempty"`
	Text      string            `json:"text,omitempty"`
	Hits      []rules.Hit       `json:"hits,omitempty"`
	// By 是谁举报或动手的，Last 是最后处理的人。
	By   string `json:"by,omitempty"`
	Last string `json:"last,omitempty"`
	Note string `json:"note,omitempty"`
	// Cards 是发给管理员的消息，处理以后要一起改掉。
	Cards []Card `json:"cards,omitempty"`
}

// Card 是发给管理员的一条消息。
type Card struct {
	Room      plugin.RoomRef `json:"room"`
	MessageID string         `json:"message_id"`
}

// Pending 是还没有点按钮的新人。
type Pending struct {
	Group
	Room      plugin.RoomRef    `json:"room"`
	RoomName  string            `json:"room_name,omitempty"`
	Person    plugin.ChatPerson `json:"person"`
	MessageID string            `json:"message_id,omitempty"`
	Until     int64             `json:"until"`
	Keep      bool              `json:"keep,omitempty"`
	// 空值是等待点按钮；一旦进入解禁流程，就不能再转成超时处罚。
	Resolution string `json:"resolution,omitempty"`
}

// Reads 是一个群今天让模型读了几张图片。
type Reads struct {
	Day   string `json:"day"`
	Count int    `json:"count"`
}

var (
	settings = plugin.Collection[Settings]{Name: "settings", Scope: plugin.PerPlugin}
	people   = plugin.Collection[Person]{Name: "people", Scope: plugin.PerPlugin}
	cases    = plugin.Collection[Case]{Name: "cases", Scope: plugin.PerPlugin}
	pending  = plugin.Collection[Pending]{Name: "pending", Scope: plugin.PerPlugin}
	reads    = plugin.Collection[Reads]{Name: "reads", Scope: plugin.PerPlugin}
)

// newest 让新的记录排在前面：键按从小到大列出。
const newest = int64(9_999_999_999_999)

func caseID(at time.Time) string {
	return fmt.Sprintf("%013d%04x", newest-at.UnixMilli(), rand.N(1<<16))
}

// Settings 是一个群现在用的规则，own 表示有自己的一份。
func (g *Guard) Settings(ctx context.Context, group Group) (s Settings, own bool, err error) {
	if group.GroupID != "" {
		if s, own, err = settings.Get(ctx, g.host, group.key()); own || err != nil {
			return s, own, err
		}
	}
	s, found, err := settings.Get(ctx, g.host, everywhere)
	if err == nil && !found {
		s = Defaults()
	}
	return s, false, err
}

func settingsKey(group Group) string {
	if group.GroupID == "" {
		return everywhere
	}
	return group.key()
}

// each 逐条列出，f 返回假时停下。
func each[T any](ctx context.Context, g *Guard, c plugin.Collection[T], prefix string, f func(plugin.Entry[T]) bool) error {
	after := ""
	for {
		list, next, err := c.List(ctx, g.host, prefix, after)
		if err != nil {
			return err
		}
		for _, e := range list {
			if !f(e) {
				return nil
			}
		}
		if after = next; after == "" {
			return nil
		}
	}
}
