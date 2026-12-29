package guard

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/plugintest"
	"github.com/VOD-Studio/mofubot/sdk/plugin/ui"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/policy"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/summary"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

func TestModerationDailyDigestCountsAndClaimsPersist(t *testing.T) {
	// Two topics are one group; two platform accounts with the same Telegram
	// chat ID aren't. The second account is opted out.
	f := startHost(t, func(s *policy.Settings) { s.Daily, s.DailyLang = true, "en" }, func(room *plugintest.Room, ctx context.Context, method string, raw json.RawMessage) (any, error) {
		if method == plugin.MethodHostChatRooms {
			return []plugin.ChatRoom{
				{RoomRef: room.RoomRef, GroupID: room.RoomID, Name: room.Name, Platform: "Telegram", Online: true, Moderation: true},
				{RoomRef: plugin.RoomRef{SiteID: room.SiteID, RoomID: room.RoomID + "/42"}, GroupID: room.RoomID, Name: "topic", Platform: "Telegram", Online: true, Moderation: true},
				{RoomRef: plugin.RoomRef{SiteID: room.SiteID, RoomID: "platform:pf_2:-1001"}, GroupID: "platform:pf_2:-1001", Name: "not subscribed", Platform: "Telegram", Online: true, Moderation: true},
			}, nil
		}
		return room.Host(ctx, method, raw)
	})
	f.at = time.Date(2026, 12, 29, 7, 0, 0, 0, time.FixedZone("+12", 12*60*60))
	day, next := summary.Yesterday(f.at)
	group := telegram.Group{SiteID: f.room.SiteID, GroupID: f.room.RoomID}
	other := telegram.Group{SiteID: f.room.SiteID, GroupID: "platform:pf_2:-1001"}
	if err := policy.SettingsStore.Put(t.Context(), f.g.host, other.Key(), policy.Defaults()); err != nil {
		t.Fatal(err)
	}
	base := record.Case{Group: group, Room: f.room.RoomRef, At: day.Unix(), Kind: record.KindAd, State: record.Done, Text: "sensitive-evidence", Person: stranger}
	putReviewCase(t, f, "handled-yesterday", base)
	c := base
	c.At, c.State = next.Unix()-1, record.Trial
	putReviewCase(t, f, "trial-just-before-end", c)
	c = base
	c.At, c.Kind = next.Unix()-1, record.KindExternal
	putReviewCase(t, f, "external-just-before-end", c)
	c = base
	c.At, c.AppealAt, c.AppealReviewedAt, c.AppealState, c.Misjudged = day.Add(-time.Hour).Unix(), day.Add(-time.Hour).Unix(), day.Unix(), record.AppealAccepted, true
	putReviewCase(t, f, "reviewed-yesterday", c)
	c = base
	c.At, c.AppealAt, c.AppealState = next.Unix(), next.Unix(), record.AppealPending
	putReviewCase(t, f, "since-today", c)
	c = base
	c.At, c.State = day.Unix(), record.Failed
	putReviewCase(t, f, "failed-not-applied", c)
	c = base
	c.Group, c.Room.RoomID = other, other.GroupID
	putReviewCase(t, f, "other-account-yesterday", c)
	var calls sync.WaitGroup
	for range 2 {
		calls.Go(func() { summary.SendDaily(t.Context(), f.g.host, f.g.now(), warn) })
	}
	calls.Wait()

	summary.SendDaily(t.Context(), f.g.host, f.g.now(), warn) // No in-process memory is needed to deduplicate.
	dashboard := func(group string) string {
		t.Helper()
		view, err := f.Open(t.Context(), plugin.UIRequest{
			UI: "desk", Viewer: plugin.Viewer{Audience: plugin.ForAdmin}, Lang: "en",
			Route: plugin.Route{Path: "/daily", Query: map[string]string{"group": group}},
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, node := range view.Children {
			if grid, ok := node.(ui.Grid); ok {
				for _, child := range grid.Children {
					if s, ok := child.(ui.Stat); ok && strings.HasPrefix(s.Label, "Applied ") {
						return s.Value
					}
				}
			}
		}
		return ""
	}
	for selected, count := range map[string]string{group.Key(): "1", "": "2"} {
		if got := dashboard(selected); got != count {
			t.Fatalf("wrong aggregate for %q: got %q, want %q", selected, got, count)
		}
	}
	posts := f.room.Posts()
	if len(posts) != 2 {
		t.Fatalf("expected exactly one private digest per manager: %+v", posts)
	}
	seen := map[string]bool{}
	for _, post := range posts {
		if seen[post.Person] || post.Person == "" || post.Room != f.room.RoomRef {
			t.Fatalf("duplicate, public or wrong-group digest: %+v", post)
		}
		seen[post.Person] = true
		for _, want := range []string{
			"2026-12-27 UTC", "Applied (including expired or undone): 1", "Trial only: 1", "Failed: 1", "External Telegram moderation: 1", "Confirmed false positives: 1", "New appeals: 0",
		} {
			if !strings.Contains(post.Text, want) {
				t.Errorf("missing %q: %s", want, post.Text)
			}
		}
		if strings.Contains(post.Text, "sensitive-evidence") || strings.Contains(post.Text, stranger.ID) {
			t.Errorf("digest contains a private case field: %s", post.Text)
		}
	}
	f.at = f.at.AddDate(0, 0, 2)
	summary.SendDaily(t.Context(), f.g.host, f.g.now(), warn)
	posts = f.room.Posts()
	if len(posts) != 4 || !strings.Contains(posts[2].Text, "Applied (including expired or undone): 0") {
		t.Fatalf("an opted-in idle group should get a single zero digest on a new day: %+v", posts)
	}
}
