package ranking

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot-plugins/internal/feed"
	"github.com/VOD-Studio/mofubot-plugins/internal/public"
)

const wikiAPI = "https://wikimedia.org/api/rest_v1/metrics/pageviews/top/zh.wikipedia/all-access/"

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
