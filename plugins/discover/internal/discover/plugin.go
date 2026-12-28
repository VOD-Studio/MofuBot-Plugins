package discover

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

const (
	listLimit  = 5
	sampleSize = 20
	topicLimit = 80
)

type discovery struct {
	search func(context.Context, plugin.HostSearchParams) ([]plugin.Hit, error)
}

func New() *plugin.Plugin {
	var d discovery
	return &plugin.Plugin{
		Init: func(_ context.Context, host *plugin.Host, _ plugin.InitializeParams) error {
			d.search = host.Search
			return nil
		},
		Commands: []plugin.Command{
			{CommandInfo: plugin.CommandInfo{Name: "latest", Description: "Recently updated public posts on this site", Locales: map[string]string{"zh": "查看本站最近更新的公开内容", "ja": "サイトで最近更新された公開記事"}}, Run: d.latest},
			{CommandInfo: plugin.CommandInfo{Name: "random", Description: "One random pick from the recently updated posts", Locales: map[string]string{"zh": "从本站最近更新的公开内容中随机挑一条", "ja": "最近更新された記事からランダムに一つ"}}, Run: d.random},
			{CommandInfo: plugin.CommandInfo{Name: "discover", Description: "Find public posts by topic: /discover topic", Locales: map[string]string{"zh": "按主题找本站的公开内容，用法：/discover 主题", "ja": "テーマで公開記事を探す：/discover テーマ"}}, Run: d.discover},
		},
		Tools: []plugin.Tool{{ToolInfo: plugin.ToolInfo{
			Name: "discover_public", Title: "Find posts on this site", Locales: map[string]string{"zh": "发现站内内容", "ja": "サイトの記事を探す"}, Description: "按主题查找当前网站的公开内容，返回标题、摘要和来源。",
			ReadOnly: true, Parameters: json.RawMessage(`{"type":"object","properties":{"topic":{"type":"string","maxLength":80}},"required":["topic"],"additionalProperties":false}`),
		}, Run: d.discoverTool}},
	}
}

func (d *discovery) latest(ctx context.Context, args string, scope plugin.Scope) (plugin.Result, error) {
	if strings.TrimSpace(args) != "" {
		return plugin.Result{Text: "用法：/latest，不需要参数。"}, nil
	}
	return d.list(ctx, scope, "", "本站最近更新的公开内容：", listLimit, false)
}

func (d *discovery) random(ctx context.Context, args string, scope plugin.Scope) (plugin.Result, error) {
	if strings.TrimSpace(args) != "" {
		return plugin.Result{Text: "用法：/random，不需要参数。"}, nil
	}
	return d.list(ctx, scope, "", "从本站最近更新的内容里挑了一条：", sampleSize, true)
}

func (d *discovery) discover(ctx context.Context, args string, scope plugin.Scope) (plugin.Result, error) {
	topic := strings.TrimSpace(args)
	if len(args) > topicLimit*utf8.UTFMax || utf8.RuneCountInString(topic) > topicLimit || !strings.ContainsFunc(topic, isSearchTerm) {
		return plugin.Result{Text: "用法：/discover 主题。主题需要包含文字或数字，最多 80 字。"}, nil
	}
	return d.list(ctx, scope, topic, "和这个主题相关的本站公开内容：", listLimit, false)
}

func (d *discovery) discoverTool(ctx context.Context, raw json.RawMessage, scope plugin.Scope) (plugin.Result, error) {
	var args struct {
		Topic string `json:"topic"`
	}
	if len(raw) > 4096 || json.Unmarshal(raw, &args) != nil {
		return plugin.Result{}, errors.New("请提供有效的主题")
	}
	return d.discover(ctx, args.Topic, scope)
}

func (d *discovery) list(ctx context.Context, scope plugin.Scope, topic, heading string, limit int, random bool) (plugin.Result, error) {
	if strings.TrimSpace(scope.SiteID) == "" {
		return plugin.Result{}, errors.New("无法确定当前网站")
	}
	hits, err := d.search(ctx, plugin.HostSearchParams{SiteID: scope.SiteID, Query: topic, Limit: limit})
	if err != nil {
		if ctx.Err() != nil {
			return plugin.Result{}, ctx.Err()
		}
		slog.Error("检索站内公开内容失败", "error", err)
		return plugin.Result{Text: "暂时查不到本站的公开内容，请稍后再试。"}, nil
	}
	var reply strings.Builder
	reply.WriteString(heading)
	var picked resultEntry
	count := 0
	for _, hit := range hits[:min(len(hits), limit)] {
		entry := resultEntry{displayLine(hit.Title, 72), displayLine(hit.Excerpt, 120), sourceURL(hit.URL)}
		if entry == (resultEntry{}) {
			continue
		}
		count++
		if !random {
			entry.writeTo(&reply)
		} else if rand.IntN(count) == 0 {
			picked = entry
		}
	}
	if count == 0 {
		if topic != "" {
			return plugin.Result{Text: "没找到与这个主题相关的本站公开内容，可以换个关键词。"}, nil
		}
		return plugin.Result{Text: "本站还没有可展示的公开内容。"}, nil
	}
	if random {
		picked.writeTo(&reply)
	}
	return plugin.Result{Text: reply.String()}, nil
}

type resultEntry struct {
	title, excerpt, source string
}

func (e resultEntry) writeTo(reply *strings.Builder) {
	if e.title == "" {
		e.title = "未命名内容"
	}
	fmt.Fprintf(reply, "\n\n`%s`", e.title)
	if e.excerpt != "" {
		fmt.Fprintf(reply, "  \n`%s`", e.excerpt)
	}
	if e.source == "" {
		reply.WriteString("  \n来源：本站公开索引（无可用链接）")
	} else {
		fmt.Fprintf(reply, "  \n来源：[查看原文](%s)", e.source)
	}
}

func isSearchTerm(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

// 索引里的文字用行内代码展示，避免它被解释成链接或其他 Markdown。
func displayLine(text string, limit int) string {
	var out strings.Builder
	count, space := 0, false
	for _, r := range text {
		if unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			space = count > 0
			continue
		}
		if count == limit || space && count+1 == limit {
			out.WriteRune('…')
			break
		}
		if space {
			out.WriteByte(' ')
			count++
			space = false
		}
		if r == '`' {
			r = 'ˋ'
		}
		out.WriteRune(r)
		count++
	}
	return out.String()
}

var linkEscaper = strings.NewReplacer("(", "%28", ")", "%29")

func sourceURL(raw string) string {
	const limit = 512
	if len(raw) > limit || strings.ContainsAny(raw, "\\<>\"'`") || strings.ContainsFunc(raw, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)
	}) {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil {
		return ""
	}
	switch u.Scheme {
	case "http", "https":
		if u.Hostname() == "" {
			return ""
		}
	case "":
		if u.Host != "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
			return ""
		}
	default:
		return ""
	}
	if address := linkEscaper.Replace(u.String()); len(address) <= limit {
		return address
	}
	return ""
}
