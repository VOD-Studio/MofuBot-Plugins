package guard

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/plugintest"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/policy"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

func TestNewcomerObservationSurvivesEarlyMessages(t *testing.T) {
	f := start(t, func(s *policy.Settings) {
		s.Check, s.NewLinks, s.NewHours, s.OldDays, s.OldMessages = true, true, 1, 1, 4
	})
	veteran := plugin.ChatPerson{ID: "telegram:60", Name: "老成员"}
	for who, n := range map[plugin.ChatPerson]int{veteran: 4, stranger: 2} {
		for i := range n {
			f.room.Put(plugin.ChatMessage{ID: fmt.Sprintf("old-%s-%d", who.ID, i), Sender: who, SentAt: f.at.Add(-48 * time.Hour).Unix()})
		}
		f.say(who, "大家早", nil)
	}
	if err := f.Member(t.Context(), f.room, plugin.MemberParams{Change: plugin.MemberJoined, Person: veteran, By: veteran}); err != nil {
		t.Fatal(err)
	}
	if len(f.room.Posts()) != 0 || f.say(veteran, ad, nil) {
		t.Fatal("有足够历史活动的回群成员不应重新验证或被当作新人")
	}
	post := f.beginCheck()
	if out := f.pressCheck(post); out.Alert || out.Toast != "好了，可以说话了" {
		t.Fatalf("新人应能亲自完成验证：%+v", out)
	}
	f.say(stranger, "刚才点好了", nil) // Count 到 4，仍在新人观察期。
	link := func(m *plugin.ChatMessage) { m.Links = []string{"https://example.net/chat"} }
	if !f.say(stranger, "这个链接", link) {
		t.Fatal("完成验证或发满消息不应提前跳过观察期")
	}
	f.say(stranger, "第一条正常消息", nil)
	f.say(stranger, "第二条正常消息", nil)
	f.at = f.at.Add(time.Hour)
	if f.say(stranger, "这个链接", link) {
		t.Fatal("到达观察期终点且满足老成员条件后不应继续拦截")
	}
}

func TestWarningStepsAreIndependentAcrossModesAndSites(t *testing.T) {
	other := plugintest.NewRoom(t)
	other.SiteID = "another-site" // 同一房间编号和同一 Telegram 用户也必须隔离。
	f := startHost(t, func(s *policy.Settings) {
		s.Enforce, s.Check, s.Tell = false, true, policy.TellRoom
		s.Steps = [3]string{record.Warn, record.Mute, record.Hold}
	}, func(room *plugintest.Room, ctx context.Context, method string, raw json.RawMessage) (any, error) {
		var in struct{ Room plugin.RoomRef }
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		if in.Room.SiteID == other.SiteID {
			return other.Host(ctx, method, raw)
		}
		return room.Host(ctx, method, raw)
	})
	otherGroup := telegram.Group{SiteID: other.SiteID, GroupID: other.RoomID}
	if err := f.Member(t.Context(), f.room, plugin.MemberParams{Change: plugin.MemberJoined, Person: stranger, By: stranger}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if f.say(stranger, ad, nil) {
			t.Fatal("试运行不能拦广告或执行验证")
		}
		f.at = f.at.Add(time.Hour)
	}
	f.expect()
	if len(f.room.Posts()) != 0 {
		t.Fatal("试运行不私信，不开启验证")
	}
	f.policyAction("own", map[string]any{"group": otherGroup.Key()}, nil)
	form := checkForm()
	form["step1"], form["tell"] = record.Delete, policy.TellNone
	f.policyAction("save", map[string]any{"group": otherGroup.Key()}, form)
	f.policyAction("enforce", map[string]any{"group": otherGroup.Key(), "on": true}, nil)
	f.policyAction("enforce", map[string]any{"on": true}, nil)
	f.say(stranger, ad, nil)
	f.expect("delete 3")
	posts := f.room.Posts()
	if len(posts) != 1 || posts[0].Person != stranger.ID || !strings.Contains(posts[0].Text, "警告") {
		t.Fatalf("正式运行第一次只删消息并私信当事人警告，不应沿用试运行次数：%+v", posts)
	}
	f.at = f.at.Add(time.Hour)
	out, err := f.Message(t.Context(), other, plugin.ChatMessage{ID: "9", Sender: stranger, Text: ad, SentAt: f.at.Unix()})
	if err != nil || !out.Handled || len(other.Actions()) != 1 || other.Actions()[0].Action != plugin.ModerateDelete || len(other.Posts()) != 0 {
		t.Fatalf("另一站的独立规则应从第一次且只删消息开始：%+v %v %v", out, err, other.Actions())
	}
	f.say(stranger, ad, nil)
	f.at = f.at.Add(time.Hour)
	f.say(stranger, ad, nil)
	f.expect("delete 3", "delete 4", "delete 5")
	var reviews, trials int
	for _, e := range f.cases() {
		c := e.Value
		if c.State == record.Waiting {
			reviews++
			if c.Group != (telegram.Group{SiteID: f.room.SiteID, GroupID: f.room.RoomID}) || c.Action != record.Mute || c.Hours != 24 || c.Until != 0 {
				t.Fatalf("24 小时禁言应只有未执行的原群待办：%+v", c)
			}
		}
		if c.State == record.Trial {
			trials++
		}
	}
	posts = f.room.Posts()
	if reviews != 1 || trials != 2 || len(posts) != 3 || posts[1].Person != owner.ID || posts[2].Person != helper.ID {
		t.Fatalf("同群同目标不重复建高危待办，待办不在群内公开：reviews=%d trials=%d posts=%+v", reviews, trials, posts)
	}
}

func TestExpiryNoticeIsPrivateAtMostOnceAndDoesNotUnmute(t *testing.T) {
	f := start(t, func(s *policy.Settings) { s.Steps[0], s.MuteHours, s.Tell = record.Mute, 1, policy.TellNone })
	now := f.at
	f.say(stranger, ad, func(m *plugin.ChatMessage) { m.SentAt = now.Add(-time.Hour).Unix() })
	id := f.cases()[0].Key
	if c := f.cases()[0].Value; c.Until != now.Add(time.Hour).Unix() || c.AppliedAt != now.UnixNano() {
		t.Fatalf("期限应从执行处罚算，而不是原消息时间：%+v", c)
	}
	f.at = f.at.Add(time.Hour - time.Second)
	if err := f.Member(t.Context(), f.room, plugin.MemberParams{Change: "restricted", Person: stranger, By: helper}); err != nil {
		t.Fatal(err)
	}
	f.g.review.Expire(t.Context(), f.at)
	initial := f.room.Posts()
	if len(initial) != 1 || initial[0].Person != stranger.ID || !strings.Contains(initial[0].Text, "/appeal") {
		t.Fatalf("正式禁言应私信当事人如何申诉，但期限未到不能提前发到期通知：%+v", initial)
	}
	f.at = f.at.Add(time.Second)
	f.g.review.Expire(t.Context(), f.at)
	again := New()
	again.now = f.g.now
	if err := again.Plugin().Init(t.Context(), f.g.host, plugin.InitializeParams{}); err != nil {
		t.Fatal(err)
	}
	again.review.Expire(t.Context(), f.at)
	f.expect("delete 1", "mute telegram:50 3600")
	posts := f.room.Posts()
	if len(posts) != 2 || posts[1].Person != stranger.ID || !strings.Contains(posts[1].Text, "期限已到") || strings.Contains(posts[1].Text, "已解禁") {
		t.Fatalf("到期只私信一次，且不能声明解除外部管理员的新处罚：%+v", posts)
	}
	c, found, err := record.Cases.Get(t.Context(), f.g.host, id)
	if err != nil || !found || c.State != record.Expired {
		t.Fatalf("到期状态应持久化：%+v %v", c, err)
	}
}

func TestLegacyPolicyKeepsExistingStrikesWithoutNewOptIns(t *testing.T) {
	f := start(t, nil)
	ctx := t.Context()
	legacy := plugin.Collection[json.RawMessage]{Name: policy.SettingsStore.Name, Scope: plugin.PerPlugin}
	if err := legacy.Put(ctx, f.g.host, policy.SharedKey, json.RawMessage(`{
		"enforce":true,"level":"normal","new_hours":24,"old_days":7,"old_messages":20,
		"steps":["delete","mute","hold"],"mute_hours":24,"forget_days":30,
		"check_minutes":5,"notices":"ads","tell":"none","pictures":0
	}`)); err != nil {
		t.Fatal(err)
	}
	group := telegram.Group{SiteID: f.room.SiteID, GroupID: f.room.RoomID}
	if set, _, err := policy.Read(ctx, f.g.host, group); err != nil || set.GlobalPause || set.Daily || set.Check {
		t.Fatalf("升级旧规则不能突然暂停群或开启私信日报、验证：%+v %v", set, err)
	}
	p := policy.Person{First: f.at.Add(-31 * 24 * time.Hour).Unix(), Strikes: []int64{f.at.Add(-31 * 24 * time.Hour).Unix(), f.at.Add(-2 * time.Hour).Unix()}}
	if err := policy.People.Put(ctx, f.g.host, group.PersonKey(stranger.ID), p); err != nil {
		t.Fatal(err)
	}
	f.say(stranger, ad, nil)
	f.expect("delete 1")
	c := f.cases()[0].Value
	if c.State != record.Waiting || c.Action != record.Mute || c.Hours != 24 {
		t.Fatalf("旧计次应仍累计，但过期一次已失效，24h 建议不能自动执行：%+v", c)
	}
}

func TestWarningUndoLeavesOtherStrikesInSameSecond(t *testing.T) {
	f := start(t, func(s *policy.Settings) { s.Steps = [3]string{record.Warn, record.Warn, record.Warn} })
	for range 6 {
		f.say(stranger, ad, nil) // 第一条和第六条各计一次，时钟停在同一秒。
	}
	var warnings []record.Case
	var first string
	for _, e := range f.cases() {
		if c := e.Value; c.Action == record.Warn {
			warnings = append(warnings, c)
			if c.MessageID == "1" {
				first = e.Key
			}
		}
	}
	if len(warnings) != 2 || first == "" {
		t.Fatalf("同一秒应分别记两次警告：%+v", warnings)
	}
	if _, err := f.g.review.Decide(t.Context(), first, record.Undo, "后台", nil); err != nil {
		t.Fatal(err)
	}
	f.expect("delete 1", "delete 2", "delete 3", "delete 4", "delete 5", "delete 6")
	left := slices.DeleteFunc(warnings, func(c record.Case) bool { return c.MessageID == "1" })[0]
	p, _, err := policy.People.Get(t.Context(), f.g.host, left.PersonKey(stranger.ID))
	if err != nil || !slices.Equal(p.Strikes, []int64{left.StrikeAt}) || len(f.room.Posts()) != 2 {
		t.Fatalf("撤回警告只撤当前计次，不应请求解禁或再次发私信：%+v %v", p, err)
	}
}
