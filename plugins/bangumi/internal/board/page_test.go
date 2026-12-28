package board

import (
	"strings"
	"testing"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/bangumi/internal/anime"
	"github.com/VOD-Studio/mofubot-plugins/plugins/bangumi/internal/bilibili"
)

func TestDaySelectionIsLocalAndDoesNotLoseSourceWarnings(t *testing.T) {
	monday := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	r := report{week: anime.Week{Monday: monday, Bili: true}, posts: bilibili.Restricted, at: monday}
	r.week.Days[0] = []anime.Broadcast{{Title: "周一的节目"}}
	r.week.Days[6] = []anime.Broadcast{{Title: "周日的节目", Delayed: true}}
	b := board{posts: &bilibili.Watcher{}}
	b.latest.Store(&r)
	page, err := b.act(t.Context(), plugin.PageParams{Lang: "zh", Action: "day", Value: "6"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(page.Sections[1].Text, "仅显示 B 站") || page.Sections[0].Items[2].Tag.Text != "访问受限" {
		t.Fatalf("backup or anonymous access restriction not disclosed: %+v", page)
	}
	if item := page.Sections[2].Items[0]; item.Title != "周日的节目" || item.Tag.Text != "延期" {
		t.Fatalf("wrong broadcast or lost delay: %+v", item)
	}
	other, err := b.open(t.Context(), plugin.PageParams{Lang: "en"})
	if err != nil || other.Sections[2].Items[0].Title != "周一的节目" || !strings.Contains(other.Sections[1].Title, "Mon") {
		t.Fatalf("another visitor inherited the selected day: %+v, %v", other, err)
	}
	for _, input := range []plugin.PageParams{{Action: "day", Value: "-1"}, {Action: "day", Value: "7"}, {Action: "day", Value: "bad"}, {Action: "follow"}} {
		if _, err := b.act(t.Context(), input); err == nil {
			t.Errorf("accepted invalid page action %+v", input)
		}
	}
}

func TestFailedSchedulesKeepRetryAndNeverClaimAnEmptyDay(t *testing.T) {
	b := board{posts: &bilibili.Watcher{}}
	b.latest.Store(&report{posts: bilibili.Unavailable, at: time.Now()})
	page, err := b.open(t.Context(), plugin.PageParams{Lang: "ja"})
	if err != nil || !strings.Contains(page.Sections[1].Text, "取得できません") || page.Sections[0].Buttons[0].Action != "check" {
		t.Fatalf("missing outage recovery: %+v, %v", page, err)
	}
}
