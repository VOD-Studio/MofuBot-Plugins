package guard

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/plugintest"
	"github.com/VOD-Studio/mofubot/sdk/plugin/ui"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

func TestModerationRoomAppChecksBoundRoomAndLiveManager(t *testing.T) {
	var demoted atomic.Bool
	f := startHost(t, nil, func(room *plugintest.Room, ctx context.Context, method string, raw json.RawMessage) (any, error) {
		if method == plugin.MethodHostChatPeople && demoted.Load() {
			return []plugin.ChatPerson{}, nil
		}
		return room.Host(ctx, method, raw)
	})
	local := record.Case{
		Group: telegram.Group{SiteID: f.room.SiteID, GroupID: f.room.RoomID}, Room: f.room.RoomRef, At: f.at.Unix(), Person: stranger, Kind: record.KindReport, State: record.Done, Action: record.Ban,
		Text: "private original text", By: "secret reporter name", Reporters: []string{"secret reporter id"}, History: []string{"secret audit record"}, Appeal: "private appeal grounds", AppealState: record.AppealPending,
	}
	putReviewCase(t, f, "local", local)
	foreign := local
	foreign.GroupID, foreign.Room.RoomID, foreign.Text = "platform:pf_test:-2002", "platform:pf_test:-2002", "other group evidence"
	putReviewCase(t, f, "different-room", foreign)
	foreign = local
	foreign.SiteID, foreign.Room.SiteID, foreign.Text = "other-site", "other-site", "other site evidence"
	putReviewCase(t, f, "different-site", foreign)
	foreign = local
	foreign.GroupID, foreign.Room.RoomID, foreign.Text = "platform:pf_2:-1001", "platform:pf_2:-1001", "other bot evidence"
	putReviewCase(t, f, "different-bot", foreign)
	viewer := plugin.Viewer{Audience: plugin.ForRoom, SiteID: f.room.SiteID, RoomID: f.room.RoomID, Manage: true, UserID: owner.ID, Name: owner.Name}
	open := func(surface, lang, path string, v plugin.Viewer) string {
		t.Helper()
		view, err := f.Open(t.Context(), plugin.UIRequest{UI: surface, Viewer: v, Lang: lang, Route: plugin.Route{Path: path, Query: map[string]string{"group": "other-site|" + f.room.RoomID}}})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(view)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	for _, lang := range []string{"zh", "en", "ja"} {
		raw := open("room", lang, "/appeals", viewer)
		if !strings.Contains(raw, "private original text") || !strings.Contains(raw, "private appeal grounds") || !strings.Contains(raw, record.AcceptAppeal) || !strings.Contains(raw, `"confirm"`) || strings.Contains(raw, "secret ") || strings.Contains(raw, "other group evidence") || strings.Contains(raw, "other site evidence") || strings.Contains(raw, "other bot evidence") {
			t.Fatalf("%s scoped appeal details: %s", lang, raw)
		}
	}
	for _, edit := range []func(*plugin.Viewer){
		func(v *plugin.Viewer) { v.Manage = false },
		func(v *plugin.Viewer) { v.Audience = plugin.ForAdmin },
		func(v *plugin.Viewer) { v.SiteID = "other-site" },
		func(v *plugin.Viewer) { v.RoomID = "platform:pf_2:-1001" },
		func(v *plugin.Viewer) { v.UserID = "user:linked" },
	} {
		copied := viewer
		edit(&copied)
		if raw := open("room", "en", "/appeals", copied); strings.Contains(raw, "evidence") || strings.Contains(raw, "private ") || strings.Contains(raw, record.AcceptAppeal) {
			t.Fatalf("privileged details to mismatched viewer: %s", raw)
		}
	}
	if raw := open("desk", "en", "/appeals", viewer); strings.Contains(raw, "other site evidence") {
		t.Fatalf("room administrator gained access to the global desk: %s", raw)
	}
	act := func(id string) string {
		t.Helper()
		r, err := f.Act(t.Context(), plugin.UIRequest{UI: "room", Viewer: viewer, Lang: "en", Action: "decide", Args: map[string]any{"id": id, "group": foreign.Key(), "action": record.RejectAppeal}})
		if err != nil || r.Toast == nil {
			t.Fatalf("missing action response: %+v %v", r, err)
		}
		return r.Toast.Text
	}
	for _, id := range []string{"different-room", "different-bot", "different-site"} {
		if got := act(id); got == "Appeal denied" || getReviewCase(t, f, id).AppealState != record.AppealPending {
			t.Fatalf("wrote outside the room: %s %q", id, got)
		}
	}
	demoted.Store(true)
	if raw := open("room", "en", "/appeals", viewer); strings.Contains(raw, "private ") || strings.Contains(raw, record.AcceptAppeal) {
		t.Fatalf("stale viewer read privileged details: %s", raw)
	}
	if got := act("local"); got == "Appeal denied" || getReviewCase(t, f, "local").AppealState != record.AppealPending {
		t.Fatalf("stale viewer performed an action: %q", got)
	}
	demoted.Store(false)
	if got := act("local"); got != "Appeal denied" || getReviewCase(t, f, "local").ActorID != owner.ID {
		t.Fatalf("current manager could not decide case: %q", got)
	}
	if raw := open("room", "en", "/appeals", viewer); !strings.Contains(raw, "Nothing here") || strings.Contains(raw, "private original text") {
		t.Fatalf("empty pending view after review: %s", raw)
	}
	f.expect()
	pending := local
	pending.State, pending.Action, pending.Kind, pending.AppealState = record.Waiting, record.Hold, record.KindAd, ""
	putReviewCase(t, f, "waiting", pending)
	var view ui.View
	if err := json.Unmarshal([]byte(open("room", "en", "/", viewer)), &view); err != nil {
		t.Fatal(err)
	}
	choices := map[string]*ui.Confirm{}
	for _, node := range view.Children {
		if log, ok := node.(ui.Timeline); ok {
			for _, moment := range log.Items {
				if moment.Key == "waiting" {
					for _, item := range moment.Menu {
						if action, ok := item.Action.Args["action"].(string); ok {
							choices[action] = item.Action.Confirm
						}
					}
				}
			}
		}
	}
	for _, action := range []string{record.Ban, record.Mute, record.Hold, record.Kick} {
		if confirm := choices[action]; confirm == nil || !strings.Contains(confirm.Title, stranger.Name+" @"+stranger.Username) {
			t.Fatalf("%s did not require confirmation naming the real target: %+v", action, confirm)
		}
	}
}

func TestPrivateModerationPanelRechecksCallerAndNeverPostsCaseInGroup(t *testing.T) {
	var demoted atomic.Bool
	var blocked atomic.Bool
	f := startHost(t, nil, func(room *plugintest.Room, ctx context.Context, method string, raw json.RawMessage) (any, error) {
		switch method {
		case plugin.MethodHostLink:
			return plugin.HostLinkResult{URL: "https://t.me/test?start=app-room"}, nil
		case plugin.MethodHostChatPeople:
			if demoted.Load() {
				return []plugin.ChatPerson{}, nil
			}
		case plugin.MethodHostChatSend:
			if blocked.Load() {
				return nil, plugintest.Refused("no private chat")
			}
			out, err := room.Host(ctx, method, raw)
			if err != nil {
				return nil, err
			}
			sent := out.(plugin.ChatSent)
			sent.Room.RoomID = strings.Replace(sent.Room.RoomID, ":telegram:", ":", 1)
			return sent, nil
		}
		return room.Host(ctx, method, raw)
	})
	putReviewCase(t, f, "admin-case", record.Case{Group: telegram.Group{SiteID: f.room.SiteID, GroupID: f.room.RoomID}, Room: f.room.RoomRef, At: f.at.Unix(), Kind: record.KindReport, State: record.Waiting, Text: "never show case evidence here"})
	command := func() string {
		t.Helper()
		msg := plugin.ChatMessage{Room: f.room.RoomRef, RoomName: f.room.Name, GroupID: f.room.RoomID, Sender: owner}
		r, err := f.Command(t.Context(), plugin.Scope{SiteID: msg.Room.SiteID, RoomID: msg.Room.RoomID, Message: &msg, Lang: "en"}, "moderation", "")
		if err != nil {
			t.Fatal(err)
		}
		return r.Text
	}
	if text := command(); strings.Contains(text, f.room.Name) || strings.Contains(text, "admin-case") || !strings.Contains(text, "sent the panel privately") {
		t.Fatalf("unsafe group reply: %q", text)
	}
	post := f.room.Posts()[0]
	if post.Person != owner.ID || len(post.Buttons) != 2 || post.Buttons[1][0].URL != "https://t.me/test?start=app-room" {
		t.Fatalf("private panel or app link missing: %+v", post)
	}
	dm := plugin.RoomRef{SiteID: f.room.SiteID, RoomID: "platform:pf_test:1"}
	press := plugin.PressParams{Room: dm, Person: owner, MessageID: post.MessageID, Data: post.Buttons[0][1].Data}
	bad := press
	bad.Person = helper
	if _, err := f.g.press(t.Context(), bad); err != nil || f.room.Posts()[0].Text != post.Text {
		t.Fatalf("a second admin used the first admin's callback: %v", err)
	}
	bad = press
	bad.MessageID = "wrong-message"
	if _, err := f.g.press(t.Context(), bad); err != nil || f.room.Posts()[0].Text != post.Text {
		t.Fatalf("callback worked outside the issued message: %v", err)
	}
	if _, err := f.g.press(t.Context(), press); err != nil || !strings.Contains(f.room.Posts()[0].Text, "admin-case") || strings.Contains(f.room.Posts()[0].Text, "case evidence") {
		t.Fatalf("private queue should list the case but not its contents: %v %+v", err, f.room.Posts())
	}
	demoted.Store(true)
	if r, err := f.g.press(t.Context(), press); err != nil || !r.Alert || strings.Contains(f.room.Posts()[0].Text, "admin-case") {
		t.Fatalf("demoted admin retained use of stale panel: %+v %v", r, err)
	}
	demoted.Store(false)
	blocked.Store(true)
	if text := command(); !strings.Contains(text, "/apps") || strings.Contains(text, "admin-case") {
		t.Fatalf("failed private delivery should only refer to /apps: %q", text)
	}
}
