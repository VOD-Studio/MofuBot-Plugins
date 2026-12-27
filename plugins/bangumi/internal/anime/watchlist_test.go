package anime

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

func TestFollowRequiresUnambiguousTitle(t *testing.T) {
	matches := []subject{{ID: 42, NameCN: "星际牛仔", Name: "Cowboy Bebop"}, {ID: 43, NameCN: "星际牛仔 剧场版"}}
	for _, title := range []string{"星际牛仔", "cowboy bebop"} {
		if id, err := chooseAnime(title, matches); err != nil || id != 42 {
			t.Fatal(id, err)
		}
	}
	if _, err := chooseAnime("星际", matches); err == nil || !strings.Contains(err.Error(), "#43") {
		t.Fatalf("模糊搜索未让用户选片：%v", err)
	}
	matches[1].NameCN = matches[0].NameCN
	if _, err := chooseAnime("星际牛仔", matches); err == nil || !strings.Contains(err.Error(), "#42") {
		t.Fatalf("重名时不能默认选第一条：%v", err)
	}
}

func TestWatchProgressSurvivesPauseDuplicateAndRestart(t *testing.T) {
	ctx := t.Context()
	user := plugin.Scope{SiteID: "site", Room: true, Owner: "group", Speaker: "A"}
	params := plugin.InitializeParams{DataDir: t.TempDir()}
	var tr tracker
	if err := tr.store.Init(ctx, nil, params); err != nil {
		t.Fatal(err)
	}
	if err := tr.store.Update(user, func(l *watchlist) error {
		*l = watchlist{{ID: 10, Title: "Show A", Episodes: 12, Status: watching}, {ID: 11, Title: "Show B", Status: watching}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, arg := range []string{"8", "#10 -1", "#10 13", "#99 2", "#10", "Show A 3.5"} {
		if _, err := tr.progress(ctx, arg, user); err == nil {
			t.Fatalf("接受无效或不明确的进度 %q", arg)
		}
	}
	if _, err := tr.progress(ctx, "Show A 8", user); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.updateTool(ctx, json.RawMessage(`{"action":"pause","show":"#10"}`), user); err != nil {
		t.Fatal(err)
	}
	if got, err := tr.follow(ctx, "#10", user); err != nil || !strings.Contains(got.Text, "暂停 · 已看 8/12 集") {
		t.Fatal(got, err)
	}
	if got, err := tr.progress(ctx, "4", user); err != nil || !strings.Contains(got.Text, "Show B #11 · 在追 · 已看 4 集") {
		t.Fatal(got, err)
	}
	var next tracker
	if err := next.store.Init(ctx, nil, params); err != nil {
		t.Fatal(err)
	}
	if got, err := next.readTool(ctx, json.RawMessage(`{"filter":"paused"}`), user); err != nil || !strings.Contains(got.Text, "8/12") || strings.Contains(got.Text, "Show B") {
		t.Fatal(got, err)
	}
	if got, err := next.change(user, "resume", "#10", nil); err != nil || !strings.Contains(got.Text, "在追 · 已看 8/12") {
		t.Fatal(got, err)
	}
	if got, err := next.updateTool(ctx, json.RawMessage(`{"action":"progress","show":"#10","episode":12}`), user); err != nil || !strings.Contains(got.Text, "看完") {
		t.Fatal(got, err)
	}
	if _, err := next.change(user, "drop", "#11", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := next.change(user, "remove", "#10", nil); err != nil {
		t.Fatal(err)
	}
	if got, err := next.view(ctx, "", user); err != nil || !strings.Contains(got.Text, "弃番 · 已看 4 集") || strings.Contains(got.Text, "Show A") {
		t.Fatal(got, err)
	}
}

func TestPersonalScheduleMatchesOnlyWatchingIDs(t *testing.T) {
	var days []calendarDay
	if err := json.Unmarshal([]byte(`[{"weekday":{"id":5},"items":[{"id":10,"name":"same"},{"id":11,"name":"same"}]},{"weekday":{"id":2},"items":[{"id":10,"name":"same"},{"id":12,"name":"ended"}]}]`), &days); err != nil {
		t.Fatal(err)
	}
	previous := calendarCache.Swap(&calendarSnapshot{days: days, expiresAt: time.Now().Add(time.Minute)})
	t.Cleanup(func() { calendarCache.Store(previous) })
	user := plugin.Scope{SiteID: "site", Speaker: "a"}
	var tr tracker
	if err := tr.store.Init(t.Context(), nil, plugin.InitializeParams{DataDir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if err := tr.store.Update(user, func(l *watchlist) error {
		*l = watchlist{{ID: 10, Title: "same", Status: watching}, {ID: 11, Title: "same", Status: paused}, {ID: 12, Title: "ended", Status: finished}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got, err := tr.calendar(t.Context(), "week", user)
	if err != nil || !strings.Contains(got.Text, "周二/周五 · same #10") || strings.Contains(got.Text, "#11") || strings.Contains(got.Text, "#12") {
		t.Fatal(got, err)
	}
	got, err = tr.calendar(t.Context(), "mon", user)
	if err != nil || strings.Contains(got.Text, "same") || !strings.Contains(got.Text, "没有匹配") {
		t.Fatal(got, err)
	}
}

func TestUpcomingEpisodesExcludeSpecialsAndForeignEntries(t *testing.T) {
	text := nextEpisodes(watchedShow{ID: 42, Watched: 8}, []episodeInfo{
		{SubjectID: 42, Date: "2026-11-01", NameCN: "<b>第九话</b>"},
		{SubjectID: 42, Kind: 1, Name: "Special"},
		{SubjectID: 21, Name: "Other"},
	})
	if !strings.Contains(text, "第 9 集 · 2026-11-01 第九话") || strings.Contains(text, "Special") || strings.Contains(text, "Other") {
		t.Fatal(text)
	}
}
