package guard

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/plugintest"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/policy"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

func awaitSignal(t *testing.T, ctx context.Context, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func (f *fake) policyAction(action string, args, form map[string]any) {
	f.Helper()
	out, err := f.Act(f.T.Context(), plugin.UIRequest{UI: "desk", Viewer: plugin.Viewer{Audience: plugin.ForAdmin}, Action: action, Args: args, Form: form})
	if err != nil || !out.Reload || len(out.Errors) != 0 {
		f.Fatalf("%s: %+v, %v", action, out, err)
	}
}

func (f *fake) beginCheck() plugintest.Post {
	f.Helper()
	if err := f.Member(f.T.Context(), f.room, plugin.MemberParams{Change: plugin.MemberJoined, Person: stranger, By: stranger}); err != nil {
		f.Fatal(err)
	}
	posts := f.room.Posts()
	if len(posts) != 1 || len(posts[0].Buttons) != 1 || len(posts[0].Buttons[0]) != 1 {
		f.Fatalf("没收到验证按钮：%+v", posts)
	}
	return posts[0]
}

func (f *fake) pressCheck(post plugintest.Post) plugin.PressResult {
	f.Helper()
	out, err := f.Press(f.T.Context(), f.room, post.MessageID, stranger, post.Buttons[0][0].Data)
	if err != nil {
		f.Fatal(err)
	}
	return out
}

func TestAlbumDoesNotCarryAcrossPolicyChanges(t *testing.T) {
	f := start(t, nil)
	album := func(m *plugin.ChatMessage) { m.Album = "a" }
	if !f.say(stranger, ad, album) {
		t.Fatal("正式运行时应拦下广告")
	}
	f.policyAction("enforce", map[string]any{"on": false}, nil)
	if f.say(stranger, "干净的下一张", album) {
		t.Fatal("试运行不应删除相册后续图片")
	}
	f.policyAction("enforce", map[string]any{"on": true}, nil)
	if f.say(stranger, "重新开启后的图片", album) {
		t.Fatal("旧相册删除任务不应复活")
	}
	f.expect("delete 1")
}

func TestPictureResultExpiresWhenPolicyChanges(t *testing.T) {
	for _, name := range []string{"停管", "试运行", "正式运行后重开", "试运行切正式", "图片换掉了"} {
		t.Run(name, func(t *testing.T) {
			entered, resume := make(chan struct{}), make(chan struct{})
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			f := startHost(t, func(s *policy.Settings) { s.Enforce = name != "试运行切正式" }, func(room *plugintest.Room, call context.Context, method string, raw json.RawMessage) (any, error) {
				if method == plugin.MethodHostGenerate {
					close(entered)
					select {
					case <-resume:
						return plugin.Result{Text: `{"text":"招兼职 日入500，加微信：money8888"}`}, nil
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
				return room.Host(call, method, raw)
			})
			f.room.Files = map[string][]byte{"test": qrImage(t, "https://github.com/a/b")}
			f.say(stranger, "", func(m *plugin.ChatMessage) {
				m.Attachments = []plugin.Attachment{{Kind: plugin.AttachImage, Ref: "test"}}
			})
			awaitSignal(t, ctx, entered)
			switch name {
			case "停管":
				form := checkForm()
				form["off"] = true
				f.policyAction("save", nil, form)
			case "试运行":
				f.policyAction("enforce", map[string]any{"on": false}, nil)
			case "正式运行后重开":
				f.policyAction("enforce", map[string]any{"on": false}, nil)
				f.policyAction("enforce", map[string]any{"on": true}, nil)
			case "试运行切正式":
				f.policyAction("enforce", map[string]any{"on": true}, nil)
			case "图片换掉了":
				f.room.Put(plugin.ChatMessage{ID: "1", Sender: stranger, Text: "已经改成正常的话"})
			}
			close(resume)
			awaitPicture(t, ctx, f.g.looks)
			f.expect()
			if records := f.cases(); len(records) != 0 {
				t.Fatalf("过时的图片结果不应写入记录：%+v", records)
			}
		})
	}
}

func awaitPicture(t *testing.T, ctx context.Context, slots chan struct{}) {
	t.Helper()
	for range cap(slots) {
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-ctx.Done():
			t.Fatal("看图没有结束")
		}
	}
}

func checkForm() map[string]any {
	return map[string]any{
		"level": "normal", "step1": record.Delete, "step2": record.Mute, "step3": record.Hold, "tell": policy.TellNone, "notices": policy.NoticeAds,
		"new_hours": 24, "old_days": 7, "old_messages": 20, "mute_hours": 24, "forget_days": 30, "pictures": 0,
		"check": true, "check_minutes": 5, "check_keep": "kick",
	}
}

func TestJoinSettingsReleaseExistingVerification(t *testing.T) {
	for _, name := range []string{"试运行", "停管", "关闭验证", "改超时处罚", "恢复共用规则"} {
		t.Run(name, func(t *testing.T) {
			f := start(t, func(s *policy.Settings) { s.Check = true })
			key := telegram.Group{SiteID: f.room.SiteID, GroupID: f.room.RoomID}.Key()
			if name == "恢复共用规则" {
				f.policyAction("own", map[string]any{"group": key}, nil)
			}
			post := f.beginCheck()
			f.expect("mute telegram:50 1200")
			form := checkForm()
			form["check"], form["off"] = name != "关闭验证", name == "停管"
			switch name {
			case "试运行":
				f.policyAction("enforce", map[string]any{"on": false}, nil)
			case "恢复共用规则":
				f.policyAction("enforce", map[string]any{"on": false}, nil)
				f.expect("mute telegram:50 1200") // 独立规则不随共用规则变化。
				f.policyAction("share", map[string]any{"group": key}, nil)
			case "改超时处罚":
				form["check_keep"] = "keep"
				f.policyAction("save", nil, form)
			default:
				f.policyAction("save", nil, form)
			}
			f.expect("mute telegram:50 1200", "unmute telegram:50 0")
			if !f.room.Posts()[0].Deleted || f.pressCheck(post).Toast != "已经过期了" {
				t.Fatal("旧验证应关闭，按钮不应再接受")
			}
			f.at = f.at.Add(time.Hour)
			f.g.expire(t.Context())
			f.expect("mute telegram:50 1200", "unmute telegram:50 0")
		})
	}
}

func TestJoinPressExpiresAtDeadline(t *testing.T) {
	f := start(t, func(s *policy.Settings) { s.Check = true })
	post := f.beginCheck()
	f.at = f.at.Add(5 * time.Minute)
	if out := f.pressCheck(post); out.Toast != "已经过期了" {
		t.Fatalf("截止后即使扫描还没运行也不能按过：%+v", out)
	}
	f.expect("mute telegram:50 1200")
	f.g.expire(t.Context())
	f.expect("mute telegram:50 1200", "unmute telegram:50 0")
	records := f.cases()
	if len(records) != 1 || records[0].Value.Kind != record.KindCheck || records[0].Value.State != record.Waiting || records[0].Value.Action != record.Kick {
		t.Fatalf("截止后只能提出移出建议，不能踢人：%+v", records)
	}
}

func TestJoinHoldProposalDoesNotExtendTemporaryMute(t *testing.T) {
	f := start(t, func(s *policy.Settings) { s.Check, s.CheckKeep = true, true })
	post := f.beginCheck()
	f.at = f.at.Add(5 * time.Minute)
	f.g.expire(t.Context())
	f.expect("mute telegram:50 1200", "unmute telegram:50 0")
	f.policyAction("enforce", map[string]any{"on": false}, nil)
	if !f.room.Posts()[0].Deleted || f.pressCheck(post).Toast != "已经过期了" {
		t.Fatal("已处理的验证不应仍可点击")
	}
	f.expect("mute telegram:50 1200", "unmute telegram:50 0")
	records := f.cases()
	if len(records) != 1 || records[0].Value.State != record.Waiting || records[0].Value.Action != record.Hold || records[0].Value.Until != 0 {
		t.Fatalf("不能自动延长临时禁言，只能等管理员确认：%+v", records)
	}
}

func TestJoinTimeoutReviewNeedsExplicitConfirmation(t *testing.T) {
	for _, action := range []string{record.Kick, record.Hold} {
		t.Run(action, func(t *testing.T) {
			f := start(t, func(s *policy.Settings) { s.Check, s.CheckKeep = true, action == record.Hold })
			f.beginCheck()
			f.at = f.at.Add(5 * time.Minute)
			f.g.expire(t.Context())
			f.expect("mute telegram:50 1200", "unmute telegram:50 0")
			var card plugintest.Post
			var data string
			for _, post := range f.room.Posts() {
				if post.Person != owner.ID {
					continue
				}
				for _, row := range post.Buttons {
					for _, b := range row {
						if strings.HasPrefix(b.Data, "c:"+action+":") {
							card, data = post, b.Data
						}
					}
				}
			}
			if data == "" {
				t.Fatalf("超时建议应发给有权审核的管理员：%+v", f.room.Posts())
			}
			if out := f.pressPost(card, owner, data); out.Alert || !strings.Contains(out.Toast, "确认") {
				t.Fatalf("初次点建议只应发起二次确认：%+v", out)
			}
			f.expect("mute telegram:50 1200", "unmute telegram:50 0")
			challenge := f.confirmPost()
			if out := f.pressPost(challenge, owner, challenge.Buttons[0][0].Data); out.Alert {
				t.Fatalf("原审核者应能确认：%+v", out)
			}
			f.g.expire(t.Context())
			platformAction := action
			if action == record.Hold {
				platformAction = record.Mute
			}
			f.expect("mute telegram:50 1200", "unmute telegram:50 0", platformAction+" telegram:50 0")
		})
	}
}

func TestJoinDoesNotPunishAfterTemporaryMuteElapsed(t *testing.T) {
	f := start(t, func(s *policy.Settings) { s.Check, s.CheckKeep = true, true })
	post := f.beginCheck()
	f.at = f.at.Add(25 * time.Hour)
	f.g.expire(t.Context())
	if !f.room.Posts()[0].Deleted || f.pressCheck(post).Toast != "已经过期了" {
		t.Fatal("临时禁言自然结束后应清理验证")
	}
	f.expect("mute telegram:50 1200")
}

func TestJoinPassInFlightDoesNotExpire(t *testing.T) {
	f := start(t, func(s *policy.Settings) { s.Check = true })
	post := f.beginCheck()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	unmuting, resume, scanning := make(chan struct{}), make(chan struct{}), make(chan struct{})
	block := sync.Once{}
	f.room.Fail = func(method string) error {
		if method == plugin.MethodHostChatModerate {
			block.Do(func() { close(unmuting) })
			select {
			case <-resume:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	}
	result := make(chan plugin.PressResult, 1)
	go func() {
		out, err := f.Press(ctx, f.room, post.MessageID, stranger, post.Buttons[0][0].Data)
		if err != nil {
			t.Error(err)
		}
		result <- out
	}()
	awaitSignal(t, ctx, unmuting)
	f.at = f.at.Add(time.Hour)
	go func() { f.g.expire(ctx); close(scanning) }()
	close(resume)
	select {
	case out := <-result:
		if out.Toast != "好了，可以说话了" {
			t.Fatalf("按时点击的验证不应失败：%+v", out)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	awaitSignal(t, ctx, scanning)
	f.expect("mute telegram:50 1200", "unmute telegram:50 0")
}

func TestJoinFailuresRetainUnmuteRecovery(t *testing.T) {
	for _, name := range []string{"发不出按钮", "通过时解禁失败", "验证超时后解禁失败", "试运行后立即重开"} {
		t.Run(name, func(t *testing.T) {
			blocked := false
			f := startHost(t, func(s *policy.Settings) { s.Check = true }, func(room *plugintest.Room, ctx context.Context, method string, raw json.RawMessage) (any, error) {
				if name == "发不出按钮" && method == plugin.MethodHostChatSend {
					return nil, plugintest.Refused("发不出去")
				}
				if method == plugin.MethodHostChatModerate {
					var in plugin.ChatModerateParams
					if err := json.Unmarshal(raw, &in); err != nil {
						return nil, err
					}
					switch in.Action {
					case plugin.ModerateUnmute:
						if blocked {
							return nil, plugintest.Refused("暂时没有解禁的权限")
						}
					}
				}
				return room.Host(ctx, method, raw)
			})
			if name == "发不出按钮" {
				blocked = true
				if err := f.Member(t.Context(), f.room, plugin.MemberParams{Change: plugin.MemberJoined, Person: stranger, By: stranger}); err == nil {
					t.Fatal("发按钮并回滚失败应报告错误")
				}
			} else {
				post := f.beginCheck()
				blocked = true
				switch name {
				case "通过时解禁失败":
					if out := f.pressCheck(post); !out.Alert || !strings.Contains(out.Toast, "没有解开") {
						t.Fatalf("不应告诉用户已经解开：%+v", out)
					}
				case "试运行后立即重开":
					f.policyAction("enforce", map[string]any{"on": false}, nil)
					f.policyAction("enforce", map[string]any{"on": true}, nil)
				case "验证超时后解禁失败":
					f.at = f.at.Add(5 * time.Minute)
					f.g.expire(t.Context())
					records := f.cases()
					if len(records) != 1 || records[0].Value.Action != record.Kick || records[0].Value.State != record.Waiting {
						t.Fatalf("验证超时只留待办；解禁失败可重试：%+v", records)
					}
				}
				if f.room.Posts()[0].Deleted {
					t.Fatal("解禁未成功，不能当作已处理")
				}
			}
			f.expect("mute telegram:50 1200")
			blocked = false
			f.at = f.at.Add(time.Minute)
			f.g.expire(t.Context())
			f.g.expire(t.Context())
			f.expect("mute telegram:50 1200", "unmute telegram:50 0")
			if name == "验证超时后解禁失败" && len(f.cases()) != 1 {
				t.Fatal("重试临时解除时不应重复创建超时待办")
			}
		})
	}
}

func TestManualMuteCanReplaceVerification(t *testing.T) {
	for _, name := range []string{"成功", "明确拒绝", "执行后返回错误"} {
		t.Run(name, func(t *testing.T) {
			f := startHost(t, func(s *policy.Settings) { s.Check = true }, func(room *plugintest.Room, ctx context.Context, method string, raw json.RawMessage) (any, error) {
				if method == plugin.MethodHostChatModerate {
					var in plugin.ChatModerateParams
					if err := json.Unmarshal(raw, &in); err != nil {
						return nil, err
					}
					if in.Action == plugin.ModerateMute && in.Seconds == 7200 {
						if name == "明确拒绝" {
							return nil, plugintest.Refused("没有禁言权限")
						}
						if name == "执行后返回错误" {
							_, err := room.Host(ctx, method, raw)
							return nil, errors.Join(err, errors.New("平台没有返回处置结果"))
						}
					}
				}
				return room.Host(ctx, method, raw)
			})
			post := f.beginCheck()
			f.room.Put(plugin.ChatMessage{ID: "old", Sender: stranger, Text: "进群前发过的话"})
			out := f.order(owner, "mute", "2h", "old")
			press := f.pressCheck(post)
			f.at = f.at.Add(time.Hour)
			f.g.expire(t.Context())
			if name == "明确拒绝" {
				if !strings.Contains(out, "没有成功") || press.Toast != "好了，可以说话了" {
					t.Fatalf("失败的手动处罚不能使旧验证失效：%q、%+v", out, press)
				}
				f.expect("mute telegram:50 1200", "unmute telegram:50 0")
				return
			}
			if press.Toast != "已经过期了" || !f.room.Posts()[0].Deleted {
				t.Fatalf("旧验证不能解除后来的手动禁言：%q、%+v", out, press)
			}
			f.expect("mute telegram:50 1200", "mute telegram:50 7200")
		})
	}
}

func TestJoinBeforeRoomHasHistory(t *testing.T) {
	f := startHost(t, func(s *policy.Settings) { s.Check = true }, func(room *plugintest.Room, ctx context.Context, method string, raw json.RawMessage) (any, error) {
		if method == plugin.MethodHostChatRooms {
			return []plugin.ChatRoom{}, nil
		}
		return room.Host(ctx, method, raw)
	})
	post := f.beginCheck()
	if out := f.pressCheck(post); out.Toast != "好了，可以说话了" {
		t.Fatalf("群还没有消息也可以验证：%+v", out)
	}
	f.expect("mute telegram:50 1200", "unmute telegram:50 0")
}

func TestJoinSweepReleasesPendingUnderAlreadyDisabledPolicy(t *testing.T) {
	f := start(t, func(s *policy.Settings) { s.Check = true })
	f.beginCheck()
	// 模拟进程启动时读到之前已关闭验证、尚未清理的记录。
	if err := policy.SettingsStore.Put(t.Context(), f.g.host, policy.SharedKey, policy.Defaults()); err != nil {
		t.Fatal(err)
	}
	f.g.expire(t.Context())
	f.expect("mute telegram:50 1200", "unmute telegram:50 0")
}

func TestPauseReleasesLegacyVerificationWithOriginalPlatformDeadline(t *testing.T) {
	f := start(t, func(s *policy.Settings) { s.Check = true })
	group := telegram.Group{SiteID: f.room.SiteID, GroupID: f.room.RoomID}
	// 旧版本只保存验证截止时间，平台禁言还会持续 24 小时。
	p := Pending{Group: group, Room: f.room.RoomRef, Person: stranger, Until: f.at.Add(-time.Hour).Unix()}
	if err := pending.Put(t.Context(), f.g.host, group.PersonKey(stranger.ID), p); err != nil {
		t.Fatal(err)
	}
	f.policyAction("pause", map[string]any{"on": true}, nil)
	f.expect("unmute telegram:50 0")
}

func TestGlobalPauseReleasesIndependentGroupVerification(t *testing.T) {
	f := start(t, func(s *policy.Settings) { s.Check = true })
	group := telegram.Group{SiteID: f.room.SiteID, GroupID: f.room.RoomID}
	f.policyAction("own", map[string]any{"group": group.Key()}, nil)
	post := f.beginCheck()
	f.policyAction("pause", map[string]any{"on": true}, nil)
	if set, own, err := policy.Read(t.Context(), f.g.host, group); err != nil || !own || !set.GlobalPause {
		t.Fatalf("全局暂停应覆盖但不删除独立规则：%+v %v %v", set, own, err)
	}
	f.expect("mute telegram:50 1200", "unmute telegram:50 0")
	if f.say(stranger, ad, nil) || !f.room.Posts()[0].Deleted {
		t.Fatal("全局暂停时不删广告，验证提示应关闭")
	}
	f.policyAction("pause", map[string]any{"on": false}, nil)
	if f.pressCheck(post).Toast != "已经过期了" || !f.say(stranger, ad, nil) {
		t.Fatal("恢复后不能重启旧验证，独立规则应可重新处理广告")
	}
	f.expect("mute telegram:50 1200", "unmute telegram:50 0", "delete 2")
}

func TestVerificationDoesNotUndoMemberChanges(t *testing.T) {
	for _, tc := range []struct {
		name  string
		event string
		actor plugin.ChatPerson
		want  string
	}{
		{"自行退群", plugin.MemberLeft, stranger, ""},
		{"群管理员触发离群", plugin.MemberLeft, helper, plugin.MemberChanged},
		{"外部限制", "restricted", helper, record.Mute},
		{"外部解限", "unrestricted", helper, plugin.ModerateUnmute},
		{"外部封禁", plugin.MemberBanned, helper, record.Ban},
		{"外部解封", "unbanned", helper, plugin.ModerateUnban},
		{"外部身份变更", plugin.MemberChanged, helper, plugin.MemberChanged},
		{"本机限制回声", "restricted", plugin.ChatPerson{ID: "telegram:9", Self: true}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := start(t, func(s *policy.Settings) { s.Check = true })
			post := f.beginCheck()
			if err := f.Member(t.Context(), f.room, plugin.MemberParams{Change: tc.event, Person: stranger, By: tc.actor}); err != nil {
				t.Fatal(err)
			}
			if tc.actor.Self {
				if out := f.pressCheck(post); out.Toast != "好了，可以说话了" {
					t.Fatalf("验证本身的禁言回声不能关闭验证：%+v", out)
				}
				f.expect("mute telegram:50 1200", "unmute telegram:50 0")
			} else {
				if out := f.pressCheck(post); out.Toast != "已经过期了" {
					t.Fatalf("外部状态变化后旧按钮不能解除处罚：%+v", out)
				}
				f.at = f.at.Add(5 * time.Minute)
				f.g.expire(t.Context())
				f.expect("mute telegram:50 1200")
			}
			records := f.cases()
			if tc.want == "" {
				if len(records) != 0 {
					t.Fatalf("普通退群和本机回声不应记为外部处罚：%+v", records)
				}
			} else {
				if len(records) != 1 {
					t.Fatalf("外部管理员操作未审计：%+v", records)
				}
				c := records[0].Value
				if c.Kind != record.KindExternal || c.State != record.Done || c.Action != tc.want || c.ActorID != tc.actor.ID || c.Last != tc.actor.Name || c.Until != 0 || len(c.History) != 1 || len(c.Choices()) != 0 {
					t.Fatalf("应保留真实来源和平台变化，但不推断期限或提供撤销入口：%+v", c)
				}
			}
		})
	}
}

func TestUnsupportedRoomsAreNotCollected(t *testing.T) {
	f := startHost(t, func(s *policy.Settings) { s.Check = true }, func(room *plugintest.Room, ctx context.Context, method string, raw json.RawMessage) (any, error) {
		if method == plugin.MethodHostChatRooms {
			return []plugin.ChatRoom{{RoomRef: room.RoomRef, GroupID: room.RoomID, Platform: "对外接口", Moderation: true, Online: true}}, nil
		}
		if method == plugin.MethodHostChatMessages || method == plugin.MethodHostChatMedia {
			t.Errorf("在非 Telegram 群发出了 %s", method)
		}
		return room.Host(ctx, method, raw)
	})
	f.say(stranger, ad, nil)
	other := plugin.ChatPerson{ID: "api:70", Name: "加V领福利"}
	for _, change := range []string{plugin.MemberJoined, plugin.MemberAnnounced} {
		if err := f.Member(t.Context(), f.room, plugin.MemberParams{Change: change, Person: other, By: other, MessageID: "2"}); err != nil {
			t.Fatal(err)
		}
	}
	f.expect()
	if len(f.cases()) != 0 {
		t.Fatal("不支持的平台不能写进记录")
	}
	people, _, err := policy.People.List(t.Context(), f.g.host, "", "")
	if err != nil || len(people) != 0 {
		t.Fatalf("不支持的平台不能采集成员：%+v, %v", people, err)
	}
}
