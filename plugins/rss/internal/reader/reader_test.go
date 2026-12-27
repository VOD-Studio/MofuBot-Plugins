package reader

import (
	"strings"
	"testing"
)

func TestRSSUsesOnlyNamedSources(t *testing.T) {
	var s subscriptions
	sources, err := parseSources(`[{"name":"项目博客","url":"https://feeds.example.org/blog.xml?scope=public"},{"name":"新闻","url":"https://news.example.org/rss"}]`)
	if err != nil {
		t.Fatal(err)
	}
	s.sources.Store(&sources)
	result, err := s.query(t.Context(), "")
	if err != nil || !strings.Contains(result.Text, "项目博客（feeds.example.org）") || !strings.Contains(result.Text, "新闻（news.example.org）") || strings.Contains(result.Text, "scope=public") {
		t.Fatalf("unexpected source list: %q, %v", result.Text, err)
	}
	for _, arg := range []string{"https://feeds.example.org/blog.xml?scope=public", "https://localhost/", "不存在"} {
		if _, err := s.query(t.Context(), arg); err == nil {
			t.Errorf("accepted unconfigured source query %q", arg)
		}
	}
}

func TestParseSourcesRejectsMalformedWhitelist(t *testing.T) {
	for _, raw := range []string{
		`null`, `[] []`,
		`[{"name":"Go","url":"https://go.dev/blog/feed.atom"},{"name":"go","url":"https://go.dev/blog/feed.atom"}]`,
		`[{"name":"Go","url":"http://go.dev/blog/feed.atom"}]`,
		`[{"name":"本地","url":"https://10.0.0.1/feed.xml"}]`,
		`[{"name":"未提供 URL"}]`,
	} {
		if _, err := parseSources(raw); err == nil {
			t.Errorf("accepted invalid whitelist %s", raw)
		}
	}
}
