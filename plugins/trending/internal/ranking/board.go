package ranking

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

func query(ctx context.Context, arg string) (plugin.Result, error) {
	if len(arg) > 64 {
		return plugin.Result{}, errors.New("热榜来源请选择 hn（Hacker News）或 wiki（中文维基百科）；留空查看全部")
	}
	var selected []rankSource
	switch strings.ToLower(strings.TrimSpace(arg)) {
	case "", "all", "全部":
		selected = sources[:]
	case "hn", "hacker news":
		selected = sources[:1]
	case "wiki", "维基", "维基百科", "中文维基百科":
		selected = sources[1:]
	default:
		return plugin.Result{}, errors.New("热榜来源请选择 hn（Hacker News）或 wiki（中文维基百科）；留空查看全部")
	}
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	default:
		return plugin.Result{}, errors.New("热榜查询繁忙，请稍后再试")
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	return gather(ctx, selected), nil
}

func gather(ctx context.Context, selected []rankSource) plugin.Result {
	type outcome struct {
		board board
		err   error
	}
	results := make([]outcome, len(selected))
	var wg sync.WaitGroup
	for i, source := range selected {
		wg.Go(func() {
			results[i].board, results[i].err = source.load(ctx)
		})
	}
	wg.Wait()

	var reply strings.Builder
	for i, out := range results {
		if i > 0 {
			reply.WriteString("\n\n")
		}
		source := selected[i]
		if out.err != nil {
			fmt.Fprintf(&reply, "%s 暂时无法加载，请稍后再试。[访问来源](<%s>)", source.name, source.home)
			continue
		}
		fmt.Fprintf(&reply, "%s · %s（[来源](<%s>)）", source.name, out.board.period, out.board.sourceURL)
		for _, item := range out.board.items {
			fmt.Fprintf(&reply, "\n\n第 %d 名 · %s（%s）\n[查看](<%s>)", item.rank, item.title, item.score, item.link)
		}
	}
	return plugin.Result{Text: reply.String()}
}
