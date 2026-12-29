package guard

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/plugintest"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

func putReviewCase(t *testing.T, f *fake, id string, c record.Case) {
	t.Helper()
	if err := record.Cases.Put(t.Context(), f.g.host, id, c); err != nil {
		t.Fatal(err)
	}
}

func getReviewCase(t *testing.T, f *fake, id string) record.Case {
	t.Helper()
	c, found, err := record.Cases.Get(t.Context(), f.g.host, id)
	if err != nil || !found {
		t.Fatalf("%s: %v (found=%t)", id, err, found)
	}
	return c
}

func TestAppealOwnerAndPlatformAccount(t *testing.T) {
	f := start(t, nil)
	group := telegram.Group{SiteID: f.room.SiteID, GroupID: f.room.RoomID}
	c := record.Case{Group: group, Room: f.room.RoomRef, Person: stranger, RoomName: "Private group", Kind: record.KindManual, State: record.Done, Action: record.Ban, At: f.at.Unix(), Text: "case-evidence", By: "reporter-name", Reporters: []string{"reporter-id"}}
	putReviewCase(t, f, "mine", c)
	other := c
	other.Group, other.Room, other.RoomName = telegram.Group{SiteID: group.SiteID, GroupID: "platform:pf_other:-1001"}, plugin.RoomRef{SiteID: group.SiteID, RoomID: "platform:pf_other:-1001"}, "Other bot"
	putReviewCase(t, f, "other-bot", other)
	other = c
	other.SiteID, other.Room.SiteID, other.RoomName = "other-site", "other-site", "Other site"
	putReviewCase(t, f, "other-site", other)
	other = c
	other.Person, other.RoomName = helper, "Other person's record"
	putReviewCase(t, f, "other-person", other)
	other = c
	other.State = record.Trial
	putReviewCase(t, f, "trial", other)
	other = c
	other.Kind = record.KindExternal
	putReviewCase(t, f, "external", other)
	dm := plugin.RoomRef{SiteID: group.SiteID, RoomID: "platform:pf_test:50"}
	command := func(room plugin.RoomRef, sender plugin.ChatPerson, direct bool, args string) string {
		t.Helper()
		msg := plugin.ChatMessage{Room: room, Sender: sender, Direct: direct}
		out, err := f.Command(t.Context(), plugin.Scope{SiteID: room.SiteID, RoomID: room.RoomID, Speaker: stranger.ID, Message: &msg, Lang: "en"}, "appeal", args)
		if err != nil {
			t.Fatal(err)
		}
		return out.Text
	}
	if text := command(dm, stranger, true, ""); !strings.Contains(text, "mine") || strings.Contains(text, "case-evidence") || strings.Contains(text, "reporter-") || strings.Contains(text, "Other") || strings.Contains(text, "trial") || strings.Contains(text, "external") {
		t.Fatalf("isolated personal list: %q", text)
	}
	for _, attempt := range []struct {
		room   plugin.RoomRef
		sender plugin.ChatPerson
		direct bool
		id     string
	}{
		{dm, stranger, true, "other-bot"},
		{dm, stranger, true, "other-site"},
		{dm, stranger, true, "other-person"},
		{dm, stranger, true, "trial"},
		{dm, stranger, true, "external"},
		{dm, helper, true, "mine"},
		{f.room.RoomRef, stranger, false, "mine"},
	} {
		out := command(attempt.room, attempt.sender, attempt.direct, attempt.id+" not mine")
		if strings.Contains(out, "awaiting") || strings.Contains(out, "Private group") {
			t.Fatalf("disclosed another case: %q", out)
		}
	}
	if seen := getReviewCase(t, f, "mine"); seen.AppealState != "" {
		t.Fatalf("forged request created an appeal: %+v", seen)
	}
	command(dm, stranger, true, "mine 我没有发布垃圾广告") // A banned member can still appeal in a private conversation.
	command(dm, stranger, true, "mine replacement")
	if seen := getReviewCase(t, f, "mine"); seen.AppealState != record.AppealPending || seen.Appeal != "我没有发布垃圾广告" {
		t.Fatalf("appeal was not preserved: %+v", seen)
	}
	post := f.room.Posts()[0]
	if post.Room != dm || post.Person != "" || len(post.Buttons) != 1 || len(post.Buttons[0]) != 1 {
		t.Fatalf("appeal receipt was not sent privately: %+v", post)
	}
	for _, room := range []plugin.RoomRef{f.room.RoomRef, {SiteID: "elsewhere", RoomID: dm.RoomID}, {SiteID: dm.SiteID, RoomID: "platform:pf_other:50"}} {
		r, err := f.g.press(t.Context(), plugin.PressParams{Scope: plugin.Scope{Lang: "en"}, Room: room, Person: stranger, Data: post.Buttons[0][0].Data})
		if err != nil || strings.Contains(r.Toast, "Awaiting") {
			t.Fatalf("status leaked from wrong scope: %+v %v", r, err)
		}
	}
	for lang, want := range map[string]string{"en": "Awaiting review", "": "等待复核"} {
		r, err := f.g.press(t.Context(), plugin.PressParams{Scope: plugin.Scope{Lang: lang}, Room: dm, Person: stranger, Data: post.Buttons[0][0].Data})
		if err != nil || r.Toast != want {
			t.Fatalf("legitimate owner cannot read their status (%q): %+v %v", lang, r, err)
		}
	}
}

func TestAppealReviewKeepsOtherSanctionsAndCannotBeRepeated(t *testing.T) {
	f := startHost(t, nil, func(room *plugintest.Room, ctx context.Context, method string, in json.RawMessage) (any, error) {
		if method == plugin.MethodHostChatPeople {
			var req plugin.ChatPeopleParams
			if err := json.Unmarshal(in, &req); err != nil {
				return nil, err
			}
			if req.ID == stranger.ID || req.ID == "telegram:51" {
				return []plugin.ChatPerson{}, nil // The member is no longer in the group.
			}
		}
		return room.Host(ctx, method, in)
	})
	group := telegram.Group{SiteID: f.room.SiteID, GroupID: f.room.RoomID}
	c := record.Case{Group: group, Room: f.room.RoomRef, Person: stranger, At: f.at.Add(-2 * time.Hour).Unix(), AppliedAt: f.at.Add(-2 * time.Hour).UnixNano(), Kind: record.KindManual, State: record.Done, Action: record.Ban, Appeal: "please review", AppealState: record.AppealPending}
	putReviewCase(t, f, "original", c)
	newer := c
	newer.At, newer.AppliedAt, newer.Kind, newer.AppealState = f.at.Unix(), f.at.UnixNano(), record.KindExternal, ""
	putReviewCase(t, f, "newer-external", newer)
	if _, err := f.g.review.Decide(t.Context(), "original", record.AcceptAppeal, "desk", nil); err == nil {
		t.Fatal("an older appeal overrode an external ban")
	}
	if got := getReviewCase(t, f, "original"); got.AppealState != record.AppealPending || got.Misjudged {
		t.Fatalf("failed review was marked complete: %+v", got)
	}
	f.expect()
	if _, err := f.g.review.Decide(t.Context(), "original", record.RejectAppeal, "desk", nil); err != nil {
		t.Fatal(err)
	}
	if got := getReviewCase(t, f, "original"); got.AppealState != record.AppealRejected || got.Misjudged || got.Reviewer != "desk" {
		t.Fatalf("rejection changed the sanction or false-positive count: %+v", got)
	}
	if _, err := f.g.review.Decide(t.Context(), "original", record.AcceptAppeal, "different reviewer", nil); err == nil {
		t.Fatal("another reviewer could replace a completed decision")
	}
	f.expect()
	c.Person = plugin.ChatPerson{ID: "telegram:51", Name: "Another member"}
	c.Last, c.ActorID = owner.Name, owner.ID
	c.Audit(f.at.Add(-2*time.Hour), record.AuditActor(owner.Name, owner.ID), "指令：封禁")
	putReviewCase(t, f, "accepted", c)
	if _, err := f.g.review.Decide(t.Context(), "accepted", record.AcceptAppeal, "desk", nil); err != nil {
		t.Fatal(err)
	}
	reviewed := getReviewCase(t, f, "accepted")
	if reviewed.AppealState != record.AppealAccepted || reviewed.State != record.Undone || !reviewed.Misjudged || reviewed.AppealReviewedAt != f.at.Unix() || reviewed.Reviewer != "desk" {
		t.Fatalf("successful reversal did not review the exact case: %+v", reviewed)
	}
	if reviewed.ActorID != "" || reviewed.Last != "desk" || len(reviewed.History) != 2 ||
		!strings.Contains(reviewed.History[0], owner.ID) || !strings.Contains(reviewed.History[1], "desk") {
		t.Fatalf("后台复核不能冒用原管理员编号，也不能抹掉原处罚人：%+v", reviewed)
	}
	f.expect("unban telegram:51 0")
	irreversible := c
	irreversible.Action, irreversible.Person.ID = record.Kick, "telegram:52"
	putReviewCase(t, f, "merits-only", irreversible)
	if _, err := f.g.review.Decide(t.Context(), "merits-only", record.AcceptAppeal, "desk", nil); err != nil {
		t.Fatal(err)
	}
	if got := getReviewCase(t, f, "merits-only"); !got.Misjudged || got.State != record.Done || got.Action != record.Kick {
		t.Fatalf("accepting an irreversible case must not claim the member was restored: %+v", got)
	}
	f.expect("unban telegram:51 0")
}
