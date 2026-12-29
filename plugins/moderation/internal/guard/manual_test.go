package guard

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/plugintest"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/policy"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

// manualRoom 查成员时返回平台现状，不从群的历史消息推断身份。
func manualRoom(t *testing.T, store string, live func(string) (plugin.ChatPerson, error), host func(string, json.RawMessage) error) *fake {
	t.Helper()
	f := &fake{T: t, room: plugintest.NewRoom(t), g: New(), at: time.Now()}
	f.g.now = func() time.Time { return f.at }
	f.room.Managers = []plugin.ChatPerson{owner, helper}
	f.Session = plugintest.Start(t, f.g.Plugin(), plugintest.Options{
		StoreDir: store, Granted: []string{plugin.PermissionChatRead, plugin.PermissionChatSend, plugin.PermissionChatModerate},
		Host: func(ctx context.Context, method string, raw json.RawMessage) (any, error) {
			if host != nil {
				if err := host(method, raw); err != nil {
					return nil, err
				}
			}
			if method == plugin.MethodHostChatPeople && live != nil {
				var p plugin.ChatPeopleParams
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, err
				}
				if p.ID != "" {
					person, err := live(p.ID)
					if person.ID == "" || err != nil {
						return nil, err
					}
					return []plugin.ChatPerson{person}, nil
				}
			}
			return f.room.Host(ctx, method, raw)
		},
	})
	return f
}

func TestManualCommandsOnlyInSupportedGroup(t *testing.T) {
	for name, change := range map[string]func(*plugin.ChatRoom){
		"wrong room":     func(r *plugin.ChatRoom) { r.RoomID += "/another-topic" },
		"wrong group":    func(r *plugin.ChatRoom) { r.GroupID += "-other" },
		"other platform": func(r *plugin.ChatRoom) { r.Platform = "web" },
		"no moderation":  func(r *plugin.ChatRoom) { r.Moderation = false },
	} {
		t.Run(name, func(t *testing.T) {
			room, g := plugintest.NewRoom(t), New()
			reported := plugin.ChatRoom{RoomRef: room.RoomRef, GroupID: room.RoomID, Platform: "Telegram", Moderation: true}
			change(&reported)
			s := plugintest.Start(t, g.Plugin(), plugintest.Options{
				Granted: []string{plugin.PermissionChatRead, plugin.PermissionChatSend, plugin.PermissionChatModerate},
				Host: func(_ context.Context, method string, _ json.RawMessage) (any, error) {
					if method == plugin.MethodHostChatRooms {
						return []plugin.ChatRoom{reported}, nil
					}
					t.Errorf("不支持的群不应收到 %s 请求", method)
					return nil, plugintest.Refused(method)
				},
			})
			for _, cmd := range []string{"report", "ban", "pardon"} {
				out, err := s.Say(t.Context(), room, plugin.ChatMessage{ID: cmd, Sender: owner, ReplyTo: "1"}, cmd, "")
				if err != nil || out.Text != telegram.GroupRequired {
					t.Fatalf("%s 应说明只支持 Telegram 群：%+v %v", cmd, out, err)
				}
			}
			if list, _, err := record.Cases.List(t.Context(), g.host, "", ""); err != nil || len(list) > 0 {
				t.Fatalf("不支持的群不应留记录：%+v %v", list, err)
			}
		})
	}
}

func TestManualCommandsRecheckMembership(t *testing.T) {
	var target, actor atomic.Value
	target.Store(stranger)
	actor.Store(plugin.ChatPerson{ID: owner.ID}) // 消息还认为他是管理员。
	f := manualRoom(t, "", func(id string) (plugin.ChatPerson, error) {
		switch id {
		case owner.ID:
			return actor.Load().(plugin.ChatPerson), nil
		case stranger.ID:
			return target.Load().(plugin.ChatPerson), nil
		}
		return plugin.ChatPerson{}, plugintest.Refused("查不到身份")
	}, nil)
	f.say(stranger, "早", nil)
	for _, command := range []string{"ban", "kick", "mute", "pardon"} {
		if got := f.order(owner, command, "", "1"); got != telegram.AdminsOnly {
			t.Errorf("%s 应拒绝被撤权的管理员：%s", command, got)
		}
	}
	f.expect()
	actor.Store(owner)
	newAdmin := owner
	newAdmin.Manage = false // 消息还不知道他是管理员。
	renamed := stranger
	renamed.Username = "renamed"
	target.Store(renamed)
	if got := f.order(newAdmin, "ban", "@passer", ""); !strings.Contains(got, "回复") {
		t.Fatalf("旧用户名应提示回复对方：%s", got)
	}
	promoted := renamed
	promoted.Manage = true
	target.Store(promoted)
	if got := f.order(newAdmin, "ban", "", "1"); !strings.Contains(got, "不能处罚") {
		t.Fatalf("已经升为管理员的被回复人不能封禁：%s", got)
	}
	if got := f.order(newAdmin, "pardon", "", "1"); !strings.Contains(got, "不能处罚") {
		t.Fatalf("解除命令也不能绕过目标复核：%s", got)
	}
	f.expect()
	target.Store(renamed)
	if got := f.order(newAdmin, "mute", "30m", "1"); !strings.HasPrefix(got, "已把") {
		t.Fatalf("消息里的旧身份不应阻止现在的管理员操作：%s", got)
	}
	f.expect("mute telegram:50 1800")
}

func TestUsernameReuseTargetsOnlyCurrentHolder(t *testing.T) {
	newHolder := plugin.ChatPerson{ID: "telegram:60", Name: "现持有者", Username: stranger.Username}
	f := manualRoom(t, "", func(id string) (plugin.ChatPerson, error) {
		switch id {
		case owner.ID:
			return owner, nil
		case stranger.ID:
			renamed := stranger
			renamed.Username = "renamed"
			return renamed, nil
		case newHolder.ID:
			return newHolder, nil
		}
		return plugin.ChatPerson{}, nil
	}, nil)
	f.say(stranger, "旧消息", nil)
	f.say(newHolder, "新消息", nil)
	if got := f.confirmOrder(owner, "ban", "@passer", ""); !strings.HasPrefix(got, "已把 现持有者 封禁。") {
		t.Fatalf("应按现在的用户名处罚：%s", got)
	}
	f.expect("ban telegram:60 0")
}

func TestReportButtonAndDeskRecheckTarget(t *testing.T) {
	var demoted, promoted, lookupFails atomic.Bool
	f := manualRoom(t, "", func(id string) (plugin.ChatPerson, error) {
		switch id {
		case owner.ID:
			p := owner
			p.Manage = !demoted.Load()
			return p, nil
		case stranger.ID:
			if lookupFails.Load() {
				return plugin.ChatPerson{}, plugintest.Refused("成员查询不可用")
			}
			p := stranger
			p.Manage = promoted.Load()
			return p, nil
		}
		return plugin.ChatPerson{}, nil
	}, nil)
	f.say(stranger, "早", nil)
	f.order(helper, "report", "", "1")
	post := f.room.Posts()[0]
	id := f.cases()[0].Key
	press := func() plugin.PressResult {
		t.Helper()
		return f.pressPost(post, owner, "c:ban:"+id)
	}
	decide := func(audience string) string {
		t.Helper()
		r, err := f.Act(t.Context(), plugin.UIRequest{UI: "desk", Viewer: plugin.Viewer{Audience: audience}, Lang: "zh", Action: "decide", Args: map[string]any{"id": id, "action": record.Ban}})
		if err != nil {
			return err.Error()
		}
		if r.Toast == nil {
			t.Fatal("后台未说明处理结果")
		}
		return r.Toast.Text
	}
	demoted.Store(true)
	if out := press(); !out.Alert || !strings.Contains(out.Toast, "管理员") {
		t.Fatalf("失去权限的人不能点按钮：%+v", out)
	}
	demoted.Store(false)
	lookupFails.Store(true)
	if out := press(); !out.Alert || !strings.Contains(out.Toast, "成员查询不可用") {
		t.Fatalf("目标复核失败不能继续处罚：%+v", out)
	}
	lookupFails.Store(false)
	promoted.Store(true)
	if out := press(); !out.Alert || !strings.Contains(out.Toast, "不能处罚") {
		t.Fatalf("不能删消息或处罚已经成为管理员的人：%+v", out)
	}
	if got := decide(plugin.ForAdmin); !strings.Contains(got, "不能处罚") {
		t.Fatalf("后台也不能处罚现任管理员：%s", got)
	}
	promoted.Store(false)
	if got := decide(plugin.ForUser); !strings.Contains(got, "后台管理员") {
		t.Fatalf("普通网站用户不能操作后台：%s", got)
	}
	f.expect()
	if out := press(); !strings.Contains(out.Toast, "确认卡片") {
		t.Fatalf("解除故障后原按钮应仍可用：%+v", out)
	}
	f.expect()
	q := f.confirmPost()
	if out := f.pressPost(q, owner, q.Buttons[0][0].Data); out.Toast != "已封禁" {
		t.Fatalf("确认后应封禁：%+v", out)
	}
	f.expect("ban telegram:50 0")
}

func TestPardonKeepsFailedActionAvailable(t *testing.T) {
	for _, failed := range []string{plugin.ModerateUnmute, plugin.ModerateUnban} {
		t.Run(failed, func(t *testing.T) {
			var enabled atomic.Bool
			enabled.Store(true)
			f := manualRoom(t, "", nil, func(method string, raw json.RawMessage) error {
				if method == plugin.MethodHostChatModerate && enabled.Load() {
					var p plugin.ChatModerateParams
					if err := json.Unmarshal(raw, &p); err != nil {
						return err
					}
					if p.Action == failed {
						return plugintest.Refused("暂时不能解除")
					}
				}
				return nil
			})
			f.say(stranger, "早", nil)
			f.confirmOrder(owner, "mute", "", "1")
			f.at = f.at.Add(time.Millisecond)
			f.confirmOrder(owner, "ban", "", "1")
			got := f.order(owner, "pardon", stranger.ID, "")
			if !strings.Contains(got, "暂时不能解除") || strings.Contains(got, "次数也清掉了") {
				t.Fatalf("不能谎称全部解除：%s", got)
			}
			did := []string{"mute telegram:50 86400", "ban telegram:50 0"}
			if failed == plugin.ModerateUnmute {
				did = append(did, "unban telegram:50 0")
			}
			for _, e := range f.cases() {
				want := record.Done
				if failed == plugin.ModerateUnmute && e.Value.Action == record.Ban {
					want = record.Undone
				}
				if e.Value.State != want {
					t.Fatalf("%s 应为 %s：%+v", e.Value.Action, want, e.Value)
				}
			}
			f.expect(did...)
			enabled.Store(false)
			if got := f.order(owner, "pardon", stranger.ID, ""); !strings.Contains(got, "次数也清掉了") {
				t.Fatalf("原编号应能重试没解除的处罚：%s", got)
			}
			f.expect("mute telegram:50 86400", "ban telegram:50 0", "unban telegram:50 0", "unmute telegram:50 0")
			for _, e := range f.cases() {
				if e.Value.State != record.Undone {
					t.Fatalf("重试应更新仍生效的处罚：%+v", e.Value)
				}
			}
		})
	}
}

func TestManualMuteSupersedesVerificationOnlyWhenExecuted(t *testing.T) {
	for _, reject := range []bool{false, true} {
		name := "successful mute"
		if reject {
			name = "refused mute"
		}
		t.Run(name, func(t *testing.T) {
			f := manualRoom(t, "", nil, func(method string, raw json.RawMessage) error {
				if method == plugin.MethodHostChatModerate && reject {
					var p plugin.ChatModerateParams
					if err := json.Unmarshal(raw, &p); err != nil {
						return err
					}
					if p.Action == plugin.ModerateMute && p.Seconds == 7200 {
						return plugintest.Refused("手动禁言被拒绝")
					}
				}
				return nil
			})
			set := policy.Defaults()
			set.Enforce, set.Check = true, true
			if err := policy.SettingsStore.Put(t.Context(), f.g.host, policy.SharedKey, set); err != nil {
				t.Fatal(err)
			}
			post := f.beginCheck()
			f.room.Put(plugin.ChatMessage{ID: "previous", Sender: stranger})
			got := f.order(owner, "mute", "2h", "previous")
			want := []string{"mute telegram:50 1200"}
			if reject {
				if !strings.Contains(got, "手动禁言被拒绝") || f.pressCheck(post).Toast != "好了，可以说话了" {
					t.Fatalf("处罚被拒绝后，仍然可以完成验证：%s", got)
				}
				want = append(want, "unmute telegram:50 0")
			} else {
				if !strings.Contains(got, "禁言 2 小时") || f.pressCheck(post).Toast != "已经过期了" || !f.room.Posts()[0].Deleted {
					t.Fatalf("手动禁言后，旧按钮不应让人解除禁言：%s", got)
				}
				want = append(want, "mute telegram:50 7200")
			}
			f.at = f.at.Add(time.Hour)
			f.g.expire(t.Context())
			f.expect(want...)
		})
	}
}

func TestReportButtonBanCancelsVerificationTimeout(t *testing.T) {
	f := start(t, func(s *policy.Settings) { s.Check = true })
	post := f.beginCheck()
	f.room.Put(plugin.ChatMessage{ID: "reported", Sender: stranger})
	f.order(owner, "report", "", "reported")
	card := f.room.Posts()[1]
	id := f.cases()[0].Key
	if out := f.pressPost(card, owner, "c:ban:"+id); !strings.Contains(out.Toast, "确认卡片") {
		t.Fatalf("举报按钮应发起确认：%+v", out)
	}
	f.expect("mute telegram:50 1200")
	q := f.confirmPost()
	if out := f.pressPost(q, owner, q.Buttons[0][0].Data); out.Toast != "已封禁" {
		t.Fatalf("确认后应封禁：%+v", out)
	}
	if out := f.pressCheck(post); out.Toast != "已经过期了" {
		t.Fatalf("封禁后验证按钮已失效：%+v", out)
	}
	f.at = f.at.Add(time.Hour)
	f.g.expire(t.Context())
	f.expect("mute telegram:50 1200", "ban telegram:50 0")
}

func TestManualReversalOnlyCancelsVerificationWhenItUnmutes(t *testing.T) {
	for _, example := range []struct {
		start, reverse, result, check string
		desk                          bool
	}{
		{"mute", record.Undo, "已撤销", "已经过期了", true},
		{"mute", "pardon", "解除禁言成功", "已经过期了", false},
		{"ban", "pardon", "解除封禁成功", "好了，可以说话了", false},
	} {
		t.Run(example.start+"/"+example.reverse, func(t *testing.T) {
			f := start(t, func(s *policy.Settings) { s.Check = true })
			f.room.Put(plugin.ChatMessage{ID: "previous", Sender: stranger})
			if got := f.confirmOrder(owner, example.start, "", "previous"); !strings.HasPrefix(got, "已把") {
				t.Fatalf("没有先执行历史处罚：%s", got)
			}
			if err := f.Member(t.Context(), f.room, plugin.MemberParams{Change: plugin.MemberJoined, Person: stranger, By: stranger}); err != nil {
				t.Fatal(err)
			}
			posts := f.room.Posts()
			post := posts[len(posts)-1]
			if example.desk {
				out, err := f.Act(t.Context(), plugin.UIRequest{
					UI: "desk", Lang: "zh", Viewer: plugin.Viewer{Audience: plugin.ForAdmin},
					Action: "decide", Args: map[string]any{"id": f.cases()[0].Key, "action": record.Undo},
				})
				if err != nil || out.Toast == nil || out.Toast.Text != example.result {
					t.Fatalf("后台应解除禁言：%+v %v", out, err)
				}
			} else if got := f.order(owner, example.reverse, stranger.ID, ""); !strings.Contains(got, example.result) {
				t.Fatalf("应按编号解除历史处罚：%s", got)
			}
			if out := f.pressCheck(post); out.Toast != example.check {
				t.Fatalf("只有实际解禁言才应取消新的验证：%+v", out)
			}
			f.at = f.at.Add(time.Hour)
			f.g.expire(t.Context())
			if example.start == "ban" {
				f.expect("ban telegram:50 0", "mute telegram:50 1200", "unban telegram:50 0", "unmute telegram:50 0")
			} else {
				f.expect("mute telegram:50 86400", "mute telegram:50 1200", "unmute telegram:50 0")
			}
		})
	}
}

func TestReportPersistsBeforeSendingAndRetries(t *testing.T) {
	store := t.TempDir()
	var sends atomic.Int32
	var delivered atomic.Bool
	f := manualRoom(t, store, nil, func(method string, _ json.RawMessage) error {
		if method == plugin.MethodHostChatSend {
			sends.Add(1)
			if !delivered.Load() {
				return plugintest.Refused("发送暂时不可用")
			}
		}
		return nil
	})
	if err := policy.SettingsStore.Put(t.Context(), f.g.host, policy.SharedKey, policy.Defaults()); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(store, "test", "data.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(stmt string) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TRIGGER unavailable BEFORE INSERT ON entries WHEN NEW.collection = 'cases' BEGIN SELECT RAISE(FAIL, 'disk write unavailable'); END`)
	msg := plugin.ChatMessage{ID: "reported", Text: "举报原文", Sender: stranger}
	f.room.Put(msg)
	report := func(f *fake) (plugin.Result, error) {
		return f.Say(t.Context(), f.room, plugin.ChatMessage{ID: "command", Sender: owner, ReplyTo: msg.ID}, "report", "")
	}
	if out, err := report(f); err == nil || sends.Load() != 0 {
		t.Fatalf("存不下举报不能发送或报成功：%+v %v，发送 %d 次", out, err, sends.Load())
	}
	exec(`DROP TRIGGER unavailable`)
	if out, err := report(f); err != nil || out.Text != reportReceipt {
		t.Fatalf("回执不应公开送达结果：%+v %v", out, err)
	}
	rows := f.cases()
	if len(rows) != 1 || rows[0].Value.MessageID != msg.ID || len(rows[0].Value.Cards) != 0 {
		t.Fatalf("失败后应保留一条可重试的举报：%+v", rows)
	}
	delivered.Store(true)
	f.at = f.at.Add(20 * time.Second)
	if out, err := report(f); err != nil || out.Text != reportReceipt {
		t.Fatalf("冷却后可重投原记录，但回执不变：%+v %v", out, err)
	}
	if posts := f.room.Posts(); len(posts) != 2 || !strings.Contains(posts[0].Buttons[0][0].Data, rows[0].Key) {
		t.Fatalf("只应送达一次，且使用原有记录：%+v", posts)
	}
	// 新会话没有原消息，也应靠持久化记录给出真实回执，不再重复投递。
	second := manualRoom(t, store, nil, nil)
	if out, err := report(second); err != nil || out.Text != reportReceipt || len(second.room.Posts()) != 0 {
		t.Fatalf("原举报已送达，不用再发：%+v %v", out, err)
	}
	if got := second.cases(); len(got) != 1 || len(got[0].Value.Cards) != 2 {
		t.Fatalf("送达后仍只应有原有案件：%+v", got)
	}
}

func TestConcurrentReportsDoNotPromiseDeliveryOrDuplicate(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	var sends atomic.Int32
	f := manualRoom(t, "", nil, func(method string, _ json.RawMessage) error {
		if method == plugin.MethodHostChatSend && sends.Add(1) == 1 {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	})
	f.room.Put(plugin.ChatMessage{ID: "message", Text: "待核实", Sender: stranger})
	report := func(name string, from plugin.ChatPerson) (plugin.Result, error) {
		return f.Say(ctx, f.room, plugin.ChatMessage{ID: name, Sender: from, ReplyTo: "message"}, "report", "")
	}
	first := make(chan error, 1)
	go func() {
		out, err := report("first", owner)
		if err == nil && out.Text != reportReceipt {
			err = plugintest.Refused(out.Text)
		}
		first <- err
	}()
	select {
	case <-entered:
	case err := <-first:
		t.Fatalf("首个举报没有发卡片：%v", err)
	case <-ctx.Done():
		t.Fatal("没有收到首个举报的发送请求")
	}
	out, err := report("second", helper)
	close(release)
	if err != nil || out.Text != reportReceipt {
		t.Errorf("同时举报的回执不能透露别人的举报或送达情况：%+v %v", out, err)
	}
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	rows := f.cases()
	if sends.Load() != 2 || len(rows) != 1 || strings.Join(rows[0].Value.Reporters, ",") != owner.ID+","+helper.ID {
		t.Fatalf("并发举报应加入同一个案子并只通知一次：发送 %d 次，记录 %+v", sends.Load(), rows)
	}
}
