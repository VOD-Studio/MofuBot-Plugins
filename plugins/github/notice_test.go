package main

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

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
	if got[0].Room != room || !got[0].NoPreview || !strings.Contains(text, "发布了 v2") || !strings.Contains(text, "断线") || !strings.Contains(text, "#11") || strings.Contains(text, "#10") || strings.Contains(text, "#12") || strings.Contains(text, "检查") {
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
