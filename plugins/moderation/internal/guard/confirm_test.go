package guard

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/plugintest"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/policy"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
)

func postRoom(post plugintest.Post) *plugintest.Room {
	r := &plugintest.Room{RoomRef: post.Room}
	if post.Person != "" {
		r.RoomID = "platform:pf_test:" + post.Person
	}
	return r
}

func (f *fake) pressPost(post plugintest.Post, actor plugin.ChatPerson, data string) plugin.PressResult {
	f.Helper()
	out, err := f.Press(f.T.Context(), postRoom(post), post.MessageID, actor, data)
	if err != nil {
		f.Fatal(err)
	}
	return out
}

func (f *fake) confirmPost() plugintest.Post {
	f.Helper()
	posts := f.room.Posts()
	if len(posts) != 0 {
		post := posts[len(posts)-1]
		if len(post.Buttons) == 1 && len(post.Buttons[0]) == 2 && strings.HasPrefix(post.Buttons[0][0].Data, "q:y:") {
			return post
		}
	}
	f.Fatalf("未发来二次确认：%+v", posts)
	return plugintest.Post{}
}

func (f *fake) confirmOrder(actor plugin.ChatPerson, action, args, reply string) string {
	f.Helper()
	if got := f.order(actor, action, args, reply); !strings.Contains(got, "确认卡片") {
		f.Fatalf("/%s 未发起确认：%s", action, got)
	}
	post := f.confirmPost()
	return f.pressPost(post, actor, post.Buttons[0][0].Data).Toast
}

func TestManualConfirmationBindsUserMessageRoomAndExpiry(t *testing.T) {
	f := start(t, nil)
	f.say(stranger, "原消息", nil)
	start := func() plugintest.Post {
		t.Helper()
		if got := f.order(owner, "mute", "24h", "1"); !strings.Contains(got, "确认卡片") {
			t.Fatal(got)
		}
		return f.confirmPost()
	}
	first := start()
	yes, no := first.Buttons[0][0].Data, first.Buttons[0][1].Data
	if out := f.pressPost(first, helper, no); !out.Alert {
		t.Fatalf("另一位管理员不能取消发起人的操作：%+v", out)
	}
	wrong := postRoom(first)
	wrong.RoomID += ":wrong-topic"
	if out, err := f.Press(t.Context(), wrong, first.MessageID, owner, yes); err != nil || !out.Alert {
		t.Fatalf("另一话题不能使用复制的确认：%+v %v", out, err)
	}
	wrong = postRoom(first)
	wrong.SiteID = "another-site"
	if out, err := f.Press(t.Context(), wrong, first.MessageID, owner, yes); err != nil || !out.Alert {
		t.Fatalf("不同站点不能确认：%+v %v", out, err)
	}
	wrong = postRoom(first)
	if out, err := f.Press(t.Context(), wrong, "other-message", owner, yes); err != nil || !out.Alert {
		t.Fatalf("同一房间的其他消息不能确认：%+v %v", out, err)
	}
	if out := f.pressPost(first, owner, no); out.Alert || !strings.Contains(out.Toast, "已取消") {
		t.Fatalf("发起人应能取消：%+v", out)
	}
	if out := f.pressPost(first, owner, yes); !out.Alert {
		t.Fatalf("取消后不能执行：%+v", out)
	}
	second := start()
	f.at = f.at.Add(2 * time.Minute)
	if out := f.pressPost(second, owner, second.Buttons[0][0].Data); !out.Alert {
		t.Fatalf("过期边界不可执行：%+v", out)
	}
	f.expect()
	if len(f.cases()) != 0 {
		t.Fatal("未确认不应生成已处置记录")
	}
	if got := f.confirmOrder(owner, "mute", "25h", "1"); !strings.Contains(got, "/appeal") {
		t.Fatalf("确认后须提示申诉：%s", got)
	}
	f.expect("mute telegram:50 90000")
	c := f.cases()[0].Value
	if c.Until != f.at.Unix()+90000 || c.ActorID != owner.ID || c.Last != owner.Name || c.Person.ID != stranger.ID {
		t.Fatalf("实际时长和操作人与目标应可核对：%+v", c)
	}
}

func TestManualConfirmationRechecksNamedTargetAndManager(t *testing.T) {
	var lost, renamed atomic.Bool
	f := manualRoom(t, "", func(id string) (plugin.ChatPerson, error) {
		switch id {
		case owner.ID:
			p := owner
			p.Manage = !lost.Load()
			return p, nil
		case stranger.ID:
			p := stranger
			if renamed.Load() {
				p.Username = "name-changed"
			}
			return p, nil
		case "telegram:60":
			return plugin.ChatPerson{ID: id, Username: stranger.Username}, nil
		}
		return plugin.ChatPerson{}, nil
	}, nil)
	f.say(stranger, "原消息", nil)
	for _, args := range []string{"-1h", "0d", "366d", "1x", "7 d", "9999d"} {
		if got := f.order(owner, "ban", args, "1"); !strings.Contains(got, "时长无效") {
			t.Fatalf("非法时长 %q 不可降级成永久封禁：%s", args, got)
		}
	}
	f.order(owner, "ban", "@passer 2 天", "")
	first := f.confirmPost()
	lost.Store(true)
	if out := f.pressPost(first, owner, first.Buttons[0][0].Data); !out.Alert || !strings.Contains(out.Toast, "管理员") {
		t.Fatalf("确认时失权必须拒绝：%+v", out)
	}
	lost.Store(false)
	f.order(owner, "ban", "@passer 2 天", "")
	second := f.confirmPost()
	renamed.Store(true)
	f.say(plugin.ChatPerson{ID: "telegram:60", Username: stranger.Username}, "现在的同名用户", nil)
	if out := f.pressPost(second, owner, second.Buttons[0][0].Data); !out.Alert {
		t.Fatalf("用户名转移不能处罚过去或现在的持有人：%+v", out)
	}
	f.expect()
}

func TestGroupConfirmationReplaysAndRefusalsDoNotPunishOrDelete(t *testing.T) {
	var blocked, reject atomic.Bool
	f := manualRoom(t, "", nil, func(method string, raw json.RawMessage) error {
		if method == plugin.MethodHostChatSend {
			var in plugin.ChatSendParams
			if err := json.Unmarshal(raw, &in); err != nil {
				return err
			}
			if in.Person != "" {
				return plugintest.Refused("私信不可用")
			}
		}
		if method == plugin.MethodHostChatModerate && reject.Load() {
			blocked.Store(true)
			return plugintest.Refused("Telegram 拒绝处罚")
		}
		return nil
	})
	f.say(stranger, "只有管理者能看到的举报原文", nil)
	reporter := plugin.ChatPerson{ID: "telegram:880", Name: "独有举报人姓名"}
	f.order(reporter, "report", "", "1")
	original := f.room.Posts()[0]
	data := "c:ban:" + f.cases()[0].Key
	wrong := postRoom(original)
	wrong.RoomID += ":another-group"
	if out, _ := f.Press(t.Context(), wrong, original.MessageID, owner, data); out.Toast != record.ErrGone.Error() {
		t.Fatalf("同站不同群不能请求确认：%+v", out)
	}
	if out := f.pressPost(original, owner, data); out.Alert {
		t.Fatalf("原群卡应能发起确认：%+v", out)
	}
	first := f.confirmPost()
	if first.Person != "" || strings.Contains(first.Text, "举报原文") || strings.Contains(first.Text, reporter.Name) || strings.Contains(first.Text, reporter.ID) {
		t.Fatalf("群内只展示目标和操作：%+v", first)
	}
	f.expect()
	reject.Store(true)
	if out := f.pressPost(first, owner, first.Buttons[0][0].Data); !out.Alert || !blocked.Load() {
		t.Fatalf("明确拒绝必须反馈：%+v", out)
	}
	reject.Store(false)
	if out := f.pressPost(first, owner, first.Buttons[0][0].Data); !out.Alert {
		t.Fatalf("失败不能重播旧确认：%+v", out)
	}
	f.expect()
	f.pressPost(original, owner, data)
	second := f.confirmPost()
	presses := make(chan plugin.PressResult, 2)
	errs := make(chan error, 2)
	for range 2 {
		go func() {
			out, err := f.Press(t.Context(), postRoom(second), second.MessageID, owner, second.Buttons[0][0].Data)
			presses <- out
			errs <- err
		}()
	}
	allowed := 0
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
		if out := <-presses; out.Toast == "已封禁" {
			allowed++
		}
	}
	if allowed != 1 {
		t.Fatalf("同一确认只可成功一次，成功了 %d 次", allowed)
	}
	f.expect("ban telegram:50 0")
}

func TestCardConfirmationDoesNotApplyChangedDuration(t *testing.T) {
	f := start(t, nil)
	f.say(stranger, "原消息", nil)
	f.order(helper, "report", "", "1")
	original := f.room.Posts()[0]
	data := "c:mute:" + f.cases()[0].Key
	if out := f.pressPost(original, owner, data); !strings.Contains(out.Toast, "确认卡片") {
		t.Fatalf("24 小时禁言需要二次确认：%+v", out)
	}
	q := f.confirmPost()
	set := policy.Defaults()
	set.MuteHours = 48
	if err := policy.SettingsStore.Put(t.Context(), f.g.host, policy.SharedKey, set); err != nil {
		t.Fatal(err)
	}
	if out := f.pressPost(q, owner, q.Buttons[0][0].Data); !out.Alert || !strings.Contains(out.Toast, "时长已变更") {
		t.Fatalf("不能使用 24 小时的确认执行 48 小时的禁言：%+v", out)
	}
	f.expect()
	if out := f.pressPost(original, owner, data); !strings.Contains(out.Toast, "确认卡片") {
		t.Fatalf("变更后可重新确认：%+v", out)
	}
	q = f.confirmPost()
	if out := f.pressPost(q, owner, q.Buttons[0][0].Data); out.Toast != "已禁言 2 天" {
		t.Fatalf("应按重新确认的时长处置：%+v", out)
	}
	f.expect("mute telegram:50 172800", "delete 1")
}

func TestManualConfirmationDoesNotReplayDeliveredCommand(t *testing.T) {
	f := start(t, nil)
	f.say(stranger, "原消息", nil)
	message := plugin.ChatMessage{ID: "one-command", Sender: owner, ReplyTo: "1"}
	press := func() plugin.PressResult {
		t.Helper()
		if out, err := f.Say(t.Context(), f.room, message, "mute", "24h"); err != nil || !strings.Contains(out.Text, "确认卡片") {
			t.Fatalf("未收到确认：%+v %v", out, err)
		}
		q := f.confirmPost()
		return f.pressPost(q, owner, q.Buttons[0][0].Data)
	}
	if out := press(); out.Alert || !strings.Contains(out.Toast, "已把") {
		t.Fatalf("首次确认应成功：%+v", out)
	}
	if out, err := f.Say(t.Context(), f.room, message, "mute", "24h"); err != nil || !strings.Contains(out.Text, "已经处理过了") {
		t.Fatalf("宿主重播相同命令不能发起新处罚：%+v %v", out, err)
	}
	f.expect("mute telegram:50 86400")
}

func TestOlderCaseCannotLiftNewerMute(t *testing.T) {
	f := start(t, nil)
	f.say(stranger, "原消息", nil)
	f.order(owner, "mute", "1h", "1")
	old := f.cases()[0].Key
	f.at = f.at.Add(time.Minute)
	f.order(owner, "mute", "2h", "1")
	if _, err := f.g.review.Decide(t.Context(), old, record.Undo, owner.Name, nil); err == nil || !strings.Contains(err.Error(), "更新的限制") {
		t.Fatalf("撤销旧记录不能解除新的禁言：%v", err)
	}
	f.expect("mute telegram:50 3600", "mute telegram:50 7200")
	newer := f.cases()[0].Key
	if _, err := f.g.review.Decide(t.Context(), newer, record.Undo, owner.Name, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f.g.review.Decide(t.Context(), old, record.Trust, owner.Name, nil); err == nil {
		t.Fatal("新处罚解除后，旧记录也不能再次发解禁请求")
	}
	f.expect("mute telegram:50 3600", "mute telegram:50 7200", "unmute telegram:50 0")
}

func TestCaseMutationUncertainDoesNotReplay(t *testing.T) {
	var calls atomic.Int32
	f := manualRoom(t, "", nil, func(method string, _ json.RawMessage) error {
		if method == plugin.MethodHostChatModerate {
			calls.Add(1)
			return context.DeadlineExceeded
		}
		return nil
	})
	f.say(stranger, "原消息", nil)
	f.order(helper, "report", "", "1")
	original := f.room.Posts()[0]
	id := f.cases()[0].Key
	data := "c:ban:" + id
	f.pressPost(original, owner, data)
	q := f.confirmPost()
	if out := f.pressPost(q, owner, q.Buttons[0][0].Data); !out.Alert {
		t.Fatalf("不能声称未知平台结果成功：%+v", out)
	}
	if out := f.pressPost(original, owner, data); !out.Alert || !strings.Contains(out.Toast, "不要重复执行") || calls.Load() != 1 {
		t.Fatalf("未知结果的记录不能重新发处罚：%+v，平台请求 %d", out, calls.Load())
	}
	f.expect()
}
