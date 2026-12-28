package main

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/plugintest"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/follow"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
)

var errShy = plugintest.Refused("他还没有找过机器人")

func (b *bench) last() plugin.ChatSendParams { return b.group.sent[len(b.group.sent)-1] }

// tap 点最近一张卡片上写着 text 的按钮。
func (b *bench) tap(card string, buttons [][]plugin.ChatButton, who, text string, manage bool) string {
	b.Helper()
	for _, x := range slices.Concat(buttons...) {
		if x.Text == text {
			if len(x.Data) > 48 {
				b.Errorf("按钮的数据太长：%q", x.Data)
			}
			out, err := b.Press(b.T.Context(), b.room, card, plugin.ChatPerson{ID: "telegram:" + who, Name: who, Manage: manage}, x.Data)
			if err != nil {
				b.Fatal(err)
			}
			b.desk.Wait()
			b.track.Wait()
			return out.Toast
		}
	}
	b.Fatalf("没有按钮 %q：%+v", text, buttons)
	return ""
}

func (b *bench) edited() plugin.ChatEditParams { return b.group.edits[len(b.group.edits)-1] }

func TestBrowse(t *testing.T) {
	b := setup(t)
	for n := 20; n < 27; n++ {
		b.hub.issues = append(b.hub.issues, gh.Issue{Number: n, Title: "旧的 " + strconv.Itoa(n), State: "open"})
	}
	b.hub.issues[0].Body = "### 现象\n\n![](https://x) 节点 vless://a@b:1 <!-- mofubot-issue: x -->\n\n_No response_"
	if got := b.command(said(1, "张三三", "/issues")); got != "" {
		t.Fatal(got)
	}
	card := "901"
	first := b.last()
	if first.ReplyTo != "1" || strings.Count(first.Text, "\n#") != 5 {
		t.Fatal(first.Text)
	}
	b.tap(card, first.Buttons, "王五五", "下一页", false)
	if e := b.edited(); e.MessageID != card || !strings.Contains(e.Text, "#26") {
		t.Fatal(e.Text)
	}
	b.tap(card, b.edited().Buttons, "王五五", "上一页", false)
	b.tap(card, b.edited().Buttons, "王五五", "#7", false)
	e := b.edited()
	if !strings.Contains(e.Text, "切换网络后断开连接") || strings.Contains(e.Text, "vless") || strings.Contains(e.Text, "mofubot-issue") || !strings.Contains(e.Text, "［图片］") {
		t.Fatal(e.Text)
	}

	// 不是管理员不能动。
	if got := b.tap(card, e.Buttons, "王五五", "已解决，关闭", false); !strings.Contains(got, "管理员") || b.hub.issues[0].State != "open" {
		t.Error(got)
	}
	b.tap(card, e.Buttons, "赵六六", "不处理，关闭", true)
	if v := b.hub.issues[0]; v.State != "closed" || v.Reason != "not_planned" {
		t.Errorf("%+v", v)
	}
	b.tap(card, b.edited().Buttons, "赵六六", "重新打开", true)
	if b.hub.issues[0].State != "open" {
		t.Error("没有重新打开")
	}

	// 评论先看再发，只有写的人能点。
	answer := said(3, "赵六六", "@somebody 请发日志，节点 vless://a@b:1")
	answer.ReplyTo = card
	if out, err := b.Message(t.Context(), b.room, answer); err != nil || out.Handled {
		t.Errorf("不是管理员的回复不该接：%v %v", out, err)
	}
	answer.Sender.Manage = true
	if out, err := b.Message(t.Context(), b.room, answer); err != nil || !out.Handled {
		t.Fatalf("%v %v", out, err)
	}
	b.track.Wait()
	e = b.edited()
	if len(b.hub.written()) != 0 || !strings.Contains(e.Text, "请发日志") || strings.Contains(e.Text, "vless") {
		t.Fatal(e.Text)
	}
	if got := b.tap(card, e.Buttons, "钱七七", "发表", true); !strings.Contains(got, "自己") {
		t.Error(got)
	}
	// 写进去了但没有回音，再点一次不能有两份。
	b.hub.lose = true
	b.tap(card, e.Buttons, "赵六六", "发表", true)
	if got := b.last().Text; !strings.Contains(got, "没有成功") || len(b.hub.written()) != 1 {
		t.Errorf("%s %q", got, b.hub.written())
	}
	b.tap(card, e.Buttons, "赵六六", "发表", true)
	if got := b.tap(card, e.Buttons, "赵六六", "发表", true); !strings.Contains(got, "已经发过") || len(b.hub.written()) != 1 {
		t.Errorf("%s %q", got, b.hub.written())
	}

	b.command(said(4, "张三三", "/issues 深色"))
	if got := b.last().Text; !strings.Contains(got, "#5") || strings.Contains(got, "#7") {
		t.Error(got)
	}
	b.act("rules", nil, map[string]any{"manage": false})
	b.command(said(5, "张三三", "/issues #7"))
	if got := b.last(); strings.Contains(got.Text, "群管理员回复") || len(got.Buttons) != 1 {
		t.Errorf("关掉以后不该有操作：%+v", got)
	}
	b.now = b.now.Add(8 * 24 * time.Hour)
	if got := b.tap(card, first.Buttons, "王五五", "下一页", false); !strings.Contains(got, "太旧") {
		t.Error(got)
	}
}

func TestTools(t *testing.T) {
	b := setup(t)
	who := plugin.Scope{SiteID: "s", Room: true, RoomID: room.RoomID}
	out, err := b.Tool(t.Context(), who, "github_issues", map[string]any{"query": "深色"})
	if err != nil || !strings.Contains(out.Text, "#5") {
		t.Error(out, err)
	}
	if out, err = b.Tool(t.Context(), who, "github_issue", map[string]any{"number": 7}); err != nil || !strings.Contains(out.Text, "切换网络") {
		t.Error(out, err)
	}
	who.RoomID = "telegram:-1002"
	if _, err = b.Tool(t.Context(), who, "github_issues", map[string]any{}); err == nil {
		t.Error("没有选仓库的群不能查")
	}
}

func (b *bench) check() []plugin.ChatSendParams {
	b.Helper()
	n := len(b.group.sent)
	if err := b.FireSchedule(b.T.Context(), plugin.ScheduleFireParams{ID: follow.ScheduleID}); err != nil {
		b.Fatal(err)
	}
	return b.group.sent[n:]
}

func TestTellsTheReporter(t *testing.T) {
	b := story(t)
	b.agree()
	id, form := complete(b, nil)
	b.act("submit", map[string]any{"id": id}, form)
	d := b.only()
	if d.State != issue.Posted {
		t.Fatal(d.Note)
	}
	if got := b.check(); len(got) != 0 {
		t.Fatalf("还没有进展：%+v", got)
	}

	at := func(m int) time.Time { return b.now.Add(time.Duration(m) * time.Minute) }
	v := &b.hub.issues[0]
	key := strconv.Itoa(v.Number)
	b.hub.talk = map[string][]gh.Issue{key: {
		{Body: "请发一下日志", User: gh.User{Login: "maintainer"}, Created: at(5)},
		{Body: "自动回复", User: gh.User{Login: "stale[bot]", Type: "Bot"}, Created: at(6)},
		{Body: "机器人发的", User: gh.User{Login: "mofu-bot"}, Created: at(7)},
	}}
	v.Comments, v.Updated = 3, at(7)
	b.now = at(10)
	got := b.check()
	if len(got) != 1 || got[0].Person != "telegram:张三三" || !strings.Contains(got[0].Text, "maintainer 说：请发一下日志") || strings.Contains(got[0].Text, "自动") || strings.Contains(got[0].Text, "机器人发的") {
		t.Fatalf("%+v", got)
	}
	if got = b.check(); len(got) != 0 {
		t.Errorf("说过的又说了一遍：%+v", got)
	}

	// 不能私聊时在群里说。
	b.group.shy = true
	v.State, v.Reason, v.Closed, v.Updated = "closed", "completed", b.now.Add(time.Minute), b.now.Add(time.Minute)
	b.now = b.now.Add(10 * time.Minute)
	if got = b.check(); len(got) != 1 || got[0].Person != "" || got[0].ReplyTo != "1" || !strings.Contains(got[0].Text, "<@telegram:张三三>") || !strings.Contains(got[0].Text, "已经解决") {
		t.Fatalf("%+v", got)
	}
	b.group.shy = false
	b.hub.releases = []gh.Release{
		{Tag: "v2.1", Published: b.now.Add(2 * time.Minute), Body: "修复 #" + key + "。", URL: "https://x/v2.1"},
		{Tag: "v2.0", Published: b.now.Add(time.Minute), Body: "别的 #" + key + "9", URL: "https://x/v2.0"},
		{Tag: "v1.9", Published: b.now.Add(-24 * time.Hour), Body: "#" + key, URL: "https://x/v1.9"},
	}
	b.now = b.now.Add(10 * time.Minute)
	if got = b.check(); len(got) != 1 || !strings.Contains(got[0].Text, "v2.1 的发行说明明确提到修复") {
		t.Fatalf("%+v", got)
	}
	if got = b.check(); len(got) != 0 {
		t.Errorf("%+v", got)
	}

	// 只有本人能关掉提醒。
	mute := b.last().Buttons
	if got := b.tap("x", mute, "李四四", "不再提醒", true); !strings.Contains(got, "只有反馈的人") {
		t.Error(got)
	}
	b.tap("x", mute, "张三三", "不再提醒", false)
	v.State, v.Updated = "open", b.now.Add(time.Hour)
	b.now = b.now.Add(2 * time.Hour)
	if got = b.check(); len(got) != 0 {
		t.Errorf("关掉以后还在提醒：%+v", got)
	}
}

// 仓库特别热闹时一次看不完，下次接着看，不会一直漏掉后面的。
func TestBusyRepository(t *testing.T) {
	b := story(t)
	b.agree()
	id, form := complete(b, nil)
	b.act("submit", map[string]any{"id": id}, form)
	mine := b.only().Number
	b.check()
	at := func(m int) time.Time { return b.now.Add(time.Duration(m) * time.Second) }
	for i := range b.hub.issues {
		if v := &b.hub.issues[i]; v.Number == mine {
			v.State, v.Reason, v.Closed, v.Updated = "closed", "completed", at(700), at(700)
		}
	}
	for n := range 650 {
		b.hub.issues = append(b.hub.issues, gh.Issue{Number: 1000 + n, State: "open", Updated: at(n + 1)})
	}
	b.now = b.now.Add(time.Hour)
	var got []plugin.ChatSendParams
	for range 3 {
		got = append(got, b.check()...)
	}
	if len(got) != 1 || !strings.Contains(got[0].Text, "已经解决") {
		t.Fatalf("%+v", got)
	}
	// 很久没有动静的，也不用每次都从头看起。
	b.now = b.now.Add(30 * 24 * time.Hour)
	b.check()
	b.check()
	if from, _ := time.Parse(time.RFC3339, b.hub.since); b.now.Sub(from) > time.Hour {
		t.Error("还在从很久以前看起：", b.hub.since)
	}
}

func TestSearchTermsAndTitles(t *testing.T) {
	b := setup(t)
	b.hub.issues[0].Title = "连不上 8.8.4.4 找 someone@example.com"
	b.command(said(1, "张三三", "/issues 连不上 vpn"))
	if !strings.Contains(b.hub.query, `"连不上" "vpn"`) {
		t.Error(b.hub.query)
	}
	b.command(said(2, "张三三", "/issues"))
	list := b.last().Text
	b.command(said(3, "张三三", "/issues 7"))
	out, err := b.Tool(t.Context(), plugin.Scope{SiteID: "s", Room: true, RoomID: room.RoomID}, "github_issues", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{list, b.last().Text, out.Text} {
		if !strings.Contains(text, "连不上") || strings.Contains(text, "8.8.4.4") || strings.Contains(text, "someone@") {
			t.Error("标题没有遮：", text)
		}
	}
}

// 仓库从这个群里去掉以后，旧卡片上的按钮不能再往下看。
func TestRemovedRepositoryStopsOldCards(t *testing.T) {
	b := setup(t)
	b.command(said(1, "张三三", "/issues"))
	list := b.last().Buttons
	b.act("rules", nil, map[string]any{"room:s|telegram:-1001": []any{}, "who": "everyone", "ask": true})
	n := len(b.group.edits)
	if got := b.tap("901", list, "张三三", "#7", false); !strings.Contains(got, "不用这个仓库") || len(b.group.edits) != n {
		t.Error(got)
	}
}

// 补充到早就解决的 issue 时，带着修复的新版也要告诉他；评论很多时一条也不漏。
func TestAddedToSolvedIssue(t *testing.T) {
	b := story(t)
	b.agree()
	id, _ := complete(b, nil)
	v := &b.hub.issues[0]
	v.State, v.Reason, v.Closed, v.Updated = "closed", "completed", b.now.Add(-time.Hour), b.now.Add(-time.Hour)
	b.act("submit", map[string]any{"id": id}, map[string]any{"title": "断开", "target": "7", "f:steps": "步骤"})
	if got := b.check(); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
	var talk []gh.Issue
	for n := range 100 {
		talk = append(talk, gh.Issue{Body: "自动", User: gh.User{Login: "x[bot]", Type: "Bot"}, Created: b.now.Add(time.Duration(n+1) * time.Second)})
	}
	b.hub.talk = map[string][]gh.Issue{"7": append(talk, gh.Issue{Body: "第 101 条", User: gh.User{Login: "maintainer"}, Created: b.now.Add(2 * time.Minute)})}
	v.Comments, v.Updated = 101, b.now.Add(2*time.Minute)
	b.hub.releases = []gh.Release{{Tag: "v3", Published: b.now.Add(3 * time.Minute), Body: "修复 #7", URL: "https://x/v3"}}
	b.now = b.now.Add(10 * time.Minute)
	if got := b.check(); len(got) != 1 || !strings.Contains(got[0].Text, "第 101 条") || !strings.Contains(got[0].Text, "v3 的发行说明明确提到修复") {
		t.Fatalf("%+v", got)
	}
}
