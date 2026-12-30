package main

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/plugintest"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/docs"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/follow"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/notice"
)

// look 到点看一遍，返回这次发出的消息。
func (b *bench) look() []plugin.ChatSendParams {
	b.Helper()
	n := len(b.group.sent)
	if err := b.FireSchedule(b.T.Context(), plugin.ScheduleFireParams{ID: notice.ScheduleID}); err != nil {
		b.Fatal(err)
	}
	return b.group.sent[n:]
}

func (b *bench) notify(where plugin.RoomRef, digest string, on ...any) {
	b.Helper()
	if out := b.act("notice", nil, map[string]any{"room": issue.Key(where), "repo": "o/app", "on": on, "digest": digest}); len(out.Errors) > 0 {
		b.Fatal(out.Errors)
	}
}

func TestBindTopicAndSubscribe(t *testing.T) {
	b := setup(t)
	topic := plugin.RoomRef{SiteID: room.SiteID, RoomID: room.RoomID + "/43"}
	b.group.extraRooms = []plugin.ChatRoom{{RoomRef: topic, Name: "更新", Platform: "Telegram"}}
	b.hub.releases = []gh.Release{{Tag: "v1", Published: b.now.Add(-time.Hour), Body: "旧版说明"}}
	settingsPage := b.page("/settings")
	if !strings.Contains(settingsPage, "更新 · 话题 #43") {
		t.Fatal("绑定页没有区分话题和群")
	}
	if strings.Contains(settingsPage, "正式版更新日志") {
		t.Fatal("仓库和群页面不应重复展示自动通知选项")
	}
	if noticesPage := b.page("/notices"); !strings.Contains(noticesPage, "预览最新正式版") {
		t.Fatal("通知页应包含版本预览按钮")
	}
	form := map[string]any{"repo": "o/app", "room": issue.Key(topic), "on": []any{issue.OnRelease}, "digest": "-1"}
	out := b.act("notice-preview", map[string]any{"kind": issue.OnRelease}, form)
	raw, err := json.Marshal(out.Ops)
	if err != nil || !strings.Contains(string(raw), "旧版说明") || strings.Contains(string(raw), "notice-resend") {
		t.Fatalf("订阅前应该能预览，但不能直接补发：%s，%v", raw, err)
	}
	s, err := b.desk.Settings(t.Context())
	if err != nil || len(s.Notices) != 0 || len(s.Rooms[issue.Key(topic)]) != 0 || len(b.group.sent) != 0 {
		t.Fatalf("预览不应保存或发送：%+v，%v", s, err)
	}
	if reply := b.act("bind", nil, map[string]any{"repo": "o/app", "room": issue.Key(topic)}); reply.Toast == nil || reply.To != "" {
		t.Fatalf("绑定群应留在设置页并提示成功：%+v", reply)
	}
	if reply := b.act("notice", map[string]any{"create": true}, form); !strings.HasPrefix(reply.To, "/notices/detail?") {
		t.Fatalf("未打开刚刚保存的订阅：%+v", reply)
	}
	s, err = b.desk.Settings(t.Context())
	if err != nil || len(s.Rooms[issue.Key(topic)]) != 1 || s.Rooms[issue.Key(topic)][0] != "o/app" || len(s.Notices) != 1 || s.Notices[0].Room != topic {
		t.Fatalf("绑定与订阅必须分别落到话题：%+v，%v", s, err)
	}
	if sent := b.look(); len(sent) != 0 {
		t.Fatalf("不应自动推送旧版本：%+v", sent)
	}
	b.now = b.now.Add(5 * time.Minute)
	b.hub.releases = []gh.Release{{Tag: "v2", Published: b.now}, {Tag: "v3-beta", Prerelease: true, Published: b.now}}
	if sent := b.look(); len(sent) != 1 || sent[0].Room != topic || !strings.Contains(sent[0].Text, "v2") || strings.Contains(sent[0].Text, "v3-beta") {
		t.Fatalf("只应向话题推送新正式版：%+v", sent)
	}
	for _, lang := range []string{"zh", "en", "ja"} {
		req := plugin.UIRequest{
			UI: "github", Lang: lang, Viewer: plugin.Viewer{Audience: plugin.ForAdmin},
			Route: plugin.Route{Path: "/notices/detail", Query: map[string]string{"key": issue.Key(topic) + "|o/app"}},
		}
		v, err := b.Open(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(v)
		if err != nil || !strings.Contains(string(raw), "v2") || !strings.Contains(string(raw), "#43") || strings.Contains(string(raw), "v3-beta") {
			t.Fatalf("%s 的通知记录和实际投递不一致：%s，%v", lang, raw, err)
		}
	}
}

func TestBindRejectsInvalidTargets(t *testing.T) {
	b := setup(t)
	other := plugin.RoomRef{SiteID: "s", RoomID: "other:123"}
	b.group.extraRooms = []plugin.ChatRoom{{RoomRef: other, Name: "另一个平台", Platform: "Other"}}
	for _, key := range []string{issue.Key(private), issue.Key(other), issue.Key(room) + "/404", ""} {
		out := b.act("bind", nil, map[string]any{"repo": "o/app", "room": key, "on": []any{issue.OnRelease}})
		if out.Errors["room"] == "" {
			t.Fatalf("不允许绑定 %q：%+v", key, out)
		}
	}
	s, err := b.desk.Settings(t.Context())
	if err != nil || len(s.Notices) != 0 || len(s.Rooms) != 1 || len(s.Rooms[issue.Key(room)]) == 0 {
		t.Fatalf("无效目标不应新增订阅或改变原有绑定：%+v，%v", s, err)
	}
}

func TestNews(t *testing.T) {
	b := setup(t)
	old := b.now.Add(-time.Hour)
	for i := range b.hub.issues {
		b.hub.issues[i].Created = old
	}
	b.hub.releases = []gh.Release{{Tag: "v1", Published: old, URL: "https://x/v1"}}
	b.hub.runs = []gh.Run{{Name: "CI", Conclusion: "failure", Updated: old}}
	b.notify(room, "-1", issue.OnRelease, issue.OnIssue)
	b.notify(private, "-1", issue.OnIssue, issue.OnPull, issue.OnFailure)
	if page := b.page("/notices"); !strings.Contains(page, "站长（私聊）") || !strings.Contains(page, "用户群 ← o/app") {
		t.Error(page)
	}
	if got := b.look(); len(got) != 0 {
		t.Fatalf("加上之前的不该补发：%+v", got)
	}

	b.now = b.now.Add(10 * time.Minute)
	at := b.now.Add(-time.Minute)
	b.hub.issues = append([]gh.Issue{
		{Number: 12, Title: "加一个主题", URL: "https://x/12", Created: at, User: gh.User{Login: "dev"}, Pull: &struct{}{}},
		{Number: 11, Title: "从 1.2.3.4 连不上", URL: "https://x/11", Created: at, User: gh.User{Login: "someone"}},
		{Number: 10, Title: "群里整理的", Body: issue.Mark + "a -->", URL: "https://x/10", Created: at, User: gh.User{Login: "mofu-bot"}},
	}, b.hub.issues...)
	b.hub.releases = append([]gh.Release{{Tag: "v2", Published: at, URL: "https://x/v2", Body: "## 修复\n- 断线"}}, b.hub.releases...)
	b.hub.runs = append([]gh.Run{
		{Name: "CI", Title: "再改", Conclusion: "failure", Updated: at.Add(time.Second), URL: "https://x/r2"},
		{Name: "CI", Title: "改坏了", Conclusion: "failure", Updated: at, URL: "https://x/r1"},
		{Name: "CI", Title: "复刻", Conclusion: "failure", Updated: at, URL: "https://x/r0", Event: "pull_request"},
	}, b.hub.runs...)
	got := b.look()
	if len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	text := got[0].Text
	if got[0].Room != room || !got[0].NoPreview || !strings.Contains(text, "正式版更新日志：v2") || !strings.Contains(text, "断线") || !strings.Contains(text, "#11") || !strings.Contains(text, "#10") || strings.Contains(text, "#12") || strings.Contains(text, "检查") {
		t.Error(text)
	}
	text = got[1].Text
	if got[1].Room != private || !strings.Contains(text, "#10") || !strings.Contains(text, "新 PR\n· #12") || !strings.Contains(text, "CI 失败了：改坏了") || strings.Contains(text, "再改") || strings.Contains(text, "复刻") || strings.Contains(text, "v2") {
		t.Error(text)
	}
	if got = b.look(); len(got) != 0 {
		t.Fatalf("说过的又说了一遍：%+v", got)
	}

	b.now = b.now.Add(10 * time.Minute)
	b.hub.runs = append([]gh.Run{{Name: "CI", Title: "修好", Conclusion: "success", Updated: b.now, URL: "https://x/r3"}}, b.hub.runs...)
	if got = b.look(); len(got) != 1 || !strings.Contains(got[0].Text, "CI 恢复了：修好") {
		t.Fatalf("%+v", got)
	}

	// 停机时跑了很多次，靠前的失败也不漏。
	b.now = b.now.Add(10 * time.Minute)
	b.hub.runs = append([]gh.Run{{Name: "CI", Title: "很早就坏了", Conclusion: "failure", Updated: b.now.Add(-5 * time.Minute)}}, b.hub.runs...)
	for range 150 {
		b.hub.runs = append([]gh.Run{{Name: "别的", Conclusion: "success", Updated: b.now}}, b.hub.runs...)
	}
	if got = b.look(); len(got) != 1 || !strings.Contains(got[0].Text, "CI 失败了：很早就坏了") {
		t.Fatalf("%+v", got)
	}

	b.act("unnotice", map[string]any{"key": issue.Key(private) + "|o/app"}, nil)
	b.now = b.now.Add(10 * time.Minute)
	b.hub.runs = append([]gh.Run{{Name: "CI", Conclusion: "failure", Updated: b.now}}, b.hub.runs...)
	if got = b.look(); len(got) != 0 {
		t.Errorf("去掉以后还在发：%+v", got)
	}

	// 全去掉以后再加上，中间的不补发。
	b.act("unnotice", map[string]any{"key": issue.Key(room) + "|o/app"}, nil)
	b.look()
	b.now = b.now.Add(10 * time.Minute)
	b.hub.issues = append([]gh.Issue{{Number: 13, Title: "没人看的时候", Created: b.now}}, b.hub.issues...)
	b.now = b.now.Add(10 * time.Minute)
	b.notify(room, "-1", issue.OnIssue)
	if got = b.look(); len(got) != 0 {
		t.Errorf("补发了没人要的时候的：%+v", got)
	}
	// 停机时攒了很多，一个也不漏。
	b.now = b.now.Add(time.Hour)
	for n := range 130 {
		b.hub.issues = append([]gh.Issue{{Number: 100 + n, Title: "新的", Created: b.now.Add(time.Duration(n) * time.Second)}}, b.hub.issues...)
	}
	if got = b.look(); len(got) != 1 || !strings.Contains(got[0].Text, "还有 125 个") {
		t.Errorf("%+v", got)
	}
	// 另一个地方后来才打开，不发打开之前的；一次发了很多版本时说还有几个。
	b.now = b.now.Add(time.Hour)
	for n := range 5 {
		b.hub.releases = append([]gh.Release{{Tag: "v9." + strconv.Itoa(n), Published: b.now, URL: "https://x/v9"}}, b.hub.releases...)
	}
	b.hub.issues = append([]gh.Issue{{Number: 900, Title: "刚才的", Created: b.now}}, b.hub.issues...)
	b.now = b.now.Add(time.Minute)
	b.notify(room, "-1", issue.OnIssue, issue.OnRelease)
	b.notify(private, "-1", issue.OnIssue, issue.OnRelease)
	b.now = b.now.Add(time.Minute)
	for n := range 5 {
		b.hub.releases = append([]gh.Release{{Tag: "v10." + strconv.Itoa(n), Published: b.now, URL: "https://x/v10"}}, b.hub.releases...)
	}
	b.now = b.now.Add(time.Minute)
	if got = b.look(); len(got) != 2 || !strings.Contains(got[0].Text, "#900") || strings.Contains(got[1].Text, "#900") || strings.Contains(got[0].Text+got[1].Text, "v9.") || !strings.Contains(got[1].Text, "还有 2 个版本") {
		t.Errorf("%+v", got)
	}
	if out := b.act("notice", nil, map[string]any{"room": issue.Key(room), "repo": "o/app", "digest": "-1"}); out.Errors["on"] == "" {
		t.Error("什么都不选不该保存")
	}
}

func TestReleaseNotesByChannel(t *testing.T) {
	b := setup(t)
	b.notify(room, "-1", issue.OnRelease)
	b.notify(private, "-1", issue.OnPrerelease)
	before := b.now.Add(-time.Minute)
	b.now = b.now.Add(time.Minute)
	const notes = "<!-- arkclash-release-notes -->\r\n### 新增功能\r\n- 支持分栏布局\r\n\r\n### 安装与升级\r\n- 保留原签名\r\n<details>\r\n<summary>技术明细</summary>\r\n提交记录\r\n</details>"
	b.hub.releases = []gh.Release{
		{Tag: "v0.7.1", Published: before},
		{Tag: "v0.7.6", Draft: true, Published: b.now},
		{Tag: "v0.7.5-beta.1", Prerelease: true, Published: b.now, Body: "内核测试", URL: "https://github.com/o/app/releases/tag/v0.7.5-beta.1"},
		{Tag: "v0.7.4", Published: b.now, Body: notes, URL: "https://github.com/o/app/releases/tag/v0.7.4"},
	}
	got := map[plugin.RoomRef]string{}
	for _, m := range b.look() {
		got[m.Room] += m.Text
	}
	for _, want := range []string{"正式版更新日志：v0.7.4", "新增功能", "保留原签名", "https://github.com/o/app/releases/tag/v0.7.4"} {
		if !strings.Contains(got[room], want) {
			t.Fatalf("群通知缺少 %q：%s", want, got[room])
		}
	}
	for _, hidden := range []string{"beta", "v0.7.1", "v0.7.6", "arkclash-release-notes", "提交记录", "<details>", "###"} {
		if strings.Contains(got[room], hidden) {
			t.Fatalf("群通知不应包含 %q：%s", hidden, got[room])
		}
	}
	if !strings.Contains(got[private], "测试版更新日志：v0.7.5-beta.1") || strings.Contains(got[private], "v0.7.4") {
		t.Fatal(got[private])
	}
	b.now = b.now.Add(time.Minute)
	b.notify(room, "-1", issue.OnRelease, issue.OnPrerelease)
	if got := b.look(); len(got) != 0 {
		t.Fatalf("新增渠道不应补发历史版本：%+v", got)
	}
	b.now = b.now.Add(time.Minute)
	b.hub.releases[1].Draft, b.hub.releases[1].Published = false, b.now
	if got := b.look(); len(got) != 1 || got[0].Room != room || !strings.Contains(got[0].Text, "v0.7.6") {
		t.Fatalf("草稿正式发布后应通知一次：%+v", got)
	}
}

func TestLongReleaseRetriesOnlyUnsentNotes(t *testing.T) {
	b := setup(t)
	b.notify(room, "-1", issue.OnRelease)
	b.now = b.now.Add(time.Minute)
	b.hub.releases = []gh.Release{{Tag: "v0.7.4", Published: b.now, Body: "新增功能\n" + strings.Repeat("- 优化连接稳定性\n", 450) + "安装与升级\n沿用原签名", URL: "https://github.com/o/app/releases/tag/v0.7.4"}}
	b.group.failSend = func(in plugin.ChatSendParams) bool { return strings.Contains(in.Text, "沿用原签名") }
	if err := b.FireSchedule(t.Context(), plugin.ScheduleFireParams{ID: notice.ScheduleID}); err == nil || len(b.group.sent) != 1 || !strings.Contains(b.group.sent[0].Text, "新增功能") {
		t.Fatalf("第一段发送后应记录第二段失败：%v %+v", err, b.group.sent)
	}
	b.group.failSend = nil
	got := b.look()
	if len(got) != 1 || strings.Contains(got[0].Text, "新增功能") || !strings.Contains(got[0].Text, "沿用原签名") || !strings.Contains(got[0].Text, "/releases/tag/v0.7.4") {
		t.Fatalf("只应补发末段及发布链接：%+v", got)
	}
	if got := b.look(); len(got) != 0 {
		t.Fatalf("同一版本重复通知：%+v", got)
	}
}

func TestReleaseTagPrivacyInNewsAndDigest(t *testing.T) {
	b := setup(t)
	b.notify(room, "-1", issue.OnRelease)
	b.notify(private, "16")
	b.now = b.now.Add(time.Minute)
	b.hub.releases = []gh.Release{
		{Tag: "1.2.3.4", Published: b.now, URL: "https://github.com/o/app/releases/tag/1.2.3.4"},
		{Tag: "build-jane@example.org", Published: b.now, URL: "https://github.com/o/app/releases/tag/build-jane%40example.org"},
		{Tag: "token=private-value", Published: b.now, URL: "https://github.com/o/app/releases/tag/token%3Dprivate-value"},
	}
	b.now = b.now.Add(26 * time.Hour)
	got := b.look()
	if len(got) != 2 {
		t.Fatalf("缺少动态或简报：%+v", got)
	}
	for _, msg := range got {
		if strings.Contains(msg.Text, "jane") || strings.Contains(msg.Text, "private-value") || !strings.Contains(msg.Text, "1.2.3.4") || !strings.Contains(msg.Text, "已隐藏标签") {
			t.Fatalf("应隐藏敏感标签和网址，保留四段版本号：%s", msg.Text)
		}
	}
}

func TestDigest(t *testing.T) {
	b := setup(t) // 上海 14:20
	b.notify(room, "9")
	if got := b.look(); len(got) != 0 {
		t.Fatalf("今天的点已经过了：%+v", got)
	}
	b.hub.found = map[string]int{"is:issue created:2026-12-28T00:00:00+08:00..2026-12-28T23:59:59+08:00": 7, "is:issue is:open": 30}
	zone := time.FixedZone("", 8*3600)
	b.now = time.Date(2026, 12, 29, 8, 50, 0, 0, zone)
	if got := b.look(); len(got) != 0 {
		t.Fatalf("还没到点：%+v", got)
	}
	b.now = time.Date(2026, 12, 29, 9, 3, 0, 0, zone)
	b.hub.down = true
	if err := b.FireSchedule(b.T.Context(), plugin.ScheduleFireParams{ID: notice.ScheduleID}); err == nil {
		t.Fatal("没有取到时应当报错")
	}
	b.hub.down = false // 过几分钟好了，还能发
	got := b.look()
	if len(got) != 1 || !strings.Contains(got[0].Text, "12 月 28 日 简报") || !strings.Contains(got[0].Text, "新 issue 7 个") || !strings.Contains(got[0].Text, "30 个 issue 开放中") {
		t.Fatalf("%+v", got)
	}
	if got = b.look(); len(got) != 0 {
		t.Fatalf("一天发了两次：%+v", got)
	}
	// 没有动静的那天不发，停机错过的也不补。
	b.now = time.Date(2026, 12, 30, 9, 3, 0, 0, zone)
	if got = b.look(); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
	b.hub.found = map[string]int{"is:issue created:": 1}
	b.now = time.Date(2026, 12, 31, 15, 0, 0, 0, zone)
	if got = b.look(); len(got) != 0 {
		t.Fatalf("%+v", got)
	}

	// 晚上发的也一样：错过一天以后，第二天到点发的是前一天的，过了午夜不补。
	b.notify(room, "21")
	b.hub.found = map[string]int{"is:issue created:2027-01-03": 1}
	b.now = time.Date(2027, 1, 2, 21, 5, 0, 0, zone)
	b.look()
	b.now = time.Date(2027, 1, 4, 0, 30, 0, 0, zone)
	if got = b.look(); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
	b.now = time.Date(2027, 1, 4, 22, 0, 0, 0, zone)
	if got = b.look(); len(got) != 1 || !strings.Contains(got[0].Text, "1 月 3 日 简报") {
		t.Fatalf("%+v", got)
	}
}

func TestNewsIssueReceiptOnlyInOriginalGroup(t *testing.T) {
	other := plugin.RoomRef{SiteID: room.SiteID, RoomID: "telegram:-1002"}
	for _, tc := range []struct {
		name       string
		edit, send bool
	}{
		{name: "只有卡片更新成功", edit: true},
		{name: "只有回复成功", send: true},
		{name: "没有回执"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := story(t)
			b.group.extraRooms = []plugin.ChatRoom{{RoomRef: other, Name: "另一个群", Platform: "Telegram"}}
			b.notify(room, "-1", issue.OnIssue)
			b.notify(other, "-1", issue.OnIssue)
			b.press("张三三", "ok", false)
			b.press("李四四", "ok", false)
			d := b.only()
			b.group.failEdit = !tc.edit
			b.group.failSend = func(in plugin.ChatSendParams) bool {
				return !tc.send && strings.Contains(in.Text, "已经提交到 GitHub")
			}
			b.act("submit", map[string]any{"id": d.ID}, map[string]any{"f:device": "测试设备", "f:version": "1.0"})
			d = b.only()
			if d.State != issue.Posted {
				t.Fatalf("没有提交：%s %s", d.State, d.Note)
			}
			// 有人把本群 issue 的标记复制到另一份 issue，不算本群已经收到过。
			b.hub.issues = append([]gh.Issue{{Number: 910, Title: "复制的标记", Body: b.hub.issues[0].Body, Created: b.hub.issues[0].Created}}, b.hub.issues...)
			b.now = b.now.Add(time.Hour)
			got := map[plugin.RoomRef]string{}
			for _, msg := range b.look() {
				got[msg.Room] = msg.Text
			}
			needle := "#" + strconv.Itoa(d.Number)
			if !strings.Contains(got[other], needle) || strings.Contains(got[room], needle) == (tc.edit || tc.send) || !strings.Contains(got[room], "#910") {
				t.Fatalf("%+v", got)
			}
		})
	}
}

func TestNoticeRetriesOnlyUnsentFragmentsAfterRestart(t *testing.T) {
	b := setup(t)
	b.notify(room, "-1", issue.OnRelease, issue.OnIssue, issue.OnPull)
	b.notify(private, "-1", issue.OnRelease, issue.OnIssue, issue.OnPull)
	b.now = b.now.Add(time.Hour)
	for n := range 3 {
		b.hub.releases = append(b.hub.releases, gh.Release{Tag: "1.2.3." + strconv.Itoa(4+n), Body: strings.Repeat("修", 500), URL: "https://github.com/o/app/releases/tag/" + strings.Repeat("v", 180), Published: b.now})
	}
	b.hub.issues = []gh.Issue{{Number: 201, Title: "跨分片 PR", Pull: &struct{}{}, Created: b.now}}
	for n := range 5 {
		b.hub.issues = append(b.hub.issues, gh.Issue{Number: 101 + n, Title: strings.Repeat("新", 100), URL: "https://github.com/o/app/issues/" + strings.Repeat("x", 280), Created: b.now})
	}
	b.group.failSend = func(in plugin.ChatSendParams) bool { return in.Room == room && strings.Contains(in.Text, "#201") }
	err := b.FireSchedule(t.Context(), plugin.ScheduleFireParams{ID: notice.ScheduleID})
	if err == nil {
		t.Fatal("没有报告分片发送失败")
	}
	perRoom := map[plugin.RoomRef]string{}
	for _, msg := range b.group.sent {
		perRoom[msg.Room] += msg.Text
	}
	if !strings.Contains(perRoom[room], "1.2.3.4") || strings.Contains(perRoom[room], "#201") ||
		!strings.Contains(perRoom[private], "1.2.3.4") || !strings.Contains(perRoom[private], "#201") {
		t.Fatalf("%+v", perRoom)
	}
	n := len(b.group.sent)
	b.now = b.now.Add(5 * time.Minute)
	b.hub.issues = []gh.Issue{{Number: 202, Title: "后来才开的", Created: b.now}}
	b.hub.releases = nil
	if err := b.FireSchedule(t.Context(), plugin.ScheduleFireParams{ID: notice.ScheduleID}); err == nil {
		t.Fatal("旧分片仍未发出去")
	}
	if got := b.group.sent[n:]; len(got) != 1 || got[0].Room != private || !strings.Contains(got[0].Text, "#202") {
		t.Fatalf("另一个目标应正常收到新的动态：%+v", got)
	}
	// GitHub 不再返回之前的内容，后续两条都必须从持久化队列恢复。
	b.hub.issues = nil
	b.desk, b.track = &issue.Desk{GitHub: b.desk.GitHub, Now: func() time.Time { return b.now }}, &follow.Follow{}
	b.docs = &docs.Library{}
	b.Session = plugintest.Start(t, newPlugin(b.desk, b.track, b.docs), plugintest.Options{Host: b.group.host, StoreDir: b.store})
	b.group.failSend = nil
	if got := b.look(); len(got) != 2 || got[0].Room != room || got[1].Room != room ||
		!strings.Contains(got[0].Text, "#201") || strings.Contains(got[0].Text, "1.2.3.4") || !strings.Contains(got[1].Text, "#202") {
		t.Fatalf("%+v", got)
	}
	if got := b.look(); len(got) != 0 {
		t.Fatalf("重新发送了已经收到的消息：%+v", got)
	}
}

func TestDigestRetriesOnlyFailedTargetPastWindow(t *testing.T) {
	b := setup(t)
	b.notify(room, "16")
	b.notify(private, "16")
	b.hub.releases = []gh.Release{{Tag: "1.2.3.4", Published: b.now}}
	b.now = b.now.Add(26 * time.Hour)
	b.group.failSend = func(in plugin.ChatSendParams) bool { return in.Room == room }
	if err := b.FireSchedule(t.Context(), plugin.ScheduleFireParams{ID: notice.ScheduleID}); err == nil {
		t.Fatal("没有报告简报发送失败")
	}
	if got := b.group.sent; len(got) != 1 || got[0].Room != private || !strings.Contains(got[0].Text, "发布了 1.2.3.4") {
		t.Fatalf("%+v", got)
	}
	b.now = b.now.Add(10 * time.Hour)
	b.hub.releases = nil // 重试已生成的那天的简报，不重新取数。
	b.group.failSend = nil
	if got := b.look(); len(got) != 1 || got[0].Room != room || !strings.Contains(got[0].Text, "12 月 28 日 简报") ||
		!strings.Contains(got[0].Text, "发布了 1.2.3.4") {
		t.Fatalf("%+v", got)
	}
}

func TestNoticeDropsCancelledQueuedCategories(t *testing.T) {
	for _, action := range []string{"关闭类别后重开", "退订后重订", "移除仓库后重新接入"} {
		t.Run(action, func(t *testing.T) {
			b := setup(t)
			b.notify(room, "16", issue.OnRelease, issue.OnIssue)
			b.hub.releases = []gh.Release{{Tag: "v2", Published: b.now.Add(time.Minute)}}
			b.now = b.now.Add(26 * time.Hour)
			b.hub.issues = append([]gh.Issue{{Number: 100, Title: "新的", Created: b.now.Add(-time.Minute)}}, b.hub.issues...)
			b.group.failSend = func(in plugin.ChatSendParams) bool { return true }
			if err := b.FireSchedule(t.Context(), plugin.ScheduleFireParams{ID: notice.ScheduleID}); err == nil {
				t.Fatal("没有报告发送失败")
			}
			switch action {
			case "关闭类别后重开":
				b.notify(room, "-1", issue.OnIssue)
			case "退订后重订":
				b.act("unnotice", map[string]any{"key": issue.Key(room) + "|o/app"}, nil)
			case "移除仓库后重新接入":
				b.act("remove", map[string]any{"repo": "o/app"}, nil)
				b.act("add", nil, map[string]any{"repo": "https://github.com/o/app"})
			}
			b.notify(room, "16", issue.OnRelease, issue.OnIssue)
			b.group.failSend = nil
			got := b.look()
			if action == "关闭类别后重开" {
				if len(got) != 1 || !strings.Contains(got[0].Text, "#100") || strings.Contains(got[0].Text, "v2") {
					t.Fatalf("应保留没有关闭的类别：%+v", got)
				}
			} else if len(got) != 0 {
				t.Fatalf("发出了取消的消息：%+v", got)
			}
		})
	}
}

func TestNoticeActionsAccessLossDoesNotLoseOrBlockNews(t *testing.T) {
	b := setup(t)
	b.notify(room, "-1", issue.OnFailure, issue.OnRelease)
	b.now = b.now.Add(time.Hour)
	b.hub.runs = []gh.Run{{Name: "CI", Conclusion: "failure", Updated: b.now}}
	if got := b.look(); len(got) != 1 || !strings.Contains(got[0].Text, "CI 失败了") {
		t.Fatalf("%+v", got)
	}
	b.now = b.now.Add(5 * time.Minute)
	b.hub.actionsStatus = http.StatusForbidden
	b.hub.releases = []gh.Release{{Tag: "v2", Published: b.now}}
	err := b.FireSchedule(t.Context(), plugin.ScheduleFireParams{ID: notice.ScheduleID})
	if err == nil || !strings.Contains(err.Error(), "Actions") {
		t.Fatalf("没有报告 Actions 权限错误：%v", err)
	}
	if got := b.group.sent[1:]; len(got) != 1 || !strings.Contains(got[0].Text, "正式版更新日志：v2") || strings.Contains(got[0].Text, "恢复") {
		t.Fatalf("%+v", got)
	}
	if page := b.page("/notices"); !strings.Contains(page, "无法读取 GitHub Actions") {
		t.Fatal(page)
	}

	b.now = b.now.Add(5 * time.Minute)
	b.hub.actionsStatus = 0
	b.hub.runs = append([]gh.Run{{Name: "CI", Conclusion: "success", Updated: b.now}}, b.hub.runs...)
	if got := b.look(); len(got) != 1 || !strings.Contains(got[0].Text, "CI 恢复了") || strings.Contains(got[0].Text, "正式版更新日志：v2") {
		t.Fatalf("%+v", got)
	}
	if page := b.page("/notices"); strings.Contains(page, "无法读取 GitHub Actions") {
		t.Fatal(page)
	}
}
