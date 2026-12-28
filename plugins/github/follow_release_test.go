package main

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
)

func TestFollowWaitsForEvidenceOfAStableFix(t *testing.T) {
	f := followFixtureFor(t, "telegram:1")
	v := &f.hub.issues[0]
	v.State, v.Reason = "closed", "completed"
	v.Closed, v.Updated = f.now.Add(-5*time.Minute), f.now.Add(-5*time.Minute)
	published := f.now.Add(-time.Minute)
	f.hub.releases = []gh.Release{
		{Tag: "v2.0.0", Published: published, Body: "性能改进"},
		{Tag: "v2.0.1", Published: published, Body: "Changelog: see #7"},
		{Tag: "v2.0.2", Published: published, Body: "Not fixed: #7\nFix #7 has been reverted\n修复 #7 尚未完成"},
		{Tag: "v2.0.3", Published: published, Body: "Fix #70\nFix other/app#7\nFix #13 (related to #7)"},
		{Tag: "v2.0.4", Published: published, Body: "> Fix #7\n```\nFix #7\n```\n<!-- Fix #7 -->"},
		{Tag: "v2.0.5", Published: published, Body: "Fix #7\nReverted the fix for #7 before release."},
		{Tag: "v2.0.6", Published: published, Body: "Fix https://github.com.example.org/o/app/issues/7\nFix https://example.org/https://github.com/o/app/issues/7\nFix https://github.com/other/app/issues/7"},
		{Tag: "early", Published: published, Body: "Fix #7", Prerelease: true},
		{Tag: "draft", Published: published, Body: "Fix #7", Draft: true},
		{Tag: "v2.1.0-rc.3", Published: published, Body: "Fix #7"},
		{Tag: "v2.1.0", Published: v.Closed.Add(-time.Second), Body: "Fix #7"},
	}
	if got := f.check(); len(got) != 1 || !strings.Contains(got[0].Text, "已经解决") || strings.Contains(got[0].Text, "发行说明明确") {
		t.Fatalf("无关或预发版本不应跟着关闭通知发出：%+v", got)
	}
	f.hub.releases = append(f.hub.releases, gh.Release{Tag: "v2.2.0", Published: published, Body: "- Fixed reconnect after sleep (#7).", URL: "https://github.com/o/app/releases/tag/v2.2.0"})
	if got := f.check(); len(got) != 1 || !strings.Contains(got[0].Text, "v2.2.0 的发行说明明确提到修复") {
		t.Fatalf("真正的修复版提醒没有送达：%+v", got)
	}
	if got := f.check(); len(got) != 0 {
		t.Fatalf("修复版重复投递：%+v", got)
	}
}

func TestFollowDoesNotExposePrivateReleaseTag(t *testing.T) {
	f := followFixtureFor(t, "telegram:1")
	v := &f.hub.issues[0]
	v.State, v.Reason, v.Closed = "closed", "completed", v.Updated
	f.hub.releases = []gh.Release{{Tag: "build-jane@example.org", URL: "https://github.com/o/app/releases/tag/build-jane%40example.org", Published: f.now, Body: "Fix #7"}}
	got := f.check()
	if len(got) != 1 || strings.Contains(got[0].Text, "jane") || !strings.Contains(got[0].Text, "https://github.com/o/app/releases") {
		t.Fatalf("修复通知不应从标签或网址带出邮箱：%+v", got)
	}
}

func TestFollowDoesNotTreatEveryCloseAsFixed(t *testing.T) {
	for reason, text := range map[string]string{"not_planned": "暂时不处理", "duplicate": "和别的 issue 重复", "": "未说明是否已解决"} {
		t.Run(text, func(t *testing.T) {
			f := followFixtureFor(t, "telegram:1")
			v := &f.hub.issues[0]
			v.State, v.Reason, v.Closed = "closed", reason, v.Updated
			f.hub.releases = []gh.Release{{Tag: "v3.0.0", Published: f.now, Body: "Fixed #7"}}
			if got := f.check(); len(got) != 1 || !strings.Contains(got[0].Text, text) || strings.Contains(got[0].Text, "v3.0.0") {
				t.Fatalf("不应将这种关闭视为修复：%+v", got)
			}
		})
	}
}

func TestFollowReleaseLookupFailureDoesNotRepeatClosure(t *testing.T) {
	f := followFixtureFor(t, "telegram:1")
	v := &f.hub.issues[0]
	v.State, v.Reason, v.Closed = "closed", "completed", v.Updated
	f.req = func(r *http.Request) error {
		if strings.HasSuffix(r.URL.Path, "/releases") {
			return errors.New("暂时查不到发行版")
		}
		return nil
	}
	if err := f.fire(); err == nil || len(f.group.sent) != 1 || !strings.Contains(f.group.sent[0].Text, "已经解决") {
		t.Fatalf("查不到版本也应该先通知 Issue 已解决：%v，%+v", err, f.group.sent)
	}
	f.req = nil
	f.hub.releases = []gh.Release{{Tag: "v3.0.0", Published: f.now, Body: "Fixes https://github.com/o/app/issues/7."}}
	if got := f.check(); len(got) != 1 || !strings.Contains(got[0].Text, "v3.0.0 的发行说明明确提到修复") || strings.Contains(got[0].Text, "已经解决") {
		t.Fatalf("恢复后只应补充发行信息：%+v", got)
	}
}
