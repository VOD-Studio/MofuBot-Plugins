package bilibili

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

func TestAdminCheckUsesConfiguredSourceAndNeverReadsFollows(t *testing.T) {
	for _, tc := range []struct {
		base, target, data string
		want               PostStatus
	}{
		{"", biliAPI + "946974", `{"code":-352}`, Restricted},
		{"", biliAPI + "946974", `{"code":0,"data":{"items":[]}}`, Available},
		{"https://rss.example.com", "https://rss.example.com/bilibili/user/dynamic/946974", `<rss version="2.0"><channel><link>https://space.bilibili.com/946974/dynamic</link></channel></rss>`, Available},
		{"https://rss.example.com", "https://rss.example.com/bilibili/user/dynamic/946974", `<html>blocked</html>`, Unavailable},
	} {
		w := Watcher{slots: make(chan struct{}, 1), read: func(_ context.Context, address string, _ int64) ([]byte, error) {
			if address != tc.target {
				t.Fatalf("unexpected destination: %s", address)
			}
			return []byte(tc.data), nil
		}}
		config := map[string]any{"rsshub_base_url": tc.base}
		if err := w.Init(t.Context(), nil, plugin.InitializeParams{DataDir: t.TempDir(), Config: config}); err != nil {
			t.Fatal(err)
		}
		if got := w.CheckPosts(t.Context()); got != tc.want || w.UsesRSSHub() != (tc.base != "") {
			t.Errorf("check %s: %v, want %v", tc.target, got, tc.want)
		}
	}
}

func TestBareBiliGivesLocalHelpWithoutRelaxingUIDChecks(t *testing.T) {
	p := testPlugin(t, nil, func(context.Context, string, int64) ([]byte, error) {
		t.Fatal("help and invalid requests must not contact Bilibili")
		return nil, nil
	})
	for _, arg := range []string{"", "  \t"} {
		text, err := runCommand(t, p, t.Context(), plugin.Scope{}, "bili", arg)
		if err != nil || !strings.Contains(text, "/bili 946974") || !strings.Contains(text, "/bili_updates") {
			t.Fatalf("bili %q: %q, %v", arg, text, err)
		}
	}
	for cmd, arg := range map[string]string{"bili": "abc", "bili_follow": "", "bili_unfollow": ""} {
		if _, err := runCommand(t, p, t.Context(), plugin.Scope{}, cmd, arg); !errors.Is(err, errUID) {
			t.Errorf("/%s %s: %v", cmd, arg, err)
		}
	}
	if _, err := runTool(t, p, t.Context(), plugin.Scope{}, "bilibili_latest", json.RawMessage(`{}`)); !errors.Is(err, errUID) {
		t.Errorf("latest without a UID: %v", err)
	}
}

func TestUpdateKeepsFailedSourceAndDrainsCachedEntries(t *testing.T) {
	ctx := t.Context()
	scope := plugin.Scope{SiteID: "site", Owner: "room", Speaker: "alice"}
	feeds := map[string][]byte{
		"42": makeBiliFeed("42", []testPost{{"90", 1700000100}, {"80", 1700000000}}),
		"73": makeBiliFeed("73", []testPost{{"200", 1700000100}}),
	}
	p := testPlugin(t, nil, func(_ context.Context, address string, _ int64) ([]byte, error) {
		if body := feeds[strings.TrimPrefix(address, biliAPI)]; body != nil {
			return body, nil
		}
		return nil, errors.New("upstream failed")
	})
	for _, uid := range []string{"42", "73"} {
		result, err := runCommand(t, p, ctx, scope, "bili_follow", uid)
		if err != nil || !strings.Contains(result, "建立基线") {
			t.Fatalf("follow %s: %s, %v", uid, result, err)
		}
	}
	delete(feeds, "42")
	feeds["73"] = makeBiliFeed("73", []testPost{{"200", 1700000100}, {"204", 1700000500}, {"201", 1700000200}, {"203", 1700000400}, {"202", 1700000300}})
	first, err := runCommand(t, p, ctx, scope, "bili_updates", "")
	if err != nil || !strings.Contains(first, "未更改更新记录") || !strings.Contains(first, "还有 1 条") {
		t.Fatalf("partial update: %q, %v", first, err)
	}
	assertLinks(t, first, []string{"201", "202", "203"}, []string{"200", "204"})

	// The fourth post is no longer obtainable from the source, but must still be delivered.
	delete(feeds, "73")
	feeds["42"] = makeBiliFeed("42", []testPost{{"98", 1700000800}, {"81", 1700000050}, {"90", 1700000100}, {"80", 1700000900}})
	second, err := runCommand(t, p, ctx, scope, "bili_updates", "")
	if err != nil || strings.Contains(second, "未更改更新记录") {
		t.Fatalf("recovery and queued result: %q, %v", second, err)
	}
	assertLinks(t, second, []string{"98", "204"}, []string{"80", "81", "90", "201"})

	// Publication time is behind the most recent delivered post, but this stable ID is unseen.
	feeds["42"] = makeBiliFeed("42", []testPost{{"98", 1700000800}, {"97", 1700000300}, {"90", 1700000100}})
	third, err := runCommand(t, p, ctx, scope, "bili_updates", "42")
	if err != nil {
		t.Fatal(err)
	}
	assertLinks(t, third, []string{"97"}, []string{"90", "98", "204"})
}

func TestPersonalFollowsUseSiteAndSpeakerAndDoNotSendInvalidInputs(t *testing.T) {
	ctx := t.Context()
	scope := plugin.Scope{SiteID: "site", Owner: "room", Speaker: "alice"}
	calls := 0
	p := testPlugin(t, map[string]any{"rsshub_base_url": "https://rss.example.com/prefix"}, func(_ context.Context, address string, _ int64) ([]byte, error) {
		calls++
		if address != "https://rss.example.com/prefix/bilibili/user/dynamic/42" {
			t.Errorf("unexpected request: %s", address)
		}
		return []byte(`<rss version="2.0"><channel><link>https://space.bilibili.com/42/dynamic</link></channel></rss>`), nil
	})
	for _, bad := range []json.RawMessage{
		json.RawMessage(`{"uid":"https://evil.example/42"}`), json.RawMessage(`{"uid":42}`),
		json.RawMessage(`{"uid":"42","base":"https://evil.example"}`), json.RawMessage(`{"uid":"18446744073709551616"}`),
	} {
		if _, err := runTool(t, p, ctx, scope, "bilibili_follow", bad); err == nil {
			t.Errorf("accepted invalid tool arguments %s", bad)
		}
	}
	anonymous := scope
	anonymous.Speaker = ""
	if _, err := runCommand(t, p, ctx, anonymous, "bili_follow", "42"); err == nil || calls != 0 {
		t.Fatalf("anonymous or invalid request reached the upstream: %d calls, %v", calls, err)
	}
	if _, err := runTool(t, p, ctx, scope, "bilibili_follow", json.RawMessage(`{"uid":"42"}`)); err != nil {
		t.Fatal(err)
	}

	for _, other := range []plugin.Scope{
		{SiteID: scope.SiteID, Owner: scope.Owner, Speaker: "bob"},
		{SiteID: "another-site", Owner: scope.Owner, Speaker: scope.Speaker},
	} {
		result, err := runCommand(t, p, ctx, other, "bili_list", "")
		if err != nil || strings.Contains(result, "/42/") {
			t.Fatalf("another site's or speaker's follow leaked: %q, %v", result, err)
		}
	}
	if result, err := runCommand(t, p, ctx, scope, "bili_list", ""); err != nil || !strings.Contains(result, "https://space.bilibili.com/42/dynamic") {
		t.Fatalf("follow missing from own list: %q, %v", result, err)
	}
	if _, err := runCommand(t, p, ctx, scope, "bili_unfollow", "42"); err != nil {
		t.Fatal(err)
	}
	if result, err := runCommand(t, p, ctx, scope, "bili_list", ""); err != nil || strings.Contains(result, "/42/") || calls != 1 {
		t.Fatalf("unfollow did not remain local or remove UP: %q, %d calls, %v", result, calls, err)
	}
}

func TestSeenWindowDoesNotReintroduceOlderPosts(t *testing.T) {
	const base int64 = 1700000000
	up := newFollow("42", []dynamic{{ID: "1", When: base}}, base)
	for i := 2; i <= maxSeen+8; i++ {
		up.enqueue([]dynamic{{ID: strconv.Itoa(i), When: base + int64(i)}})
		up.Pending = nil // Each simulated request delivered its one new post.
	}
	up.enqueue([]dynamic{{ID: "4", When: base + 4}, {ID: "1000", When: base + 20}})
	if len(up.Pending) != 1 || up.Pending[0].ID != "1000" {
		t.Fatalf("forgotten history was rediscovered or eligible out-of-order post was ignored: %+v", up.Pending)
	}
}

type testPost struct {
	id   string
	when int64
}

func makeBiliFeed(uid string, posts []testPost) []byte {
	var body strings.Builder
	body.WriteString(`{"code":0,"data":{"items":[`)
	for i, post := range posts {
		if i > 0 {
			body.WriteByte(',')
		}
		fmt.Fprintf(&body, `{"id_str":%q,"type":"DYNAMIC_TYPE_WORD","modules":{"module_author":{"mid":%s,"pub_ts":%d},"module_dynamic":{"desc":{"text":"正文"}}}}`, post.id, uid, post.when)
	}
	body.WriteString(`]}}`)
	return []byte(body.String())
}

func testPlugin(t *testing.T, config map[string]any, read func(context.Context, string, int64) ([]byte, error)) *plugin.Plugin {
	t.Helper()
	p := &plugin.Plugin{}
	w := Watcher{read: read, slots: make(chan struct{}, 4)}
	w.register(p)
	if err := w.Init(t.Context(), nil, plugin.InitializeParams{DataDir: t.TempDir(), Config: config}); err != nil {
		t.Fatal(err)
	}
	return p
}

func runCommand(t *testing.T, p *plugin.Plugin, ctx context.Context, scope plugin.Scope, name, arg string) (string, error) {
	t.Helper()
	for _, cmd := range p.Commands {
		if cmd.Name == name {
			result, err := cmd.Run(ctx, arg, scope)
			return result.Text, err
		}
	}
	t.Fatalf("command %s is missing", name)
	return "", nil
}

func runTool(t *testing.T, p *plugin.Plugin, ctx context.Context, scope plugin.Scope, name string, args json.RawMessage) (string, error) {
	t.Helper()
	for _, tool := range p.Tools {
		if tool.Name == name {
			result, err := tool.Run(ctx, args, scope)
			return result.Text, err
		}
	}
	t.Fatalf("tool %s is missing", name)
	return "", nil
}

func assertLinks(t *testing.T, text string, want, unwanted []string) {
	t.Helper()
	for _, id := range want {
		if !strings.Contains(text, dynamicPage+id+">") {
			t.Errorf("dynamic %s missing from %q", id, text)
		}
	}
	for _, id := range unwanted {
		if strings.Contains(text, dynamicPage+id+">") {
			t.Errorf("unexpected dynamic %s in %q", id, text)
		}
	}
}
