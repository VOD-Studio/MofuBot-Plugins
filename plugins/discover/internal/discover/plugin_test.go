package discover

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

func TestLatestPreservesOrderAndVerifiesSources(t *testing.T) {
	d := discovery{search: func(_ context.Context, p plugin.HostSearchParams) ([]plugin.Hit, error) {
		if p.SiteID != "site-a" || p.Query != "" || p.Limit != 5 {
			t.Fatalf("unexpected search: %+v", p)
		}
		return []plugin.Hit{
			{Title: "最新文章", URL: "/posts/new(1)#begin", Excerpt: strings.Repeat("摘", 200)},
			{Title: "带链接的标题 ` [外链](https://phish.example)", URL: `https://site.example@phish.example/`},
			{Title: "协议相对地址", URL: `//phish.example/`},
			{Title: "反斜杠路径", URL: `/\phish.example/`},
			{Title: "脚本地址", URL: `javascript:alert(1)`},
			{Title: "超出上限"},
		}, nil
	}}
	result, err := d.latest(t.Context(), "", plugin.Scope{SiteID: "site-a"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Text, "[查看原文](/posts/new%281%29#begin)") || strings.Count(result.Text, "[查看原文]") != 1 {
		t.Fatalf("unexpected source links: %q", result.Text)
	}
	if strings.Index(result.Text, "最新文章") >= strings.Index(result.Text, "带链接的标题") || !strings.Contains(result.Text, "`带链接的标题 ˋ [外链](https://phish.example)`") {
		t.Fatalf("order or untrusted title formatting changed: %q", result.Text)
	}
	if strings.Contains(result.Text, strings.Repeat("摘", 121)) || strings.Contains(result.Text, "超出上限") {
		t.Fatalf("reply exceeded display bounds: %q", result.Text)
	}
}

func TestRandomUsesOnlyRecentSearchWindow(t *testing.T) {
	d := discovery{search: func(_ context.Context, p plugin.HostSearchParams) ([]plugin.Hit, error) {
		if p.SiteID != "site-b" || p.Query != "" || p.Limit != 20 {
			t.Fatalf("unexpected search: %+v", p)
		}
		hits := make([]plugin.Hit, 21)
		hits[19] = plugin.Hit{Title: "一篇近期内容", URL: "https://example.com/recent"}
		hits[20] = plugin.Hit{Title: "超出候选范围"}
		return hits, nil
	}}
	result, err := d.random(t.Context(), "", plugin.Scope{SiteID: "site-b"})
	if err != nil || !strings.Contains(result.Text, "最近更新的内容里") || !strings.Contains(result.Text, "一篇近期内容") || strings.Contains(result.Text, "超出候选范围") {
		t.Fatalf("unexpected pick: result=%q err=%v", result.Text, err)
	}
}

func TestDiscoverRequiresUsableTopicAndCurrentSite(t *testing.T) {
	d := discovery{search: func(_ context.Context, p plugin.HostSearchParams) ([]plugin.Hit, error) {
		if p.SiteID != "site-c" || p.Query != "站内主题" || p.Limit != 5 {
			t.Fatalf("unexpected search: %+v", p)
		}
		return nil, nil
	}}
	scope := plugin.Scope{SiteID: "site-c"}
	for _, invalid := range []string{"", "！？", strings.Repeat("题", 81)} {
		result, err := d.discover(t.Context(), invalid, scope)
		if err != nil || !strings.Contains(result.Text, "用法") {
			t.Fatalf("unusable topic accepted: result=%q err=%v", result.Text, err)
		}
	}
	if _, err := d.discover(t.Context(), "站内主题", plugin.Scope{}); err == nil {
		t.Fatal("search accepted without a current site")
	}
	result, err := d.discoverTool(t.Context(), json.RawMessage(`{"topic":" 站内主题 "}`), scope)
	if err != nil || !strings.Contains(result.Text, "没找到与这个主题相关") {
		t.Fatalf("missing result explanation: result=%q err=%v", result.Text, err)
	}
	if _, err := d.discoverTool(t.Context(), json.RawMessage(`{"topic":42}`), scope); err == nil {
		t.Fatal("accepted a non-string tool topic")
	}
}

func TestDiscoveryDoesNotExposeSearchErrors(t *testing.T) {
	d := discovery{search: func(context.Context, plugin.HostSearchParams) ([]plugin.Hit, error) {
		return nil, errors.New("internal storage path")
	}}
	result, err := d.latest(t.Context(), "", plugin.Scope{SiteID: "site"})
	if err != nil || !strings.Contains(result.Text, "稍后再试") || strings.Contains(result.Text, "internal storage path") {
		t.Fatalf("unexpected search error: result=%q err=%v", result.Text, err)
	}
}
