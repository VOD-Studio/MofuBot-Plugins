package ranking

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestGatherKeepsHealthySource(t *testing.T) {
	got := gather(t.Context(), []rankSource{
		{name: "出错的来源", home: "https://example.org/", load: func(context.Context) (board, error) {
			return board{}, errors.New("internal provider response")
		}},
		{name: "可用的来源", load: func(context.Context) (board, error) {
			return board{period: "热门帖子", sourceURL: "https://example.net/", items: []rankItem{{2, "新闻标题", "https://example.net/item?id=2", "50 分"}}}, nil
		}},
	}).Text
	for _, want := range []string{"出错的来源 暂时无法加载", "可用的来源 · 热门帖子", "第 2 名 · 新闻标题", "https://example.net/item?id=2"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	if strings.Contains(got, "internal provider response") {
		t.Errorf("provider error leaked: %q", got)
	}
}

func TestWikipediaRankSkipsNavigationAndKeepsArticleTitle(t *testing.T) {
	got := rankWikipedia([]wikiArticle{
		{Title: "Wikipedia:首页", Views: 1000, Rank: 1},
		{Title: "Special:搜索", Views: 900, Rank: 2},
		{Title: "Re:作品_(电视版)", Views: 800, Rank: 3},
	})
	if len(got) != 1 || got[0].rank != 3 || got[0].title != "Re:作品 (电视版)" || got[0].link != "https://zh.wikipedia.org/w/index.php?title=Re%3A%E4%BD%9C%E5%93%81_%28%E7%94%B5%E8%A7%86%E7%89%88%29" {
		t.Fatalf("unexpected wiki board: %#v", got)
	}
}
