package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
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

func reopenNoticeHistory(b *bench) (*notice.Notice, *plugin.Host) {
	b.Helper()
	b.desk = &issue.Desk{GitHub: b.desk.GitHub, Now: func() time.Time { return b.now }}
	b.track, b.docs = &follow.Follow{}, &docs.Library{}
	svc := &notice.Notice{Desk: b.desk}
	p := newPlugin(b.desk, b.track, b.docs)
	init := p.Init
	var host *plugin.Host
	p.Init = func(ctx context.Context, h *plugin.Host, params plugin.InitializeParams) error {
		host = h
		svc.Init(h, time.UTC)
		return init(ctx, h, params)
	}
	b.Session = plugintest.Start(b.T, p, plugintest.Options{Host: b.group.host, StoreDir: b.store})
	return svc, host
}

func storedNotice(b *bench, where plugin.RoomRef, repo string) issue.Notice {
	b.Helper()
	set, err := b.desk.Settings(b.T.Context())
	if err != nil {
		b.Fatal(err)
	}
	for _, v := range set.Notices {
		if v.Room == where && v.Repo == repo {
			return v
		}
	}
	b.Fatalf("没有保存订阅：%v %s", where, repo)
	return issue.Notice{}
}

func readNoticeHistory(b *bench, svc *notice.Notice, v issue.Notice) notice.History {
	b.Helper()
	h, err := svc.History(b.T.Context(), v)
	if err != nil {
		b.Fatal(err)
	}
	return h
}

func TestNoticeHistoryChecksStayWithTheirTargets(t *testing.T) {
	b := setup(t)
	b.notify(room, "-1", issue.OnRelease)
	b.notify(private, "-1", issue.OnFailure)
	if err := b.desk.Change(t.Context(), func(s *issue.Settings) error {
		s.Repos = append(s.Repos, "o/other")
		s.Notices = append(s.Notices, issue.Notice{Room: room, Repo: "o/other", On: []string{issue.OnRelease}, Digest: -1})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	svc, _ := reopenNoticeHistory(b)
	var otherCalls atomic.Int32
	var releaseLimited atomic.Bool
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/o/other/releases" {
			otherCalls.Add(1)
			_ = json.NewEncoder(w).Encode([]gh.Release{})
			return
		}
		if r.URL.Path == "/repos/o/app/releases" && releaseLimited.Load() {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		b.hub.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(api.Close)
	b.desk.GitHub.API = api.URL
	release := storedNotice(b, room, "o/app")
	actions := storedNotice(b, private, "o/app")
	other := storedNotice(b, room, "o/other")
	checked := b.now
	b.hub.actionsStatus = http.StatusForbidden
	if err := b.FireSchedule(t.Context(), plugin.ScheduleFireParams{ID: notice.ScheduleID}); err == nil {
		t.Fatal("没有报告 Actions 检查失败")
	}
	if h := readNoticeHistory(b, svc, release); !h.Checked.Equal(checked) || h.CheckFailure != "" || len(h.Deliveries) != 0 {
		t.Fatalf("没有新版本也应成功记录检查：%+v", h)
	}
	if h := readNoticeHistory(b, svc, actions); !h.Checked.Equal(checked) || h.CheckFailure != "access" || len(h.Deliveries) != 0 {
		t.Fatalf("Actions 检查失败不能记成投递失败：%+v", h)
	}
	b.now = b.now.Add(5 * time.Minute)
	b.hub.actionsStatus = http.StatusTooManyRequests
	if err := b.FireSchedule(t.Context(), plugin.ScheduleFireParams{ID: notice.ScheduleID}); err == nil {
		t.Fatal("没有报告本轮限流")
	}
	if h := readNoticeHistory(b, svc, actions); !h.Checked.Equal(b.now) || h.CheckFailure != "limit" {
		t.Fatalf("没有更新发生限流的订阅：%+v", h)
	}
	if h := readNoticeHistory(b, svc, release); !h.Checked.Equal(b.now) || h.CheckFailure != "" {
		t.Fatalf("不应把已成功的发布检查记成限流：%+v", h)
	}
	if h := readNoticeHistory(b, svc, other); !h.Checked.Equal(checked) || h.CheckFailure != "" || otherCalls.Load() != 1 {
		t.Fatalf("未检查的仓库应保留上次结果：%+v，检查次数 %d", h, otherCalls.Load())
	}
	checked = b.now
	b.now = b.now.Add(5 * time.Minute)
	releaseLimited.Store(true)
	b.hub.actionsStatus = 0
	if err := b.FireSchedule(t.Context(), plugin.ScheduleFireParams{ID: notice.ScheduleID}); err == nil {
		t.Fatal("没有报告发布检查限流")
	}
	if h := readNoticeHistory(b, svc, actions); !h.Checked.Equal(checked) || h.CheckFailure != "limit" {
		t.Fatalf("同仓未查到 Actions 时也应保留上次结果：%+v", h)
	}
	b.now = b.now.Add(5 * time.Minute)
	releaseLimited.Store(false)
	b.look()
	if h := readNoticeHistory(b, svc, actions); !h.Checked.Equal(b.now) || h.CheckFailure != "" {
		t.Fatalf("成功检查后未清除先前错误：%+v", h)
	}
}

func TestNoticeHistoryRecordsPartialReleaseAndResumesAfterRestart(t *testing.T) {
	b := setup(t)
	b.notify(room, "-1", issue.OnRelease)
	svc, _ := reopenNoticeHistory(b)
	v := storedNotice(b, room, "o/app")
	b.now = b.now.Add(time.Hour)
	secret := "build-jane@example.org"
	b.hub.releases = []gh.Release{{Tag: secret, Body: strings.Repeat("修", 4200) + "\n尾段", Published: b.now}}
	b.group.failSend = func(in plugin.ChatSendParams) bool { return strings.Contains(in.Text, "尾段") }
	if err := b.FireSchedule(t.Context(), plugin.ScheduleFireParams{ID: notice.ScheduleID}); err == nil {
		t.Fatal("没有报告后半段的投递失败")
	}
	h := readNoticeHistory(b, svc, v)
	if !h.Checked.Equal(b.now) || h.CheckFailure != "" || h.LastRelease != "" || len(h.Deliveries) != 1 {
		t.Fatalf("检查成功不等于已经推送完版本：%+v", h)
	}
	if d := h.Deliveries[0]; !d.At.Equal(b.now) || d.Source != "auto" || d.Kind != issue.OnRelease || d.Tag != "［已隐藏标签］" || d.Failure != "failed" || d.Sent != 1 || d.Total != 2 {
		t.Fatalf("没有准确记录失败和已发分片：%+v", d)
	}
	b.hub.releases = nil // 后半段只能从出站队列恢复。
	b.now = b.now.Add(5 * time.Minute)
	b.group.failSend = nil
	svc, _ = reopenNoticeHistory(b)
	if got := b.look(); len(got) != 1 || !strings.Contains(got[0].Text, "尾段") || strings.Contains(got[0].Text, "正式版更新日志") {
		t.Fatalf("应只补发未确认的部分：%+v", got)
	}
	h = readNoticeHistory(b, svc, v)
	if len(h.Deliveries) != 2 || h.LastRelease != "［已隐藏标签］" || h.Deliveries[0].Sent != 2 || h.Deliveries[0].Total != 2 || h.Deliveries[0].Failure != "" || h.Deliveries[1].Failure != "failed" {
		t.Fatalf("重新打开后应同时保留重试成功和先前失败：%+v", h)
	}
}

func TestNoticeHistoryRecordsOnlyDueDigests(t *testing.T) {
	b := setup(t)
	b.notify(room, "-1", issue.OnRelease)
	b.notify(private, "16")
	svc, _ := reopenNoticeHistory(b)
	release := storedNotice(b, room, "o/app")
	digest := storedNotice(b, private, "o/app")
	b.look()
	if h := readNoticeHistory(b, svc, digest); !h.Checked.IsZero() {
		t.Fatalf("简报还没到点，不算查过：%+v", h)
	}
	b.hub.releases = []gh.Release{{Tag: "v2", Published: b.now}}
	b.now = b.now.Add(26 * time.Hour)
	b.hub.down = true
	if err := b.FireSchedule(t.Context(), plugin.ScheduleFireParams{ID: notice.ScheduleID}); err == nil {
		t.Fatal("没有报告简报检查失败")
	}
	if h := readNoticeHistory(b, svc, digest); !h.Checked.Equal(b.now) || h.CheckFailure != "failed" || len(h.Deliveries) != 0 {
		t.Fatalf("简报检查失败不能记成投递失败：%+v", h)
	}
	if h := readNoticeHistory(b, svc, release); !h.Checked.Equal(b.now) || h.CheckFailure != "" {
		t.Fatalf("发布检查不应受简报错误影响：%+v", h)
	}
	b.hub.down = false
	if got := b.look(); len(got) != 1 || got[0].Room != private {
		t.Fatalf("简报恢复后应只发到订阅目标：%+v", got)
	}
	if h := readNoticeHistory(b, svc, digest); h.CheckFailure != "" || h.LastRelease != "" || len(h.Deliveries) != 1 || h.Deliveries[0].Kind != issue.OnDigest {
		t.Fatalf("简报中的版本不算推送更新日志：%+v", h)
	}
}

func TestNoticeHistoryIsolatedByTopicAndSubscriptionGeneration(t *testing.T) {
	b := setup(t)
	topic := plugin.RoomRef{SiteID: room.SiteID, RoomID: room.RoomID + "/42"}
	b.group.extraRooms = []plugin.ChatRoom{{RoomRef: topic, Name: "子话题", Platform: "Telegram"}}
	b.notify(room, "-1", issue.OnRelease)
	b.notify(topic, "-1", issue.OnPrerelease)
	svc, _ := reopenNoticeHistory(b)
	old := storedNotice(b, room, "o/app")
	topicNotice := storedNotice(b, topic, "o/app")
	b.now = b.now.Add(5 * time.Minute)
	b.hub.releases = []gh.Release{{Tag: "v2", Published: b.now}, {Tag: "v3-rc.1", Published: b.now, Prerelease: true}}
	if got := b.look(); len(got) != 2 {
		t.Fatalf("应分别通知群和话题：%+v", got)
	}
	for _, tc := range []struct {
		v   issue.Notice
		tag string
	}{{old, "v2"}, {topicNotice, "v3-rc.1"}} {
		if h := readNoticeHistory(b, svc, tc.v); h.LastRelease != tc.tag || len(h.Deliveries) != 1 || h.Deliveries[0].Tag != tc.tag {
			t.Fatalf("群和话题不可共享通知记录（%v）：%+v", tc.v.Room, h)
		}
	}
	b.notify(room, "-1", issue.OnIssue)
	if h := readNoticeHistory(b, svc, storedNotice(b, room, "o/app")); h.LastRelease != "v2" {
		t.Fatalf("修改同一订阅不应丢失它的发送记录：%+v", h)
	}
	b.act("unnotice", map[string]any{"key": issue.Key(room) + "|o/app"}, nil)
	b.notify(room, "-1", issue.OnRelease)
	if h := readNoticeHistory(b, svc, storedNotice(b, room, "o/app")); !h.Checked.IsZero() || h.LastRelease != "" || len(h.Deliveries) != 0 {
		t.Fatalf("未经过轮询清理的退订重建也不能继承旧记录：%+v", h)
	}
	b.look()
	if h := readNoticeHistory(b, svc, old); !h.Checked.IsZero() || len(h.Deliveries) != 0 {
		t.Fatalf("轮询应清理作废的订阅记录：%+v", h)
	}
	b.act("remove", map[string]any{"repo": "o/app"}, nil)
	b.look()
	if h := readNoticeHistory(b, svc, topicNotice); !h.Checked.IsZero() || len(h.Deliveries) != 0 {
		t.Fatalf("轮询应清理已移除仓库的通知记录：%+v", h)
	}
}

func TestNoticeHistoryStorageFailureDoesNotRetryDeliveredContent(t *testing.T) {
	b := setup(t)
	b.notify(room, "-1", issue.OnRelease)
	_, host := reopenNoticeHistory(b)
	v := storedNotice(b, room, "o/app")
	entry := plugin.StorageWrite{Collection: "notice_history", Key: issue.Key(v.Room) + "|" + v.Repo + "|" + v.ID, Value: json.RawMessage(`[]`)}
	write := func() {
		t.Helper()
		if err := host.StorageWrite(t.Context(), plugin.StorageWriteParams{
			StorageRef: plugin.StorageRef{Scope: plugin.PerPlugin}, Writes: []plugin.StorageWrite{entry},
		}); err != nil {
			t.Fatal(err)
		}
	}
	write()
	b.now = b.now.Add(5 * time.Minute)
	b.hub.releases = []gh.Release{{Tag: "v2", Published: b.now}}
	if err := b.FireSchedule(t.Context(), plugin.ScheduleFireParams{ID: notice.ScheduleID}); err == nil || !strings.Contains(err.Error(), "保存通知记录") {
		t.Fatalf("没有单独报告保存通知记录失败：%v", err)
	}
	if len(b.group.sent) != 1 {
		t.Fatalf("历史写入失败不可阻止投递：%+v", b.group.sent)
	}
	entry.Value = nil
	write()
	reopenNoticeHistory(b)
	if got := b.look(); len(got) != 0 {
		t.Fatalf("历史写入失败不能让已发消息重新入队：%+v", got)
	}
}
