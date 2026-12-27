package reader

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/internal/feed"
	"github.com/VOD-Studio/mofubot-plugins/internal/public"
)

func (s *subscriptions) query(ctx context.Context, name string) (plugin.Result, error) {
	if len(name) > maxNameRunes*utf8.UTFMax {
		return plugin.Result{}, errors.New("订阅源名称过长")
	}
	name = strings.TrimSpace(name)
	if name != "" && !validName(name) {
		return plugin.Result{}, errors.New("只接受白名单中的订阅源名称，不接受临时网址。用 /rss 查看白名单。")
	}
	sources := s.sources.Load()
	if sources == nil || len(*sources) == 0 {
		return plugin.Result{Text: "没有配置订阅源，请在插件后台设置订阅白名单。"}, nil
	}
	if name == "" {
		var reply strings.Builder
		reply.WriteString("可查看的订阅源（用 /rss 名称 查看最新文章）：")
		for _, src := range *sources {
			fmt.Fprintf(&reply, "\n- %s（%s）", src.name, src.base.Hostname())
		}
		return plugin.Result{Text: reply.String()}, nil
	}
	for _, src := range *sources {
		if strings.EqualFold(name, src.name) {
			return s.latest(ctx, src)
		}
	}
	return plugin.Result{}, errors.New("找不到此订阅源。用 /rss 查看白名单。")
}

func (s *subscriptions) latest(ctx context.Context, src source) (plugin.Result, error) {
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		return plugin.Result{}, errors.New("订阅查询繁忙，请稍后再试")
	}
	data, err := public.Get(ctx, src.address, feed.MaxBytes)
	if err != nil {
		return plugin.Result{}, fmt.Errorf("暂时无法读取订阅源 %s，请稍后再试", src.name)
	}
	entries, err := feed.Latest(data, src.base, 5)
	if err != nil {
		return plugin.Result{}, fmt.Errorf("订阅源 %s 返回了无法读取的 RSS 或 Atom 内容", src.name)
	}
	var reply strings.Builder
	fmt.Fprintf(&reply, "%s · 最新文章（来源：%s）", src.name, src.base.Hostname())
	if len(entries) == 0 {
		reply.WriteString("\n暂无可显示的文章。")
	}
	for i, entry := range entries {
		fmt.Fprintf(&reply, "\n\n%d. %s", i+1, entry.Title)
		if entry.Summary != "" {
			fmt.Fprintf(&reply, "\n   %s", entry.Summary)
		}
		if entry.Link != "" {
			fmt.Fprintf(&reply, "\n   [原文](<%s>)", entry.Link)
		}
	}
	return plugin.Result{Text: reply.String()}, nil
}
