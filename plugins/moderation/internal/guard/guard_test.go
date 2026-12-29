package guard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/plugintest"
	"github.com/VOD-Studio/mofubot/sdk/plugin/ui"
	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/look"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/policy"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/storage"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

// fake 是一个假的群和里面的插件，时间由测试决定。
type fake struct {
	*testing.T
	*plugintest.Session
	room *plugintest.Room
	g    *Guard
	at   time.Time
	next int
}

var (
	owner    = plugin.ChatPerson{ID: "telegram:1", Name: "群主", Manage: true}
	helper   = plugin.ChatPerson{ID: "telegram:2", Name: "管理员", Manage: true}
	stranger = plugin.ChatPerson{ID: "telegram:50", Name: "路人", Username: "passer"}
)

const ad = "招兼职 日入500，加微信：money8888"

func start(t *testing.T, change func(*policy.Settings)) *fake {
	return startHost(t, change, nil)
}

func startHost(t *testing.T, change func(*policy.Settings), host func(*plugintest.Room, context.Context, string, json.RawMessage) (any, error)) *fake {
	f := &fake{T: t, room: plugintest.NewRoom(t), g: New(), at: time.Now().Truncate(time.Second)}
	f.room.Managers = []plugin.ChatPerson{owner, helper}
	f.g.now = func() time.Time { return f.at }
	handle := f.room.Host
	if host != nil {
		handle = func(ctx context.Context, method string, raw json.RawMessage) (any, error) {
			return host(f.room, ctx, method, raw)
		}
	}
	f.Session = plugintest.Start(t, f.g.Plugin(), plugintest.Options{Host: handle, Granted: []string{plugin.PermissionChatRead, plugin.PermissionChatSend, plugin.PermissionChatModerate, plugin.PermissionModels}})
	set := policy.Defaults()
	set.Enforce = true
	if change != nil {
		change(&set)
	}
	if err := policy.SettingsStore.Put(t.Context(), f.g.host, policy.SharedKey, set); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fake) say(who plugin.ChatPerson, text string, change func(*plugin.ChatMessage)) bool {
	f.Helper()
	f.next++
	m := plugin.ChatMessage{ID: fmt.Sprint(f.next), Sender: who, Text: text, SentAt: f.at.Unix()}
	if change != nil {
		change(&m)
	}
	out, err := f.Message(f.T.Context(), f.room, m)
	if err != nil {
		f.Fatal(err)
	}
	return out.Handled
}

func (f *fake) order(who plugin.ChatPerson, name, args, reply string) string {
	f.Helper()
	f.next++
	out, err := f.Say(f.T.Context(), f.room, plugin.ChatMessage{ID: fmt.Sprint(f.next), Sender: who, Text: "/" + name + " " + args, ReplyTo: reply}, name, args)
	if err != nil {
		f.Fatal(err)
	}
	return out.Text
}

// did 是到现在为止对人做过的事，按先后写成 "mute telegram:5 3600"。
func (f *fake) did() (out []string) {
	for _, a := range f.room.Actions() {
		if a.Action == plugin.ModerateDelete {
			out = append(out, "delete "+strings.Join(a.MessageIDs, ","))
		} else {
			out = append(out, fmt.Sprintf("%s %s %d", a.Action, a.Person, a.Seconds))
		}
	}
	return out
}

func (f *fake) expect(want ...string) {
	f.Helper()
	if got := f.did(); !slices.Equal(got, want) {
		f.Fatalf("做的事不符\n应该 %q\n实际 %q", want, got)
	}
}

func (f *fake) cases() (out []plugin.Entry[record.Case]) {
	f.Helper()
	if err := storage.Each(f.T.Context(), f.g.host, record.Cases, "", func(e plugin.Entry[record.Case]) bool { out = append(out, e); return true }); err != nil {
		f.Fatal(err)
	}
	return out
}

func TestTrialOnlyTakesNotes(t *testing.T) {
	f := start(t, nil)
	if err := policy.SettingsStore.Delete(t.Context(), f.g.host, policy.SharedKey); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		if f.say(stranger, ad, nil) {
			t.Error("试运行时不能拦下消息")
		}
		f.at = f.at.Add(time.Hour)
	}
	f.expect()
	if len(f.room.Posts()) != 0 {
		t.Error("试运行时不通知")
	}
	// 记录里看得出正式开始后会怎么罚。
	var actions []string
	for _, e := range f.cases() {
		if e.Value.State != record.Trial {
			t.Errorf("应是试运行：%+v", e.Value)
		}
		actions = append(actions, e.Value.Action)
	}
	if !slices.Equal(actions, []string{record.Hold, record.Hold, record.Mute, record.Delete}) {
		t.Errorf("应逐步加重：%v", actions)
	}
	// 正式开始以后从头算，不翻旧账。
	set := policy.Defaults()
	set.Enforce = true
	if err := policy.SettingsStore.Put(t.Context(), f.g.host, policy.SharedKey, set); err != nil {
		t.Fatal(err)
	}
	f.say(stranger, ad, nil)
	f.expect("delete 5")
}

func TestSteps(t *testing.T) {
	f := start(t, nil)
	if !f.say(stranger, ad, nil) {
		t.Fatal("应拦下广告")
	}
	f.expect("delete 1")
	if len(f.room.Posts()) != 0 {
		t.Error("只删消息时不打扰管理员")
	}
	// 一口气发几条只算一次。
	f.say(stranger, ad, nil)
	f.say(stranger, ad, nil)
	f.expect("delete 1", "delete 2", "delete 3")
	f.at = f.at.Add(time.Hour)
	f.say(stranger, ad, nil)
	f.at = f.at.Add(25 * time.Hour)
	f.say(stranger, ad, nil)
	want := []string{"delete 1", "delete 2", "delete 3", "delete 4", "delete 5"}
	f.expect(want...)
	posts := f.room.Posts()
	if len(posts) != 2 || posts[0].Person != owner.ID || posts[1].Person != helper.ID || !strings.Contains(posts[0].Text, "等管理员处理") {
		t.Fatalf("同一个人已有高危待办，不重复提报；应私聊告诉两个管理员：%+v", posts)
	}
	var ban string
	for _, row := range posts[0].Buttons {
		for _, b := range row {
			if b.Text == "封禁" {
				ban = b.Data
			}
		}
	}
	if out := f.pressPost(posts[0], stranger, ban); !out.Alert {
		t.Fatalf("别人不能点：%+v", out)
	}
	if out := f.pressPost(posts[0], owner, ban); !strings.Contains(out.Toast, "确认卡片") {
		t.Fatalf("封禁须再次确认：%+v", out)
	}
	f.expect(want...)
	q := f.confirmPost()
	if out := f.pressPost(q, owner, q.Buttons[0][0].Data); out.Toast != "已封禁" {
		t.Fatalf("确认后应封禁：%+v", out)
	}
	want = append(want, "ban telegram:50 0")
	f.expect(want...)
	for _, p := range f.room.Posts()[:2] {
		if !strings.Contains(p.Text, "已封禁") || !strings.Contains(p.Text, "处理的人：群主") || p.Buttons[0][0].Text != "撤销" {
			t.Errorf("两张卡片都要改：%+v", p)
		}
	}
	// 另一个管理员点旧按钮，只告诉他已经处理过。
	if out := f.pressPost(posts[1], helper, ban); !strings.Contains(out.Toast, "已经处理过了") {
		t.Errorf("应说处理过了：%+v", out)
	}
	f.expect(want...)
	if out := f.pressPost(posts[1], helper, strings.Replace(ban, ":ban:", ":undo:", 1)); out.Toast != "已经撤销" {
		t.Errorf("应撤销：%+v", out)
	}
	f.expect(append(want, "unban telegram:50 0")...)
	who, _, _ := policy.People.Get(t.Context(), f.g.host, f.cases()[0].Value.PersonKey(stranger.ID))
	if len(who.Strikes) != 2 {
		t.Errorf("撤销的那一次不再算：%+v", who)
	}
}

func TestWhoIsLeftAlone(t *testing.T) {
	f := start(t, nil)
	bot := plugin.ChatPerson{ID: "telegram:9", Automated: true}
	f.say(owner, ad, nil)
	f.say(bot, ad, nil)
	f.expect()
	// 名单过时，消息里没说他是管理员。
	f.say(plugin.ChatPerson{ID: helper.ID, Name: helper.Name}, ad, nil)
	f.expect()
	// 查不到时也不动手。
	f.room.Fail = func(method string) error {
		if method == plugin.MethodHostChatPeople {
			return errors.New("连不上")
		}
		return nil
	}
	f.say(stranger, ad, nil)
	f.expect()
	f.room.Fail = nil
	// 插件刚装上，聊天记录里早就有的人算老成员。
	veteran := plugin.ChatPerson{ID: "telegram:60", Name: "老张"}
	for i := range 25 {
		f.room.Put(plugin.ChatMessage{ID: fmt.Sprint("old", i), Sender: veteran, Text: "早", SentAt: f.at.Add(-10*24*time.Hour + time.Duration(i)*time.Hour).Unix()})
	}
	f.say(veteran, ad, nil)
	f.expect()
	// 没说几句的还不算。
	half := plugin.ChatPerson{ID: "telegram:61"}
	f.room.Put(plugin.ChatMessage{ID: "half", Sender: half, SentAt: f.at.Add(-10 * 24 * time.Hour).Unix()})
	f.say(half, ad, nil)
	f.expect("delete 6")
	// 放行的人。
	id := f.cases()[0].Key
	if _, err := f.g.review.Decide(t.Context(), id, record.Trust, "后台", nil); err != nil {
		t.Fatal(err)
	}
	f.say(half, ad, nil)
	f.expect("delete 6")
	// 不管的群。
	set := policy.Defaults()
	set.Off, set.Enforce = true, true
	if err := policy.SettingsStore.Put(t.Context(), f.g.host, telegram.Group{SiteID: f.room.SiteID, GroupID: f.room.RoomID}.Key(), set); err != nil {
		t.Fatal(err)
	}
	f.say(stranger, ad, nil)
	f.expect("delete 6")
}

func TestEditedAndAlbum(t *testing.T) {
	f := start(t, nil)
	if f.say(stranger, "大家好", nil) {
		t.Fatal("正常的话不能拦")
	}
	f.next--
	if !f.say(stranger, ad, func(m *plugin.ChatMessage) { m.Edited = true }) {
		t.Error("改成广告也要拦")
	}
	f.expect("delete 1")
	album := func(m *plugin.ChatMessage) {
		m.Album = "a"
		m.Attachments = []plugin.Attachment{{Kind: plugin.AttachImage}}
	}
	f.say(stranger, "", album)
	f.say(stranger, ad, album)
	if !f.say(stranger, "", album) {
		t.Error("同一个相册后面的也要删")
	}
	f.expect("delete 1", "delete 3,2", "delete 4")
}

func TestChannelSender(t *testing.T) {
	f := start(t, func(s *policy.Settings) { s.Steps = [3]string{record.Mute, record.Mute, record.Ban} })
	masked := plugin.ChatPerson{ID: "telegram:-1005", Name: "某频道"}
	for range 3 {
		f.say(masked, ad, nil)
		f.at = f.at.Add(time.Hour)
	}
	f.expect("delete 1", "delete 2", "delete 3")
	if c := f.cases()[0].Value; c.Action != record.Ban || c.State != record.Waiting {
		t.Fatalf("频道封禁也要管理员确认：%+v", c)
	}
}

func TestPictures(t *testing.T) {
	var asked int
	f := start(t, func(s *policy.Settings) { s.Pictures = 1 })
	started := make(chan struct{}, 1)
	f.room.Fail = func(method string) error {
		if method == plugin.MethodHostChatMedia {
			started <- struct{}{}
		}
		return nil
	}
	looked := func() {
		t.Helper()
		ctx, stop := context.WithTimeout(t.Context(), 3*time.Second)
		defer stop()
		awaitSignal(t, ctx, started)
		awaitPicture(t, ctx, f.g.looks)
	}
	f.room.Next = func(_ context.Context, method string, raw json.RawMessage) (any, error) {
		var in plugin.HostGenerateParams
		if err := json.Unmarshal(raw, &in); err != nil || method != plugin.MethodHostGenerate || len(in.Images) != 1 || in.SiteID != "site" {
			return nil, errors.New("请求不对")
		}
		asked++
		return plugin.Result{Text: "```json\n{\"text\":\"兼职日结 加微信 money8888\"}\n```"}, nil
	}
	f.room.Files = map[string][]byte{"qr": qrImage(t, "https://u.wechat.com/abc"), "text": qrImage(t, "https://github.com/a/b")}
	photo := func(ref string) func(*plugin.ChatMessage) {
		return func(m *plugin.ChatMessage) { m.Attachments = []plugin.Attachment{{Kind: plugin.AttachImage, Ref: ref}} }
	}
	f.say(stranger, "", photo("qr"))
	looked()
	f.expect("delete 1")
	if asked != 0 {
		t.Error("二维码不用模型")
	}
	f.at = f.at.Add(time.Hour)
	f.say(stranger, "", photo("text"))
	looked()
	f.expect("delete 1", "delete 2")
	if c := f.cases()[0].Value; c.Person.ID != stranger.ID || c.State != record.Waiting || c.Action != record.Mute || c.Hours != 24 {
		t.Fatalf("读图识别的第二条广告也要等管理员确认长期禁言：%+v", c)
	}
	// 今天读够了。
	other := plugin.ChatPerson{ID: "telegram:51"}
	f.say(other, "", photo("text"))
	looked()
	if asked != 1 {
		t.Errorf("每天只读 1 张，读了 %d 张", asked)
	}
	// 重新启动也不会重新算，过了一天才行。
	again := New()
	again.host, again.models, again.now = f.g.host, true, f.g.now
	set, group := policy.Settings{Pictures: 1}, telegram.Group{SiteID: f.room.SiteID, GroupID: f.room.RoomID}
	picture := func() look.Picture {
		path := filepath.Join(t.TempDir(), "a.png")
		if err := os.WriteFile(path, f.room.Files["text"], 0o600); err != nil {
			t.Fatal(err)
		}
		p, err := look.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}()
	if got := again.read(t.Context(), set, group, picture); got != "" || asked != 1 {
		t.Errorf("重新启动以后又读了：%q %d", got, asked)
	}
	f.at = f.at.Add(24 * time.Hour)
	if got := again.read(t.Context(), set, group, picture); got == "" || asked != 2 {
		t.Errorf("第二天应能再读：%q %d", got, asked)
	}
}

func qrImage(t *testing.T, text string) []byte {
	t.Helper()
	img, err := qrcode.NewQRCodeWriter().Encode(text, gozxing.BarcodeFormat_QR_CODE, 300, 300, nil)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestJoinCheck(t *testing.T) {
	f := start(t, func(s *policy.Settings) { s.Check = true })
	join := func(p, by plugin.ChatPerson) {
		t.Helper()
		if err := f.Member(t.Context(), f.room, plugin.MemberParams{Change: plugin.MemberJoined, Person: p, By: by}); err != nil {
			t.Fatal(err)
		}
	}
	join(stranger, stranger)
	f.expect("mute telegram:50 1200")
	post := f.room.Posts()[0]
	button := post.Buttons[0][0].Data
	if out, _ := f.Press(t.Context(), f.room, post.MessageID, helper, button); out.Toast != "这是给新来的人点的" {
		t.Errorf("别人点了没用：%+v", out)
	}
	f.expect("mute telegram:50 1200")
	if out, _ := f.Press(t.Context(), f.room, post.MessageID, stranger, button); out.Toast != "好了，可以说话了" || !f.room.Posts()[0].Deleted {
		t.Errorf("应通过：%+v", out)
	}
	want := []string{"mute telegram:50 1200", "unmute telegram:50 0"}
	f.expect(want...)
	f.at = f.at.Add(time.Hour)
	f.g.expire(t.Context())
	f.expect(want...)

	// 到时间没有点先解除验证禁言、移除提示，只提交管理员待办。
	late := plugin.ChatPerson{ID: "telegram:52", Name: "慢吞吞"}
	join(late, late)
	f.at = f.at.Add(4 * time.Minute)
	f.g.expire(t.Context())
	want = append(want, "mute telegram:52 1200")
	f.expect(want...)
	f.at = f.at.Add(2 * time.Minute)
	f.g.expire(t.Context())
	want = append(want, "unmute telegram:52 0")
	f.expect(want...)
	if c := f.cases()[0].Value; c.Kind != record.KindCheck || c.State != record.Waiting || c.Action != record.Kick || c.Person.ID != late.ID {
		t.Fatalf("验证超时只应留下待确认的移出建议：%+v", c)
	}
	if !f.room.Posts()[1].Deleted {
		t.Error("应删掉提示")
	}
	// 管理员拉进来的不用点。
	join(plugin.ChatPerson{ID: "telegram:53"}, owner)
	f.expect(want...)
	// 发不出按钮时不能把人关着。
	f.room.Fail = func(method string) error {
		if method == plugin.MethodHostChatSend {
			return plugintest.Refused("没有权限")
		}
		return nil
	}
	_ = f.Member(t.Context(), f.room, plugin.MemberParams{Change: plugin.MemberJoined, Person: plugin.ChatPerson{ID: "telegram:54"}, By: plugin.ChatPerson{ID: "telegram:54"}})
	f.expect(append(want, "mute telegram:54 1200", "unmute telegram:54 0")...)
}

func TestJoinNotice(t *testing.T) {
	f := start(t, nil)
	for id, name := range []string{"小明", "加V领福利"} {
		if err := f.Member(t.Context(), f.room, plugin.MemberParams{Change: plugin.MemberAnnounced, Person: plugin.ChatPerson{ID: fmt.Sprint("telegram:", 70+id), Name: name}, MessageID: fmt.Sprint(id)}); err != nil {
			t.Fatal(err)
		}
	}
	f.expect("delete 1")
	if list := f.cases(); len(list) != 1 || list[0].Value.Kind != record.KindName {
		t.Errorf("应记下来：%+v", list)
	}
}

func TestReportWithoutReply(t *testing.T) {
	for _, enforce := range []bool{false, true} {
		f := start(t, func(s *policy.Settings) {
			s.Enforce = enforce
			s.Steps[0] = record.Ban
			s.Words = []string{"report"}
		})
		m := plugin.ChatMessage{ID: "1", Sender: stranger, Text: "/report@Group_reborn_bot"}
		hook, err := f.Message(t.Context(), f.room, m)
		if err != nil || hook.Handled {
			t.Fatalf("没有回复也应进入用法提示：%v %v", hook, err)
		}
		out, err := f.Say(t.Context(), f.room, m, "report", "")
		if err != nil || !strings.Contains(out.Text, "没有提交举报") || !strings.Contains(out.Text, "回复") {
			t.Fatalf("应告诉发命令的人没有提交：%+v %v", out, err)
		}
		f.expect()
		if len(f.cases()) != 0 || len(f.room.Posts()) != 0 {
			t.Fatal("没有指定原消息，不能记案或发给管理员")
		}
	}
}

func TestReportBeforeCommand(t *testing.T) {
	f := start(t, func(s *policy.Settings) {
		s.Steps[0] = record.Ban
		s.Words = []string{"report"}
	})
	reporter := plugin.ChatPerson{ID: "telegram:80", Name: stranger.Name}
	f.room.Put(plugin.ChatMessage{ID: "original", Sender: stranger, Text: "原消息"})
	for _, text := range []string{"/report", "/report@mofu_bot", "@mofu_bot /report"} {
		if f.say(reporter, text, func(m *plugin.ChatMessage) { m.ReplyTo = "original" }) {
			t.Fatalf("举报在命令执行前被拦下：%s，%v", text, f.did())
		}
	}
	f.expect()
	if got := f.order(reporter, "report", "", "original"); got != reportReceipt {
		t.Fatal(got)
	}
	list := f.cases()
	if len(list) != 1 || list[0].Value.State != record.Waiting || list[0].Value.Person.ID != stranger.ID {
		t.Fatalf("同名时也只能登记原消息的发送者：%+v", list)
	}
	for _, command := range []string{"report", "ban", "mute", "kick"} {
		if got := f.order(owner, command, "", "2"); !strings.Contains(got, "原消息") {
			t.Fatalf("回复举报命令发 /%s 应要求重新选择原消息：%s", command, got)
		}
	}
	f.expect()
	if posts := f.room.Posts(); len(posts) != 2 || !strings.Contains(posts[0].Text, "被举报人：") || !strings.Contains(posts[0].Text, stranger.ID) {
		t.Fatalf("私信应写明被举报人的编号且不重复发卡：%+v", posts)
	}
}

func TestReportCannotTargetSelf(t *testing.T) {
	f := start(t, nil)
	f.say(stranger, "自己的消息", nil)
	if got := f.order(stranger, "report", "", "1"); !strings.Contains(got, "自己") {
		t.Fatal(got)
	}
	if len(f.cases()) != 0 || len(f.room.Posts()) != 0 {
		t.Fatal("自举报不能产生可处罚的记录或按钮")
	}
	f.expect()
}

func TestReportDoesNotHideAds(t *testing.T) {
	for _, tc := range []struct {
		text   string
		change func(*plugin.ChatMessage)
	}{
		{"/report " + ad, nil},
		{"/reporter " + ad, nil},
		{"/report", func(m *plugin.ChatMessage) { m.Links = []string{"https://t.me/+abcdef"} }},
		{"/report", func(m *plugin.ChatMessage) { m.Forward = &plugin.ChatForward{Name: "转发"} }},
		{"/report", func(m *plugin.ChatMessage) { m.Attachments = []plugin.Attachment{{Kind: plugin.AttachFile, Name: ad}} }},
	} {
		f := start(t, func(s *policy.Settings) { s.NewLinks = true })
		f.say(stranger, tc.text, tc.change)
		f.expect("delete 1")
	}
}

func TestReport(t *testing.T) {
	f := start(t, func(s *policy.Settings) { s.Enforce = false; s.Tell = policy.TellNone })
	f.say(stranger, "大家来看我的好东西", nil)
	reporter := plugin.ChatPerson{ID: "telegram:80", Name: "热心人"}
	if got := f.order(reporter, "report", "", ""); !strings.Contains(got, "回复") {
		t.Errorf("应说明用法：%s", got)
	}
	for range 2 {
		if got := f.order(reporter, "report", "", "1"); got != reportReceipt {
			t.Errorf("应收下举报：%s", got)
		}
	}
	posts := f.room.Posts()
	if len(posts) != 2 || posts[0].Person != owner.ID || !strings.Contains(posts[0].Text, "大家来看") || strings.Contains(posts[0].Text, "热心人") {
		t.Fatalf("同一条只告诉管理员一次且不附带举报人：%+v", posts)
	}
	var ban string
	for _, row := range posts[0].Buttons {
		for _, b := range row {
			if b.Text == "封禁" {
				ban = b.Data
			}
		}
	}
	// 管理员亲手点并确认的，试运行时也执行。
	if out := f.pressPost(posts[0], owner, ban); !strings.Contains(out.Toast, "确认卡片") {
		t.Fatalf("应先确认：%+v", out)
	}
	f.expect()
	q := f.confirmPost()
	if out := f.pressPost(q, owner, q.Buttons[0][0].Data); out.Toast != "已封禁" {
		t.Fatalf("确认后应封禁：%+v", out)
	}
	f.expect("ban telegram:50 0")
	f.room.Put(plugin.ChatMessage{ID: "m", Sender: owner, Text: "我是群主"})
	if got := f.order(reporter, "report", "", "m"); !strings.Contains(got, "不用举报") {
		t.Errorf("不能举报管理员：%s", got)
	}
}

func TestReportFallsBackToRoom(t *testing.T) {
	f := manualRoom(t, "", nil, func(method string, raw json.RawMessage) error {
		if method != plugin.MethodHostChatSend {
			return nil
		}
		var in plugin.ChatSendParams
		if err := json.Unmarshal(raw, &in); err != nil {
			return err
		}
		// 两个管理员都收不到私信。
		if in.Person != "" {
			return plugintest.Refused("没有找机器人说过话")
		}
		return nil
	})
	f.say(stranger, "嗯", nil)
	f.order(plugin.ChatPerson{ID: "telegram:80", Name: "热心人"}, "report", "", "1")
	posts := f.room.Posts()
	if len(posts) != 1 || posts[0].Person != "" || strings.Contains(posts[0].Text, "热心人") {
		t.Fatalf("应发在群里，不说是谁举报的：%+v", posts)
	}
}

func TestCommands(t *testing.T) {
	kicked := plugin.ChatPerson{ID: "telegram:51", Name: "被踢的人"}
	f := manualRoom(t, "", func(id string) (plugin.ChatPerson, error) {
		for _, p := range [...]plugin.ChatPerson{owner, helper, stranger, kicked} {
			if p.ID == id {
				return p, nil
			}
		}
		return plugin.ChatPerson{}, nil
	}, nil)
	f.say(stranger, "嗯", nil)
	if got := f.order(stranger, "ban", "", "1"); got != telegram.AdminsOnly {
		t.Errorf("别人不能用：%s", got)
	}
	f.expect()
	if got := f.order(owner, "mute", "2h 刷屏", "1"); !strings.HasPrefix(got, "已把 路人 禁言 2 小时。") {
		t.Error(got)
	}
	f.at = f.at.Add(time.Millisecond)
	if got := f.order(owner, "mute", "@PASSER 30分钟", ""); !strings.HasPrefix(got, "已把 路人 禁言 30 分钟。") {
		t.Error(got)
	}
	f.at = f.at.Add(time.Millisecond)
	f.room.Put(plugin.ChatMessage{ID: "kick", Sender: kicked, Text: "在"})
	if got := f.confirmOrder(owner, "kick", "", "kick"); !strings.HasPrefix(got, "已把 被踢的人 移出群。") {
		t.Error(got)
	}
	f.at = f.at.Add(time.Millisecond)
	if got := f.confirmOrder(owner, "ban", "@passer", ""); !strings.HasPrefix(got, "已把 路人 封禁。") {
		t.Error(got)
	}
	want := []string{"mute telegram:50 7200", "mute telegram:50 1800", "kick telegram:51 0", "ban telegram:50 0"}
	f.expect(want...)
	if got := f.order(helper, "pardon", "@passer", ""); !strings.Contains(got, "解除") {
		t.Error(got)
	}
	f.expect(append(want, "unban telegram:50 0", "unmute telegram:50 0")...)
	for _, e := range f.cases() {
		if e.Value.Action != record.Kick && e.Value.State != record.Undone {
			t.Errorf("记录也要改成撤销：%+v", e.Value)
		}
	}
	f.room.Put(plugin.ChatMessage{ID: "boss", Sender: owner, Text: "在"})
	for args, reply := range map[string]string{"": "boss", "@nobody": "", "随便": "", "7d": "没有这条"} {
		if got := f.order(helper, "ban", args, reply); strings.HasPrefix(got, "已把") {
			t.Errorf("%q %q 不应处罚：%s", args, reply, got)
		}
	}
	f.expect(append(want, "unban telegram:50 0", "unmute telegram:50 0")...)
}

// 插件没见他说过话也能封禁；清除历史消息后，仍能按处罚里的编号解除。
func TestPardonSomeoneNeverSeen(t *testing.T) {
	early := plugin.ChatPerson{ID: "telegram:55", Name: "早就在的人", Username: "early"}
	var f *fake
	f = manualRoom(t, "", func(id string) (plugin.ChatPerson, error) {
		switch id {
		case owner.ID:
			return owner, nil
		case early.ID:
			if len(f.room.Actions()) == 0 {
				return early, nil
			}
		}
		return plugin.ChatPerson{}, nil
	}, nil)
	f.room.Put(plugin.ChatMessage{ID: "before", Sender: early, Text: "装插件以前说的", SentAt: f.at.Add(-time.Hour).Unix()})
	if got := f.confirmOrder(owner, "ban", "", "before"); !strings.Contains(got, "/pardon "+early.ID) {
		t.Fatal(got)
	}
	if got := f.order(owner, "pardon", "@early", ""); !strings.Contains(got, "Telegram 编号") {
		t.Fatalf("旧用户名不应直接解除处罚：%s", got)
	}
	if got := f.order(owner, "pardon", "telegram:999", ""); !strings.Contains(got, "没有该编号") {
		t.Fatalf("只能按本群已有记录的编号解除：%s", got)
	}
	f.expect("ban telegram:55 0")
	if got := f.order(owner, "pardon", early.ID, ""); !strings.Contains(got, "解除封禁成功") {
		t.Fatal(got)
	}
	f.expect("ban telegram:55 0", "unban telegram:55 0")
}

func TestFailureIsLogged(t *testing.T) {
	f := start(t, nil)
	f.room.Fail = func(method string) error {
		if method == plugin.MethodHostChatModerate {
			return plugintest.Refused("Telegram：机器人不是群管理员，或没有这项权限")
		}
		return nil
	}
	if f.say(stranger, ad, nil) {
		t.Error("没删掉就不能说处理了")
	}
	if c := f.cases()[0].Value; c.State != record.Failed || !strings.Contains(c.Note, "没有这项权限") {
		t.Errorf("应记下原因：%+v", c)
	}
}

func TestDeleteFailsButMuteWorks(t *testing.T) {
	f := start(t, func(s *policy.Settings) { s.Steps[0], s.MuteHours = record.Mute, 1 })
	calls := 0
	f.room.Fail = func(method string) error {
		if method == plugin.MethodHostChatModerate {
			if calls++; calls == 1 {
				return plugintest.Refused("超过 48 小时")
			}
		}
		return nil
	}
	if f.say(stranger, ad, nil) {
		t.Error("没删掉就不能说处理了")
	}
	if c := f.cases()[0].Value; c.State != record.Done || !strings.Contains(c.Note, "没有删掉") {
		t.Errorf("应说明消息还在：%+v", c)
	}
}

func TestWatch(t *testing.T) {
	g := New()
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { g.Watch(ctx); close(done) }()
	stop()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("没有启动时也要能停下")
	}
}

func TestTidy(t *testing.T) {
	f := start(t, nil)
	f.say(stranger, ad, nil)
	f.at = f.at.Add((keepPeople + 1) * 24 * time.Hour)
	f.g.tidy(t.Context())
	if len(f.cases()) != 0 {
		t.Error("太久以前的记录要去掉")
	}
	if _, found, _ := policy.People.Get(t.Context(), f.g.host, telegram.Group{SiteID: "site", GroupID: f.room.RoomID}.PersonKey(stranger.ID)); found {
		t.Error("很久没见的人要忘掉")
	}
}

func TestScreens(t *testing.T) {
	f := start(t, func(s *policy.Settings) { s.MuteHours = 12 })
	f.say(stranger, ad, nil)
	f.at = f.at.Add(time.Hour)
	f.say(stranger, ad, nil)
	admin := plugin.Viewer{Audience: plugin.ForAdmin}
	key := telegram.Group{SiteID: f.room.SiteID, GroupID: f.room.RoomID}.Key()
	open := func(lang, path string, query map[string]string) string {
		t.Helper()
		v, err := f.Open(t.Context(), plugin.UIRequest{UI: "desk", Viewer: admin, Lang: lang, Route: plugin.Route{Path: path, Query: query}})
		if err != nil {
			t.Fatalf("%s %s：%v", lang, path, err)
		}
		raw, _ := json.Marshal(v)
		return string(raw)
	}
	act := func(action string, args, form map[string]any) ui.Reply {
		t.Helper()
		out, err := f.Act(t.Context(), plugin.UIRequest{UI: "desk", Viewer: admin, Lang: "zh", Action: action, Args: args, Form: form})
		if err != nil {
			t.Fatalf("%s：%v", action, err)
		}
		return out
	}
	for _, lang := range []string{"zh", "en", "ja"} {
		for _, path := range []string{"/", "/rules", "/people", "/try"} {
			open(lang, path, nil)
		}
	}
	if v := open("en", "/", nil); strings.Contains(v, "已") || !strings.Contains(v, "mute 12h") {
		t.Errorf("英文界面里不应有中文说明：%s", v)
	}
	if v := open("zh", "/", map[string]string{"group": key, "state": record.Done}); !strings.Contains(v, "已禁言 12 小时") || !strings.Contains(v, "撤销") {
		t.Errorf("应列出处罚：%s", v)
	}
	if v := open("zh", "/", map[string]string{"group": "site|别的群"}); strings.Contains(v, "路人") {
		t.Error("应只看这个群")
	}
	if out := act("decide", map[string]any{"id": f.cases()[0].Key, "action": record.Undo}, nil); !out.Reload || out.Toast.Text != "已撤销" {
		t.Errorf("应撤销：%+v", out)
	}
	if out := act("decide", map[string]any{"id": f.cases()[0].Key, "action": record.Undo}, nil); !strings.Contains(out.Toast.Text, "处理过") {
		t.Errorf("不能撤销两次：%+v", out.Toast)
	}

	// 单独的规则和共用的互不影响。
	act("own", map[string]any{"group": key}, nil)
	act("enforce", map[string]any{"group": key, "on": false}, nil)
	form := map[string]any{
		"level": "strict", "words": "机场推荐\n/便宜.{0,3}节点/", "allow": "github.com", "new_hours": 48, "old_days": 7, "old_messages": 20, "new_links": true, "step1": record.Mute, "step2": record.Kick, "step3": record.Ban,
		"mute_hours": 12, "forget_days": 30, "tell": policy.TellRoom, "check": true, "check_minutes": 3, "check_keep": "keep", "notices": policy.NoticeAll, "pictures": 0,
	}
	if out := act("save", map[string]any{"group": key}, form); len(out.Errors) > 0 || !out.Reload {
		t.Fatalf("应保存：%+v", out)
	}
	set, own, _ := policy.Read(t.Context(), f.g.host, telegram.ParseGroup(key))
	if !own || set.Enforce || !set.CheckKeep || !set.NewLinks || set.MuteHours != 12 || len(set.Words) != 2 || set.Steps != [3]string{record.Mute, record.Kick, record.Ban} {
		t.Errorf("保存的不对：%+v", set)
	}
	if set, _, _ := policy.Read(t.Context(), f.g.host, telegram.Group{}); !set.Enforce || set.Level != "normal" {
		t.Errorf("共用的规则不能变：%+v", set)
	}
	open("zh", "/rules", map[string]string{"group": key})
	form["words"], form["mute_hours"], form["step1"] = "/(/", 0, "nuke"
	if out := act("save", map[string]any{"group": key}, form); out.Errors["words"] == "" || out.Errors["mute_hours"] == "" || out.Errors["step1"] == "" {
		t.Errorf("应说哪里不对：%+v", out.Errors)
	}
	act("share", map[string]any{"group": key}, nil)
	if _, own, _ := policy.Read(t.Context(), f.g.host, telegram.ParseGroup(key)); own {
		t.Error("应改回共用的规则")
	}
	if out := act("try", nil, map[string]any{"text": ad, "new": true}); len(out.Ops) != 1 {
		t.Errorf("应说结果：%+v", out)
	}
	if list, err := f.Health(t.Context()); err != nil || len(list) != 1 || !list[0].OK {
		t.Errorf("权限检查不符：%+v %v", list, err)
	}
}
