package feed

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestLatestRSS(t *testing.T) {
	const raw = `<rss version="2.0"><channel>
		<item><title>Old</title><pubDate>Fri, 25 Dec 2026 10:00:00 +0800</pubDate><link>/old</link></item>
		<item><title>New &amp; safe</title><pubDate>Sat, 26 Dec 2026 09:00:00 +0800</pubDate><link>/new</link>
		  <description><![CDATA[<p>Hi <em>there</em>!</p><!-- hide --><script>alert("ignore")</script><p><a href="javascript:go()">A &amp; B</a></p>]]></description>
		</item>
		<item><title>Duplicate</title><pubDate>Sat, 26 Dec 2026 07:00:00 +0800</pubDate><link>/new</link></item>
		<item><title>Undated</title><link>javascript:bad()</link><guid isPermaLink="false">https://example.org/not-a-link</guid></item>
	</channel></rss>`
	entries, err := Latest([]byte(raw), ParseHTTPS("https://example.org/rss"), 3)
	if err != nil {
		t.Fatal(err)
	}
	want := []Entry{
		{Title: "New & safe", Summary: "Hi there! A & B", Link: "https://example.org/new"},
		{Title: "Old", Link: "https://example.org/old"},
		{Title: "Undated"},
	}
	if !slices.Equal(entries, want) {
		t.Fatalf("entries = %#v, want %#v", entries, want)
	}
}

func TestLatestAtom(t *testing.T) {
	const raw = `<feed xmlns="http://www.w3.org/2005/Atom" xml:base="https://publisher.example.org/blog/">
		<entry xml:base="series/"><title type="html">Atom &lt;b&gt;title&lt;/b&gt;</title>
		  <link rel="self" href="https://example.org/metadata"/>
		  <link href="//127.0.0.1/private"/><link xml:base="../posts/" href="release(2)?a=1&amp;b=2"/>
		  <summary type="xhtml"><div xmlns="http://www.w3.org/1999/xhtml"><p>预告&#160;here</p><p>now</p></div></summary>
		  <updated>2026-12-26T12:00:00Z</updated>
		</entry>
		<entry><title>Later release</title><published>2026-12-27T00:00:00+00:00</published>
		  <link href="javascript:bad()"/><content type="text/html">&lt;i&gt;Content fallback&lt;/i&gt;</content>
		</entry>
	</feed>`
	entries, err := Latest([]byte(raw), ParseHTTPS("https://example.org/feed.atom"), 2)
	if err != nil {
		t.Fatal(err)
	}
	want := []Entry{
		{Title: "Later release", Summary: "Content fallback"},
		{Title: "Atom title", Summary: "预告 here now", Link: "https://publisher.example.org/blog/posts/release%282%29?a=1&b=2"},
	}
	if !slices.Equal(entries, want) {
		t.Fatalf("entries = %#v, want %#v", entries, want)
	}
}

func TestLatestRejectsMalformedAndOversizedFeeds(t *testing.T) {
	for _, body := range [][]byte{[]byte(`<rss><channel>`), []byte(`<html><body>Not a feed</body></html>`), make([]byte, MaxBytes+1)} {
		if _, err := Latest(body, ParseHTTPS("https://example.org/feed"), 1); err == nil {
			t.Fatalf("accepted invalid feed of %d bytes", len(body))
		}
	}
}

func TestPlainTextLimitsAndDisarmsPublisherText(t *testing.T) {
	raw := `<!--secret--><SCRIPT>danger</SCRIPT><p title=">">区块 [私网](https://localhost) &lt; x` + "\u202e" + `</p>`
	if got := PlainText(raw, 100); got != "区块 ［私网］(https：//localhost) ＜ x" {
		t.Fatalf("PlainText = %q", got)
	}
	for limit, want := range map[int]string{1: "…", 2: "中…", 3: "中文…", 4: "中文…", 5: "中文 词…", 6: "中文 词语…"} {
		got := PlainText(" 中文 词语 还有 ", limit)
		if !utf8.ValidString(got) || utf8.RuneCountInString(got) > limit || got != want {
			t.Errorf("PlainText limit %d = %q, want %q", limit, got, want)
		}
	}
	if got := PlainText(" 中文   ", 2); got != "中文" {
		t.Fatalf("exact-length text = %q", got)
	}
}

func TestHTTPSLinksRejectUnsafeAddresses(t *testing.T) {
	base := ParseHTTPS("https://example.org/feed")
	for _, raw := range []string{
		"http://example.org/", "https://localhost/", "https://test.localhost/", "https://a.internal/", "https://127.0.0.1/",
		"https://0x7f.0.0.1/", "https://[::1]/", "https://example.org:8443/", "https://user@example.org/", "https://example.org\\@evil.example/",
		"javascript:alert(1)", "data:text/html,bad", "//192.168.1.1/private", "https://example.org/" + strings.Repeat("a", maxURLBytes),
	} {
		if got := itemLink(raw, base); got != "" {
			t.Errorf("accepted unsafe URL %q as %q", raw, got)
		}
	}
}
