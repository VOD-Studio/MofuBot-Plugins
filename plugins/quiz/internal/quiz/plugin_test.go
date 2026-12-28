package quiz

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

const firstClue = "白天跟随太阳转动的是生长中的嫩株，而成熟的花盘往往朝东。"

func sampleHits() []plugin.Hit {
	return []plugin.Hit{
		{ID: "sun", Title: "向日葵观察", URL: "/plants/sun#notes", Excerpt: "# 向日葵观察\n" + firstClue},
		{ID: "heron", Title: "河畔的苍鹭", URL: "https://example.com/heron", Excerpt: "它们在水边静静等候，看到合适的时机才捕捉水中的鱼。"},
	}
}

func optionFor(t *testing.T, text, title string) string {
	t.Helper()
	for line := range strings.SplitSeq(text, "\n") {
		if choice, label, ok := strings.Cut(line, "："); ok && strings.HasPrefix(choice, "- ") && label == "`"+title+"`" {
			return choice[2:]
		}
	}
	t.Fatalf("no option for %q in %q", title, text)
	return ""
}

func issue(t *testing.T, q *challenge, p plugin.Scope, topic string) string {
	t.Helper()
	result, err := q.start(t.Context(), topic, p)
	if err != nil || !strings.Contains(result.Text, "出自哪个标题") {
		t.Fatalf("issue question: result=%q err=%v", result.Text, err)
	}
	return result.Text
}

func submit(t *testing.T, q *challenge, p plugin.Scope, answer, want string) string {
	t.Helper()
	result, err := q.answer(t.Context(), answer, p)
	if err != nil || !strings.Contains(result.Text, want) {
		t.Fatalf("submit %q: result=%q err=%v; want %q", answer, result.Text, err, want)
	}
	return result.Text
}

func TestQuizIsolatedScopedAnswersAndPersistentScores(t *testing.T) {
	alice := plugin.Scope{SiteID: "site", Owner: "room:plants", Speaker: "alice", Room: true}
	q := challenge{search: func(_ context.Context, p plugin.HostSearchParams) ([]plugin.Hit, error) {
		if p.SiteID != "site" || p.Query != "自然" || p.Limit != 20 {
			t.Fatalf("unexpected search: %+v", p)
		}
		return sampleHits(), nil
	}}
	q.store.Dir = t.TempDir()
	question := issue(t, &q, alice, " 自然 ")
	if !strings.Contains(question, "`"+firstClue+"`") || strings.Contains(question, "/plants/sun") {
		t.Fatalf("question omitted the source excerpt or gave away the source: %q", question)
	}
	correct := optionFor(t, question, "向日葵观察")
	for _, other := range []plugin.Scope{
		{SiteID: "another-site", Owner: alice.Owner, Speaker: alice.Speaker, Room: true},
		{SiteID: alice.SiteID, Owner: "room:other", Speaker: alice.Speaker, Room: true},
		{SiteID: alice.SiteID, Owner: alice.Owner, Speaker: "bob", Room: true},
		{SiteID: alice.SiteID, Owner: alice.Owner, Speaker: alice.Speaker, Room: false},
	} {
		submit(t, &q, other, correct, "没有待答的题目")
	}
	if _, err := q.answer(t.Context(), correct, plugin.Scope{SiteID: alice.SiteID, Owner: alice.Owner, Room: true}); err == nil {
		t.Fatal("anonymous room speaker was allowed to answer")
	}
	submit(t, &q, alice, "A", "不要只填字母")
	submit(t, &q, alice, "C"+correct[1:], "没有这个选项")

	// Reopening the plugin from its directory should preserve both the round and the score.
	reopened := challenge{search: q.search}
	reopened.store.Dir = q.store.Dir
	reply := submit(t, &reopened, alice, strings.ToUpper(correct), "答对了，+1 分")
	for _, fragment := range []string{firstClue, "[查看原文](/plants/sun#notes)", "1 分，已答 1 题"} {
		if !strings.Contains(reply, fragment) {
			t.Fatalf("missing %q in %q", fragment, reply)
		}
	}
	submit(t, &reopened, alice, correct, "这题已经答过")
	newQuestion := issue(t, &reopened, alice, "自然")
	submit(t, &reopened, alice, correct, "编号不属于你当前的题目")
	reply = submit(t, &reopened, alice, optionFor(t, newQuestion, "向日葵观察"), "没答对")
	if !strings.Contains(reply, "河畔的苍鹭") || !strings.Contains(reply, "1 分，已答 2 题") {
		t.Fatalf("wrong answer should reveal the correct source without credit: %q", reply)
	}
}

func TestQuizConcurrentAnswerScoresOnce(t *testing.T) {
	var pendingLookups atomic.Int32
	scope := plugin.Scope{SiteID: "site", Owner: "alice", Speaker: "alice"}
	q := challenge{search: func(context.Context, plugin.HostSearchParams) ([]plugin.Hit, error) { return sampleHits(), nil }}
	q.store.Dir = t.TempDir()
	answer := optionFor(t, issue(t, &q, scope, ""), "向日葵观察")
	bothLookedUp := make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	q.search = func(ctx context.Context, _ plugin.HostSearchParams) ([]plugin.Hit, error) {
		if pendingLookups.Add(1) == 2 {
			close(bothLookedUp)
		}
		select {
		case <-bothLookedUp:
			return sampleHits(), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	type submission struct {
		result plugin.Result
		err    error
	}
	results := make(chan submission, 2)
	for range 2 {
		go func() {
			result, err := q.answer(ctx, answer, scope)
			results <- submission{result, err}
		}()
	}
	var scored, replayed int
	for range 2 {
		received := <-results
		if received.err != nil {
			t.Fatal(received.err)
		}
		if strings.Contains(received.result.Text, "1 分，已答 1 题") {
			scored++
		}
		if strings.Contains(received.result.Text, "这题已经答过") {
			replayed++
		}
	}
	if scored != 1 || replayed != 1 {
		t.Fatalf("concurrent answer outcomes: scored=%d replayed=%d", scored, replayed)
	}
}

func TestQuizDoesNotKeepOrRedisplayWithdrawnContent(t *testing.T) {
	scope := plugin.Scope{SiteID: "site", Owner: "alice", Speaker: "alice"}
	hits := sampleHits()
	q := challenge{search: func(context.Context, plugin.HostSearchParams) ([]plugin.Hit, error) { return hits, nil }}
	q.store.Dir = t.TempDir()
	answer := optionFor(t, issue(t, &q, scope, ""), "向日葵观察")
	files, err := os.ReadDir(q.store.Dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		data, err := os.ReadFile(filepath.Join(q.store.Dir, file.Name()))
		if err != nil || strings.Contains(string(data), firstClue) {
			t.Fatalf("found original excerpt in stored round or could not read it: %v", err)
		}
	}
	hits = hits[1:]
	reply := submit(t, &q, scope, answer, "本题不计分")
	if strings.Contains(reply, firstClue) || strings.Contains(reply, "/plants/sun") {
		t.Fatalf("withdrawn content was exposed: %q", reply)
	}
	submit(t, &q, scope, answer, "这题已经答过")
}

func TestQuizExpiresAndRejectsUnusableMaterial(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		scope := plugin.Scope{SiteID: "site", Owner: "alice", Speaker: "alice"}
		hits := sampleHits()
		q := challenge{search: func(context.Context, plugin.HostSearchParams) ([]plugin.Hit, error) { return hits, nil }}
		q.store.Dir = t.TempDir()
		answer := optionFor(t, issue(t, &q, scope, ""), "向日葵观察")
		time.Sleep(10 * time.Minute)
		submit(t, &q, scope, answer, "题目已过期")
		hits[1].Excerpt = firstClue
		result, err := q.start(t.Context(), "", scope)
		if err != nil || !strings.Contains(result.Text, "找不到足够") {
			t.Fatalf("accepted ambiguous clues: result=%q err=%v", result.Text, err)
		}
		hits[1].URL = `/\outside.example/`
		result, err = q.start(t.Context(), "", scope)
		if err != nil || !strings.Contains(result.Text, "找不到足够") {
			t.Fatalf("accepted unsafe source as an option: result=%q err=%v", result.Text, err)
		}
	})
}
