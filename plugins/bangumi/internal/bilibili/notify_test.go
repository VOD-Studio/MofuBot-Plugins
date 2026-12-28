package bilibili

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/plugintest"
)

func TestSchedulePublishesNewCreatorPostsOnce(t *testing.T) {
	var (
		mu        sync.Mutex
		feeds     = map[string][]byte{"42": makeBiliFeed("42", []testPost{{"90", 1700000100}})}
		subs      []plugin.NotifySubscribeParams
		unsubs    []plugin.NotifyUnsubscribeParams
		scheds    []plugin.ScheduleSpec
		publishes []plugin.NotifyPublishParams
	)
	p := &plugin.Plugin{}
	w := Register(p)
	w.read = func(_ context.Context, address string, _ int64) ([]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		if body := feeds[strings.TrimPrefix(address, biliAPI)]; body != nil {
			return body, nil
		}
		return nil, errors.New("not found")
	}
	p.Init = w.Init

	sess := plugintest.Start(t, p, plugintest.Options{
		Granted: []string{plugin.PermissionSchedule, plugin.PermissionNotify},
		Host: func(_ context.Context, method string, raw json.RawMessage) (any, error) {
			mu.Lock()
			defer mu.Unlock()
			switch method {
			case plugin.MethodHostNotifySubscribe:
				var in plugin.NotifySubscribeParams
				if err := json.Unmarshal(raw, &in); err != nil {
					return nil, err
				}
				subs = append(subs, in)
				return nil, nil
			case plugin.MethodHostNotifyUnsubscribe:
				var in plugin.NotifyUnsubscribeParams
				if err := json.Unmarshal(raw, &in); err != nil {
					return nil, err
				}
				unsubs = append(unsubs, in)
				return nil, nil
			case plugin.MethodHostScheduleSet:
				var in plugin.ScheduleSpec
				if err := json.Unmarshal(raw, &in); err != nil {
					return nil, err
				}
				scheds = append(scheds, in)
				return plugin.ScheduleEntry{ID: in.ID}, nil
			case plugin.MethodHostNotifyPublish:
				var in plugin.NotifyPublishParams
				if err := json.Unmarshal(raw, &in); err != nil {
					return nil, err
				}
				publishes = append(publishes, in)
				return plugin.NotifyResult{Sent: 1}, nil
			default:
				return nil, errors.New("unexpected method: " + method)
			}
		},
	})

	scope := plugin.Scope{SiteID: "site", Owner: "room-1", Room: true, Speaker: "alice"}
	res, err := sess.Command(t.Context(), scope, "bili_follow", "42")
	if err != nil {
		t.Fatalf("follow failed: %v", err)
	}
	if !strings.Contains(res.Text, "自动推送") {
		t.Fatalf("expected auto-notify confirmation, got: %s", res.Text)
	}

	mu.Lock()
	if len(subs) != 1 || subs[0].Topic != "bili:42" || subs[0].Category != "bili" {
		t.Fatalf("unexpected subscriptions: %+v", subs)
	}
	if len(scheds) != 1 || scheds[0].ID != pollScheduleID || scheds[0].IntervalSeconds != pollIntervalSec {
		t.Fatalf("unexpected schedule registrations: %+v", scheds)
	}
	feeds["42"] = makeBiliFeed("42", []testPost{{"95", 1700000200}, {"90", 1700000100}})
	mu.Unlock()

	if err := sess.FireSchedule(t.Context(), plugin.ScheduleFireParams{ID: pollScheduleID}); err != nil {
		t.Fatalf("first schedule fire failed: %v", err)
	}
	// 第二次触发同一批动态不应重复发布。
	if err := sess.FireSchedule(t.Context(), plugin.ScheduleFireParams{ID: pollScheduleID}); err != nil {
		t.Fatalf("second schedule fire failed: %v", err)
	}

	mu.Lock()
	if len(publishes) != 1 || publishes[0].Topic != "bili:42" || publishes[0].IdempotencyKey != "bili:42:95" {
		t.Fatalf("unexpected publishes: %+v", publishes)
	}
	mu.Unlock()

	if _, err := sess.Command(t.Context(), scope, "bili_unfollow", "42"); err != nil {
		t.Fatalf("unfollow failed: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(unsubs) != 1 || unsubs[0].Topic != "bili:42" {
		t.Fatalf("unexpected unsubscribes: %+v", unsubs)
	}
}

func TestFollowDegradesCleanlyWithoutOptionalNotifyPermission(t *testing.T) {
	p := &plugin.Plugin{}
	w := Register(p)
	w.read = func(_ context.Context, _ string, _ int64) ([]byte, error) {
		return makeBiliFeed("42", []testPost{{"90", 1700000100}}), nil
	}
	p.Init = w.Init

	sess := plugintest.Start(t, p, plugintest.Options{
		Host: func(_ context.Context, method string, _ json.RawMessage) (any, error) {
			t.Fatalf("legacy host without schedule/notify must not receive %s", method)
			return nil, nil
		},
	})
	res, err := sess.Command(t.Context(), plugin.Scope{SiteID: "site", Owner: "u1", Speaker: "alice"}, "bili_follow", "42")
	if err != nil {
		t.Fatalf("follow without notify permission failed: %v", err)
	}
	if strings.Contains(res.Text, "自动推送") {
		t.Fatalf("should not promise auto-notify when permission is absent: %s", res.Text)
	}
}
