package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/ui"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/subscription"
)

func resendAction(nodes ui.Nodes) map[string]any {
	for _, node := range nodes {
		var children ui.Nodes
		switch v := node.(type) {
		case ui.Button:
			if v.Action.Do == "notice-resend" {
				return v.Action.Args
			}
		case ui.Stack:
			children = v.Children
		case ui.Row:
			children = v.Children
		case ui.Container:
			children = v.Children
		}
		if args := resendAction(children); args != nil {
			return args
		}
	}
	return nil
}

func (b *bench) manualPreview(where plugin.RoomRef, kind string) (map[string]any, []byte) {
	b.Helper()
	reply := b.act("notice-preview", map[string]any{"key": issue.Key(where) + "|o/app", "kind": kind}, nil)
	for _, op := range reply.Ops {
		if args := resendAction(op.Nodes); op.Op == ui.Replace && args != nil {
			raw, err := json.Marshal(op.Nodes)
			if err != nil {
				b.Fatal(err)
			}
			return args, raw
		}
	}
	b.Fatalf("没有出现可供确认的补发预览：%+v", reply)
	return nil, nil
}

func (b *bench) manualRoom() plugin.RoomRef {
	b.Helper()
	topic := plugin.RoomRef{SiteID: room.SiteID, RoomID: room.RoomID + "/42"}
	b.group.extraRooms = []plugin.ChatRoom{{RoomRef: topic, GroupID: room.RoomID, Platform: "Telegram", Name: "更新日志话题"}}
	b.notify(topic, "-1", issue.OnIssue)
	return topic
}

func TestManualNoticePreviewMatchesResend(t *testing.T) {
	b := setup(t)
	topic := b.manualRoom()
	published := b.now.Add(-time.Hour)
	const link = "https://github.com/o/app/releases/tag/v0.7.4.12"
	older := gh.Release{Tag: "v0.7.3", Published: published.Add(-time.Hour)}
	stable := gh.Release{
		Tag: "v0.7.4.12", Published: published, URL: link,
		Body: "升级说明\n联系 jane@example.org\n<details><summary>技术明细</summary>私密构建细节</details>\n" + strings.Repeat("- 优化连接稳定性\n", 430),
	}
	first := make([]gh.Release, 100)
	for i := range first {
		first[i] = gh.Release{Tag: "v0.7.5-beta", Prerelease: true, Published: published.Add(time.Hour)}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/o/app/releases" {
			http.NotFound(w, r)
			return
		}
		switch r.URL.Query().Get("page") {
		case "", "1":
			w.Header().Set("Link", "</repos/o/app/releases?per_page=100&page=2>; rel=\"next\"")
			_ = json.NewEncoder(w).Encode(first)
		case "2":
			_ = json.NewEncoder(w).Encode([]gh.Release{
				older, stable,
				{Tag: "draft-v99", Draft: true, Published: b.now},
				{Tag: "unpublished-v99"},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	b.desk.GitHub.API = server.URL

	args, preview := b.manualPreview(topic, issue.OnRelease)
	if len(b.group.sent) != 0 {
		t.Fatal("预览不应发送消息")
	}
	for _, want := range []string{"正式版更新日志：v0.7.4.12", "升级说明", link} {
		if !bytes.Contains(preview, []byte(want)) {
			t.Errorf("正式版预览缺少 %q", want)
		}
	}
	for _, hidden := range []string{"jane@example.org", "私密构建细节", "v0.7.3", "v0.7.5-beta", "draft-v99", "unpublished-v99"} {
		if bytes.Contains(preview, []byte(hidden)) {
			t.Errorf("正式版预览不应包含 %q", hidden)
		}
	}
	_, beta := b.manualPreview(topic, issue.OnPrerelease)
	if !bytes.Contains(beta, []byte("测试版更新日志：v0.7.5-beta")) || bytes.Contains(beta, []byte("v0.7.4.12")) {
		t.Fatalf("预览选错测试版：%s", beta)
	}
	b.act("notice-resend", args, nil)
	if len(b.group.sent) != 2 {
		t.Fatalf("长更新日志应分两片发到话题：%+v", b.group.sent)
	}
	for _, sent := range b.group.sent {
		encoded, err := json.Marshal(sent.Text)
		if err != nil {
			t.Fatal(err)
		}
		if sent.Room != topic || !sent.NoPreview || !strings.HasPrefix(sent.Text, "o/app\n\n") || !bytes.Contains(preview, encoded) {
			t.Fatalf("话题、片头或发送文字与预览不符：%+v", sent)
		}
	}
}

func TestManualNoticeRejectsStaleConfirmation(t *testing.T) {
	for _, scenario := range []string{"缺少预览版本", "内容变了", "话题消失", "原目标重新订阅"} {
		t.Run(scenario, func(t *testing.T) {
			b := setup(t)
			topic := b.manualRoom()
			b.hub.releases = []gh.Release{{Tag: "v2", Published: b.now, Body: "原来的说明"}}
			args, _ := b.manualPreview(topic, issue.OnRelease)
			switch scenario {
			case "缺少预览版本":
				delete(args, "revision")
			case "内容变了":
				b.hub.releases[0].Body = "改过的说明"
			case "话题消失":
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					// 内容复核时移除话题，仍可见同群的主会话，但不能改发主会话。
					b.group.mu.Lock()
					b.group.extraRooms = nil
					b.group.mu.Unlock()
					_ = json.NewEncoder(w).Encode(b.hub.releases)
				}))
				t.Cleanup(server.Close)
				b.desk.GitHub.API = server.URL
			case "原目标重新订阅":
				b.act("unnotice", map[string]any{"key": issue.Key(topic) + "|o/app"}, nil)
				b.notify(topic, "-1", issue.OnIssue)
			}
			out := b.act("notice-resend", args, nil)
			if out.Toast == nil || out.Toast.Tone != ui.Danger || len(b.group.sent) != 0 {
				t.Fatalf("过期的预览不该发出：%+v %+v", out, b.group.sent)
			}
		})
	}
}

func TestManualNoticeTestOnlySendsToSavedTopic(t *testing.T) {
	b := setup(t)
	topic := b.manualRoom()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)
	b.desk.GitHub.API = server.URL
	saved := storedNotice(b, topic, "o/app")
	b.act("notice-test", map[string]any{"key": subscription.Key(saved), "stamp": subscription.Stamp(saved), "text": "浏览器传来的文字"}, nil)
	if got := b.group.sent; len(got) != 1 || got[0].Room != topic || !got[0].NoPreview || !strings.Contains(got[0].Text, "测试") || strings.Contains(got[0].Text, "浏览器传来的文字") || requests.Load() != 0 {
		t.Fatalf("测试投递应该只往原话题发服务端固定文字，不读 GitHub：%+v，GitHub 请求 %d 次", got, requests.Load())
	}
}

func TestManualNoticePartialResendLeavesAutomaticDeliveryAlone(t *testing.T) {
	b := setup(t)
	b.notify(room, "-1", issue.OnRelease)
	b.now = b.now.Add(time.Minute)
	b.hub.releases = []gh.Release{{
		Tag: "v2", Published: b.now, Body: "开头\n" + strings.Repeat("- 优化连接稳定性\n", 450) + "结尾",
		URL: "https://github.com/o/app/releases/tag/v2",
	}}
	args, _ := b.manualPreview(room, issue.OnRelease)
	b.group.failSend = func(in plugin.ChatSendParams) bool { return strings.Contains(in.Text, "/releases/tag/v2") }
	out := b.act("notice-resend", args, nil)
	if out.Toast == nil || out.Toast.Tone != ui.Danger || len(b.group.sent) != 1 {
		t.Fatalf("中途失败后应该只发出前一片：%+v %+v", out, b.group.sent)
	}
	b.group.failSend = nil
	if got := b.look(); len(got) != 2 || !strings.Contains(got[0].Text, "开头") || !strings.Contains(got[1].Text, "/releases/tag/v2") {
		t.Fatalf("进度不应受手动发送影响，定时任务仍应正常推送两片：%+v", got)
	}
	if got := b.look(); len(got) != 0 {
		t.Fatalf("定时任务不应再次发送已经投递的更新：%+v", got)
	}
}

func TestManualNoticeRejectsConcurrentResend(t *testing.T) {
	b := setup(t)
	b.notify(room, "-1", issue.OnIssue)
	started, unblock := make(chan struct{}), make(chan struct{})
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if requests.Add(1) == 2 { // 首次请求是预览，只卡住第一次补发。
			close(started)
			<-unblock
		}
		_ = json.NewEncoder(w).Encode([]gh.Release{{Tag: "v2", Published: b.now}})
	}))
	t.Cleanup(server.Close)
	released := false
	defer func() {
		if !released {
			close(unblock)
		}
	}()
	b.desk.GitHub.API = server.URL
	args, _ := b.manualPreview(room, issue.OnRelease)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	request := plugin.UIRequest{UI: "github", Lang: "zh", Viewer: plugin.Viewer{Audience: plugin.ForAdmin}, Action: "notice-resend", Args: args}
	first := make(chan error, 1)
	go func() {
		_, err := b.Act(ctx, request)
		first <- err
	}()
	select {
	case <-started:
	case err := <-first:
		t.Fatalf("第一次补发没有进入 GitHub 内容复核：%v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	out, secondErr := b.Act(ctx, request)
	close(unblock)
	released = true
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	if secondErr != nil || out.Toast == nil || out.Toast.Tone != ui.Danger || len(b.group.sent) != 1 {
		t.Fatalf("并发点按不应多发一次：%v %+v %+v", secondErr, out, b.group.sent)
	}
}
