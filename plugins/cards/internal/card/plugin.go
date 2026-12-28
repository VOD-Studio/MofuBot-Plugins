package card

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"html/template"
	"strings"
	"unicode/utf8"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

//go:embed card.html
var layout string

var page = template.Must(template.New("card").Parse(layout))

type card struct {
	Title string `json:"title"`
	Text  string `json:"text"`
}

func (c card) render() (plugin.HostRenderParams, error) {
	c.Title = strings.Join(strings.Fields(c.Title), " ")
	c.Text = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(c.Text, "\r\n", "\n"), "\r", "\n"))
	if c.Text == "" {
		return plugin.HostRenderParams{}, errors.New("发 /card 和一段话，也可以写成 /card 标题 | 正文")
	}
	if utf8.RuneCountInString(c.Title) > 24 || utf8.RuneCountInString(c.Text) > 240 || strings.Count(c.Text, "\n") >= 10 {
		return plugin.HostRenderParams{}, errors.New("标题最多 24 字，正文最多 240 字、10 行")
	}
	var html strings.Builder
	if err := page.Execute(&html, c); err != nil {
		return plugin.HostRenderParams{}, err
	}
	return plugin.HostRenderParams{HTML: html.String(), Width: 1000}, nil
}

func New() *plugin.Plugin {
	var host *plugin.Host
	send := func(ctx context.Context, c card) (plugin.Result, error) {
		params, err := c.render()
		if err != nil {
			return plugin.Result{}, err
		}
		return host.Render(ctx, params)
	}
	return &plugin.Plugin{
		Init: func(_ context.Context, h *plugin.Host, _ plugin.InitializeParams) error {
			host = h
			return nil
		},
		Commands: []plugin.Command{{
			CommandInfo: plugin.CommandInfo{Name: "card", Description: "Turn a short text into a picture; write it as title | text if you like", Locales: map[string]string{"zh": "把一段话做成图片，可写成 标题 | 正文", "ja": "短い文章を画像にする。「タイトル | 本文」とも書ける"}},
			Run: func(ctx context.Context, args string, _ plugin.Scope) (plugin.Result, error) {
				title, text, ok := strings.Cut(args, "|")
				if !ok {
					title, text = "", args
				}
				return send(ctx, card{Title: title, Text: text})
			},
		}},
		Tools: []plugin.Tool{{
			ToolInfo: plugin.ToolInfo{
				Name: "make_card", Title: "Make a picture card", Locales: map[string]string{"zh": "制作图片卡片", "ja": "画像カードを作る"}, ReadOnly: true,
				Description: "仅在对方想把一段文字排成图片时使用。原样保留正文，不能画图。",
				Parameters:  json.RawMessage(`{"type":"object","properties":{"title":{"type":"string","maxLength":24},"text":{"type":"string","maxLength":240}},"required":["text"]}`),
			},
			Run: func(ctx context.Context, args json.RawMessage, _ plugin.Scope) (plugin.Result, error) {
				var c card
				if err := json.Unmarshal(args, &c); err != nil {
					return plugin.Result{}, errors.New("请提供卡片正文")
				}
				return send(ctx, c)
			},
		}},
	}
}
