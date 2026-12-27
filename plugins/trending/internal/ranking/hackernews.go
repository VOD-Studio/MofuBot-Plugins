package ranking

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"

	"github.com/VOD-Studio/mofubot-plugins/internal/feed"
	"github.com/VOD-Studio/mofubot-plugins/internal/public"
)

const (
	hnAPI  = "https://hacker-news.firebaseio.com/v0/"
	hnHome = "https://news.ycombinator.com/"
)

func loadHackerNews(ctx context.Context) (board, error) {
	var ranked []int64
	if err := public.JSON(ctx, hnAPI+"topstories.json", &ranked); err != nil {
		return board{}, err
	}

	const scan = 8
	var results [scan]rankItem
	var seen [scan]int64
	var wg sync.WaitGroup
	for i, id := range ranked[:min(len(ranked), scan)] {
		if id <= 0 || slices.Contains(seen[:i], id) {
			continue
		}
		seen[i] = id
		wg.Go(func() {
			var post struct {
				ID      int64  `json:"id"`
				Title   string `json:"title"`
				Type    string `json:"type"`
				Score   int64  `json:"score"`
				Dead    bool   `json:"dead"`
				Deleted bool   `json:"deleted"`
			}
			number := strconv.FormatInt(id, 10)
			if err := public.JSON(ctx, hnAPI+"item/"+number+".json", &post); err != nil || post.ID != id || post.Type != "story" || post.Dead || post.Deleted {
				return
			}
			if title := feed.PlainText(post.Title, 90); title != "" {
				results[i] = rankItem{i + 1, title, hnHome + "item?id=" + number, fmt.Sprintf("%d 分", max(post.Score, 0))}
			}
		})
	}
	wg.Wait()

	result := board{period: "热门帖子", sourceURL: hnHome, items: make([]rankItem, 0, maxItems)}
	for _, item := range results {
		if item.title != "" {
			result.items = append(result.items, item)
			if len(result.items) == maxItems {
				break
			}
		}
	}
	if len(result.items) == 0 {
		return board{}, errors.New("Hacker News 未返回可显示的热门帖子")
	}
	return result, nil
}
