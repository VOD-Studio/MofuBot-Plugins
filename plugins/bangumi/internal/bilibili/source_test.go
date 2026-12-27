package bilibili

import (
	"errors"
	"strings"
	"testing"
)

func TestParseBiliReadsVideoAndOpusBeforePinnedHistory(t *testing.T) {
	data := []byte(`{"code":0,"data":{"has_more":true,"items":[
		{"id_str":"99","type":"DYNAMIC_TYPE_WORD","modules":{"module_tag":{"text":"置顶"},"module_author":{"mid":42,"pub_ts":"1700000000"},"module_dynamic":{"desc":{"text":"旧置顶"}}}},
		{"id_str":"1286366868684144662","type":"DYNAMIC_TYPE_AV","modules":{"module_author":{"mid":42,"pub_ts":"1700000300"},"module_dynamic":{"major":{"archive":{"title":"视频 <b>标题</b>","desc":"视频介绍"}}}}},
		{"id_str":"1286366868684144600","type":"DYNAMIC_TYPE_DRAW","modules":{"module_author":{"mid":"42","pub_ts":1700000200},"module_dynamic":{"major":{"opus":{"summary":{"text":"图文 <script>hidden</script> [链接](HTTPS://bad.example/path)"}}}}}},
		{"id_str":"1286366868684144662","type":"DYNAMIC_TYPE_AV","modules":{"module_author":{"mid":42,"pub_ts":"1700000300"},"module_dynamic":{"major":{"archive":{"title":"重复项"}}}}},
		{"type":"DYNAMIC_TYPE_LIVE_RCMD"}
	]}}`)
	items, err := parseBili(data, "42")
	if err != nil || len(items) != 3 {
		t.Fatalf("unexpected parsed items: %+v, %v", items, err)
	}
	if items[0].ID != "1286366868684144662" || items[0].When != 1700000300 || items[0].Title != "视频 标题" || items[0].Summary != "视频介绍" || items[0].Kind != "视频" {
		t.Fatalf("unexpected video: %+v", items[0])
	}
	if items[1].Kind != "图文" || !strings.Contains(items[1].Summary, "图文") || strings.Contains(items[1].Summary, "hidden") || strings.Contains(items[1].Summary, "bad.example") || items[2].ID != "99" {
		t.Fatalf("unexpected opus or pinned item: %+v", items[1:])
	}
}

func TestParseBiliDistinguishesUnavailableFromEmpty(t *testing.T) {
	for _, tc := range []struct {
		body string
		want error
	}{
		{`{"code":-352,"message":"risk control"}`, errRisk},
		{`<html>error</html>`, errFormat},
		{`{"data":{"items":[]}}`, errFormat},
		{`{"code":0,"data":{"items":null}}`, errFormat},
		{`{"code":0,"data":{"has_more":true,"items":[]}}`, errFormat},
		{`{"code":0,"data":{"items":[{"id_str":"2","type":"DYNAMIC_TYPE_WORD","modules":{"module_author":{"mid":41,"pub_ts":1700000000}}}]}}`, errFormat},
		{`{"code":0,"data":{"items":[]}}`, nil},
	} {
		items, err := parseBili([]byte(tc.body), "42")
		if !errors.Is(err, tc.want) || len(items) != 0 {
			t.Errorf("body %q: got %+v, %v; want no items and %v", tc.body, items, err, tc.want)
		}
	}
}

func TestRSSHubAcceptsOnlyTheUPFeedAndCanonicalDynamicIDs(t *testing.T) {
	const body = `<rss version="2.0"><channel><link>https://space.bilibili.com/42/dynamic</link>
		<item><title>图文</title><link>https://www.bilibili.com/opus/999?source=tracker</link><pubDate>Tue, 14 Nov 2023 22:13:20 GMT</pubDate><description><![CDATA[一段 <b>正文</b><iframe>secret</iframe><a href="https://bad.example">外部</a>]]></description></item>
		<item><title>视频</title><link>https://t.bilibili.com/1000</link><pubDate>Tue, 14 Nov 2023 22:14:20 GMT</pubDate></item>
		<item><title>同一动态</title><link>https://t.bilibili.com/999</link><pubDate>Tue, 14 Nov 2023 22:13:20 GMT</pubDate></item>
	</channel></rss>`
	items, err := parseRSSHub([]byte(body), "42")
	if err != nil || len(items) != 2 {
		t.Fatalf("unexpected RSS items: %+v, %v", items, err)
	}
	if items[0].ID != "1000" || items[0].Title != "视频" || items[0].When != 1700000060 || items[1].ID != "999" || items[1].Summary != "一段 正文 外部" {
		t.Errorf("unexpected RSS identity, sorting or text: %+v", items)
	}
	for _, bad := range []string{
		strings.Replace(body, "bilibili.com/42/dynamic", "bilibili.com/43/dynamic", 1),
		strings.Replace(body, "t.bilibili.com/1000", "t.bilibili.com.bad.example/1000", 1),
		strings.Replace(body, "t.bilibili.com/1000", "www.bilibili.com/video/BV148SEzuEBj", 1),
		strings.Replace(body, "Tue, 14 Nov 2023 22:14:20 GMT", "tomorrow", 1),
		body + `<rss/>`,
	} {
		if got, err := parseRSSHub([]byte(bad), "42"); !errors.Is(err, errFormat) || got != nil {
			t.Errorf("accepted invalid RSS response %q: %+v, %v", bad, got, err)
		}
	}
}

func TestRSSEndpointKeepsOnlyAdminPrefixAndNumericUID(t *testing.T) {
	const want = "https://rss.example.com/prefix/bilibili/user/dynamic/"
	if source, err := configuredSource(" https://rss.example.com/prefix/ "); err != nil || source.rssPrefix != want {
		t.Fatalf("configured endpoint: %+v, %v; want %s", source, err, want)
	}
	for _, bad := range []any{
		"http://rss.example.com", "https://rss.example.com?key=secret", "https://rss.example.com#",
		"https://user@rss.example.com", "https://127.0.0.1", "https://rss.example.com/a/../b",
		"https://rss.example.com/bilibili/user/dynamic/42", "https://rss.example.com/a%2Fb", true,
	} {
		if _, err := configuredSource(bad); !errors.Is(err, errRSSHubBase) {
			t.Errorf("accepted invalid RSSHub base %q: %v", bad, err)
		}
	}
}
