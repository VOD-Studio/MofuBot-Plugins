package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/VOD-Studio/mofubot-plugins/internal/feed"
	"github.com/VOD-Studio/mofubot-plugins/internal/public"
)

const (
	hnAPI   = "https://hacker-news.firebaseio.com/v0/"
	hnHome  = "https://news.ycombinator.com/"
	wikiAPI = "https://wikimedia.org/api/rest_v1/metrics/pageviews/top/zh.wikipedia/all-access/"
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

type wikiArticle struct {
	Title string `json:"article"`
	Views int64  `json:"views"`
	Rank  int    `json:"rank"`
}

func loadWikipedia(ctx context.Context) (board, error) {
	dates := time.Now().UTC()
	// Wikimedia publishes daily UTC statistics after the day ends; yesterday's may still be pending.
	for daysAgo := 1; daysAgo <= 3 && ctx.Err() == nil; daysAgo++ {
		date := dates.AddDate(0, 0, -daysAgo)
		address := wikiAPI + date.Format("2006/01/02")
		var response struct {
			Items []struct {
				Articles []wikiArticle `json:"articles"`
			} `json:"items"`
		}
		if err := public.JSON(ctx, address, &response); err != nil || len(response.Items) == 0 {
			continue
		}
		if items := rankWikipedia(response.Items[0].Articles); len(items) > 0 {
			return board{period: date.Format(time.DateOnly) + " UTC 浏览榜", sourceURL: address, items: items}, nil
		}
	}
	return board{}, errors.New("维基百科未返回近三日的可用浏览榜")
}

func rankWikipedia(articles []wikiArticle) []rankItem {
	items := make([]rankItem, 0, min(maxItems, len(articles)))
	for _, article := range articles {
		if article.Rank <= 0 || article.Views <= 0 || len(article.Title) > 255 {
			continue
		}
		// The API includes site navigation pages and other non-article namespaces.
		if namespace, _, ok := strings.Cut(article.Title, ":"); ok {
			switch namespace {
			case "Wikipedia", "Wikipedia_talk", "Special", "File", "Category", "Portal", "Talk", "User", "User_talk", "Template", "Help", "MediaWiki", "Draft", "Module", "TimedText":
				continue
			}
		}
		title := feed.PlainText(strings.ReplaceAll(article.Title, "_", " "), 90)
		if title == "" {
			continue
		}
		link := "https://zh.wikipedia.org/w/index.php?title=" + url.QueryEscape(article.Title)
		items = append(items, rankItem{article.Rank, title, link, fmt.Sprintf("%d 次浏览", article.Views)})
		if len(items) == maxItems {
			break
		}
	}
	return items
}
