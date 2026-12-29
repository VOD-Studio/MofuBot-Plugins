package subscription_test

import (
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/subscription"
)

const repo = "owner/project"

var start = time.Date(2026, 1, 2, 6, 0, 0, 0, time.UTC)

func TestBindingAppendsWithoutReplacingDefaultsOrExistingSubscriptions(t *testing.T) {
	root := telegramRoom("platform:pf_abc:-100123", false)
	topic := telegramRoom(root.RoomID+"/456", false)
	topic.GroupID = root.RoomID
	set := issue.Settings{
		Repos: []string{repo, "owner/default", "owner/other"},
		Rooms: map[string][]string{
			"site|platform:pf_abc:-100123":     {"owner/other"},
			"site|platform:pf_abc:-100123/456": {"owner/default", "owner/other"},
		},
	}
	key := "site|platform:pf_abc:-100123/456|owner/project"
	save(t, &set, topic, nil, -1, true, start, "binding-only")
	if _, ok := subscription.Find(set, key); ok {
		t.Fatal("没有勾选通知也创建了订阅")
	}

	// 旧版订阅没有 ID，其中一种事件也没有保存开启时间和版本。
	legacy := issue.Notice{
		Room: topic.RoomRef, Name: "旧话题名", Repo: repo,
		On: []string{issue.OnRelease, issue.OnIssue}, Digest: 8,
		Since:    map[string]time.Time{issue.OnRelease: start, issue.OnDigest: start},
		Versions: map[string]string{issue.OnRelease: "release-old", issue.OnDigest: "digest-old"},
	}
	set.Notices = []issue.Notice{legacy}
	now := start.Add(time.Hour)
	save(t, &set, topic, nil, -1, true, now, "binding-again")
	if got := noticeAt(t, set, key); !reflect.DeepEqual(got, legacy) {
		t.Fatalf("只绑定不应改动旧订阅：%+v", got)
	}
	save(t, &set, topic, []string{issue.OnIssue, issue.OnPrerelease}, -1, true, now, "added")
	got := noticeAt(t, set, key)
	if want := []string{issue.OnRelease, issue.OnIssue, issue.OnPrerelease}; !slices.Equal(got.On, want) || got.Digest != 8 || got.ID != "" {
		t.Fatalf("绑定时重置了原订阅：%+v", got)
	}
	assertProgress(t, got, issue.OnRelease, start, "release-old")
	assertProgress(t, got, issue.OnIssue, time.Time{}, "")
	assertProgress(t, got, issue.OnDigest, start, "digest-old")
	assertProgress(t, got, issue.OnPrerelease, now, "added")

	save(t, &set, topic, nil, 18, true, now.Add(time.Hour), "new-digest-hour")
	got = noticeAt(t, set, key)
	if got.Digest != 18 || !slices.Equal(got.On, []string{issue.OnRelease, issue.OnIssue, issue.OnPrerelease}) {
		t.Fatalf("指定简报时段时误改其他订阅：%+v", got)
	}
	assertProgress(t, got, issue.OnDigest, start, "digest-old")
	if len(set.Notices) != 1 {
		t.Fatalf("重复绑定生成了多条订阅：%+v", set.Notices)
	}
	wantRooms := map[string][]string{
		"site|platform:pf_abc:-100123":     {"owner/other"},
		"site|platform:pf_abc:-100123/456": {"owner/default", "owner/other", repo},
	}
	if !reflect.DeepEqual(set.Rooms, wantRooms) {
		t.Fatalf("绑定顺序或目标被改变：%v", set.Rooms)
	}
}

func TestBindingCanStartNotificationsOnANewTopic(t *testing.T) {
	topic := telegramRoom("telegram:-100123/456", false)
	set := issue.Settings{Repos: []string{repo}}
	save(t, &set, topic, []string{issue.OnPrerelease}, -1, true, start, "first-topic-subscription")
	got := noticeAt(t, set, "site|telegram:-100123/456|owner/project")
	if got.Room != topic.RoomRef || got.ID != "first-topic-subscription" || !slices.Equal(got.On, []string{issue.OnPrerelease}) || got.Digest != -1 {
		t.Fatalf("没有按原话题地址创建订阅：%+v", got)
	}
	assertProgress(t, got, issue.OnPrerelease, start, "first-topic-subscription")
	now := start.Add(time.Hour)
	save(t, &set, topic, nil, 8, true, now, "first-digest")
	got = noticeAt(t, set, "site|telegram:-100123/456|owner/project")
	if got.Digest != 8 {
		t.Fatalf("指定的简报没有启用：%+v", got)
	}
	assertProgress(t, got, issue.OnDigest, now, "first-digest")
	assertProgress(t, got, issue.OnPrerelease, start, "first-topic-subscription")
	if want := map[string][]string{"site|telegram:-100123/456": {repo}}; !reflect.DeepEqual(set.Rooms, want) {
		t.Fatalf("没有按原话题地址绑定仓库：%v", set.Rooms)
	}
}

func TestIndependentSubscriptionReplacesSelectionWithoutGrantingAccess(t *testing.T) {
	personal := telegramRoom("telegram:123", true)
	set := issue.Settings{Repos: []string{repo}}
	key := "site|telegram:123|owner/project"
	save(t, &set, personal, []string{issue.OnRelease, issue.OnPull}, 8, false, start, "first")
	got := noticeAt(t, set, key)
	if !got.Direct || got.ID != "first" || subscription.Key(got) != key {
		t.Fatalf("不能找到并区分新建的私聊订阅：%+v", got)
	}
	assertProgress(t, got, issue.OnRelease, start, "first")
	assertProgress(t, got, issue.OnDigest, start, "first")

	save(t, &set, personal, []string{issue.OnRelease, issue.OnPull}, 13, false, start.Add(time.Hour), "new-hour")
	got = noticeAt(t, set, key)
	if got.Digest != 13 || got.ID != "first" {
		t.Fatalf("更改简报时间时重建了订阅：%+v", got)
	}
	assertProgress(t, got, issue.OnRelease, start, "first")
	assertProgress(t, got, issue.OnDigest, start, "first")

	save(t, &set, personal, []string{issue.OnPull}, -1, false, start.Add(2*time.Hour), "disabled")
	got = noticeAt(t, set, key)
	if !slices.Equal(got.On, []string{issue.OnPull}) || got.Digest != -1 {
		t.Fatalf("独立保存没替换选项：%+v", got)
	}
	assertProgress(t, got, issue.OnRelease, time.Time{}, "")
	assertProgress(t, got, issue.OnDigest, time.Time{}, "")

	now := start.Add(3 * time.Hour)
	save(t, &set, personal, []string{issue.OnRelease, issue.OnPull}, 13, false, now, "enabled-again")
	got = noticeAt(t, set, key)
	if got.ID != "first" || len(set.Rooms) != 0 {
		t.Fatalf("独立保存重建了订阅或加上了群绑定：%+v", set)
	}
	assertProgress(t, got, issue.OnRelease, now, "enabled-again")
	assertProgress(t, got, issue.OnDigest, now, "enabled-again")
	assertProgress(t, got, issue.OnPull, start, "first")
}

func TestSaveRejectsUnavailableRepositoryOrTarget(t *testing.T) {
	group := telegramRoom("telegram:-100123/456", false)
	otherPlatform := group
	otherPlatform.Platform = "QQ"
	missingAddress := group
	missingAddress.RoomID, missingAddress.GroupID = "", "telegram:-100123"
	for _, tc := range []struct {
		name, repo string
		room       plugin.ChatRoom
		bind       bool
		want       error
	}{
		{"仓库已移除", "owner/removed", group, true, subscription.ErrRepository},
		{"不向其他平台绑定", repo, otherPlatform, true, subscription.ErrTarget},
		{"不向其他平台订阅", repo, otherPlatform, false, subscription.ErrTarget},
		{"不向私聊绑定", repo, telegramRoom("telegram:123", true), true, subscription.ErrTarget},
		{"不回退到群地址", repo, missingAddress, true, subscription.ErrTarget},
	} {
		t.Run(tc.name, func(t *testing.T) {
			set := issue.Settings{Repos: []string{repo}}
			if err := subscription.Save(&set, tc.room, tc.repo, []string{issue.OnRelease}, -1, tc.bind, start, "new"); !errors.Is(err, tc.want) {
				t.Fatalf("Save 错误 = %v，想要 %v", err, tc.want)
			}
			if len(set.Rooms) != 0 || len(set.Notices) != 0 {
				t.Fatalf("错误仍留下了绑定或订阅：%+v", set)
			}
		})
	}
}

func TestStopOnlyRemovesSelectedSubscriptionAndNextSubscriptionGetsNewID(t *testing.T) {
	topic := telegramRoom("telegram:-100123/456", false)
	other := issue.Notice{Room: topic.RoomRef, Repo: "owner/other", Digest: 8}
	root := issue.Notice{Room: telegramRoom("telegram:-100123", false).RoomRef, Repo: repo, Digest: 8}
	set := issue.Settings{Repos: []string{repo}, Notices: []issue.Notice{root, other}}
	key := "site|telegram:-100123/456|owner/project"
	save(t, &set, topic, []string{issue.OnRelease}, -1, true, start, "first")
	stamp := subscription.Stamp(noticeAt(t, set, key))

	subscription.Stop(&set, key)
	if _, ok := subscription.Find(set, key); ok || !reflect.DeepEqual(set.Notices, []issue.Notice{root, other}) {
		t.Fatalf("取消订阅误改其他目标或仓库：%+v", set.Notices)
	}
	if got := set.Rooms["site|telegram:-100123/456"]; !slices.Equal(got, []string{repo}) {
		t.Fatalf("取消订阅移除了 /issue 绑定：%v", set.Rooms)
	}
	save(t, &set, topic, []string{issue.OnRelease}, -1, false, start, "second")
	got := noticeAt(t, set, key)
	if got.ID != "second" || subscription.Stamp(got) == stamp {
		t.Fatalf("重订沿用了旧订阅身份：%+v", got)
	}
	assertProgress(t, got, issue.OnRelease, start, "second")
}

func TestStampInvalidatesConfirmationOnSubscriptionChanges(t *testing.T) {
	v := issue.Notice{
		ID: "original-confirmation-identity", Room: telegramRoom("telegram:-100123/456", false).RoomRef,
		Name: "原来的更新频道名", Repo: repo, On: []string{issue.OnPull, issue.OnRelease}, Digest: 8,
		Since:    map[string]time.Time{issue.OnRelease: start, issue.OnPull: start.Add(time.Hour)},
		Versions: map[string]string{issue.OnRelease: "release", issue.OnPull: "pull"},
	}
	stamp := subscription.Stamp(v)
	if stamp == "" || strings.Contains(stamp, v.Name) || strings.Contains(stamp, v.ID) || strings.Contains(stamp, v.Repo) {
		t.Fatalf("确认指纹为空或带有订阅原文：%q", stamp)
	}
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var loaded issue.Notice
	if err := json.Unmarshal(data, &loaded); err != nil {
		t.Fatal(err)
	}
	if got := subscription.Stamp(loaded); got != stamp {
		t.Fatalf("重新读取同一订阅后指纹改变：%q → %q", stamp, got)
	}
	changes := map[string]func(*issue.Notice){
		"id":       func(n *issue.Notice) { n.ID = "" },
		"name":     func(n *issue.Notice) { n.Name = "新名称" },
		"site":     func(n *issue.Notice) { n.Room.SiteID = "another-site" },
		"room":     func(n *issue.Notice) { n.Room.RoomID = "telegram:-100123/789" },
		"direct":   func(n *issue.Notice) { n.Direct = true },
		"repo":     func(n *issue.Notice) { n.Repo = "owner/other" },
		"on":       func(n *issue.Notice) { n.On = []string{issue.OnPull} },
		"digest":   func(n *issue.Notice) { n.Digest = 23 },
		"since":    func(n *issue.Notice) { n.Since[issue.OnRelease] = start.Add(time.Second) },
		"versions": func(n *issue.Notice) { n.Versions[issue.OnRelease] = "restarted" },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			n := v
			n.Since, n.Versions = maps.Clone(v.Since), maps.Clone(v.Versions)
			change(&n)
			if subscription.Stamp(n) == stamp {
				t.Fatal("旧确认仍对改动后的订阅有效")
			}
		})
	}
}

func save(t *testing.T, set *issue.Settings, room plugin.ChatRoom, on []string, digest int, bind bool, now time.Time, version string) {
	t.Helper()
	if err := subscription.Save(set, room, repo, on, digest, bind, now, version); err != nil {
		t.Fatal(err)
	}
}

func noticeAt(t *testing.T, set issue.Settings, key string) issue.Notice {
	t.Helper()
	got, ok := subscription.Find(set, key)
	if !ok {
		t.Fatalf("没找到订阅 %q：%+v", key, set.Notices)
	}
	return got
}

func assertProgress(t *testing.T, got issue.Notice, kind string, since time.Time, version string) {
	t.Helper()
	if at, ver := got.Since[kind], got.Versions[kind]; !at.Equal(since) || ver != version {
		t.Fatalf("%s 的开始时间/版本 = %s / %q，想要 %s / %q", kind, at, ver, since, version)
	}
}
