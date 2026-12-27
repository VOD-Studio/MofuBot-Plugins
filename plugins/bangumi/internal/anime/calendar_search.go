package anime

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/internal/feed"
)

const (
	maxSearchKeyword = 80
	maxSearchResults = 12
)

var (
	errSearchKeyword     = errors.New("请输入搜索关键词（1–80 字，不含控制字符），例如 /bangumi_search Cowboy Bebop")
	errSearchUnavailable = errors.New("暂时无法搜索 Bangumi 动画，请稍后再试")
)

type animeSearchResponse struct {
	Code    int    `json:"code"`
	Error   string `json:"error"`
	Results *int   `json:"results"`
	List    []struct {
		subject
		Type int `json:"type"`
	} `json:"list"`
}

func animeSearchURL(keyword string) (string, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" || len(keyword) > maxSearchKeyword*utf8.UTFMax || !utf8.ValidString(keyword) ||
		utf8.RuneCountInString(keyword) > maxSearchKeyword || strings.ContainsFunc(keyword, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)
	}) {
		return "", errSearchKeyword
	}
	segment := strings.ReplaceAll(url.QueryEscape(keyword), "+", "%20")
	// Keep an all-dot keyword from becoming a URL path traversal segment.
	if segment == "." || segment == ".." {
		segment = strings.ReplaceAll(segment, ".", "%2E")
	}
	return fmt.Sprintf("%s/search/subject/%s?type=2&responseGroup=small&start=0&max_results=%d", bangumiAPI, segment, maxSearchResults), nil
}

func searchAnime(ctx context.Context, keyword string) ([]subject, error) {
	address, err := animeSearchURL(keyword)
	if err != nil {
		return nil, err
	}
	var response animeSearchResponse
	if err := fetchBangumiJSON(ctx, address, &response, errSearchUnavailable); err != nil {
		return nil, err
	}
	return response.anime()
}

func (response animeSearchResponse) anime() ([]subject, error) {
	// Legacy search returns HTTP 200 with a body-level 404 for no matches.
	if response.Code == http.StatusNotFound {
		return []subject{}, nil
	}
	if response.Code != 0 || response.Error != "" || response.Results == nil || *response.Results < 0 ||
		(*response.Results > 0 && len(response.List) == 0) {
		return nil, errSearchUnavailable
	}
	var seen [maxSearchResults]int64
	found := make([]subject, 0, min(len(response.List), len(seen)))
	for _, item := range response.List {
		if item.Type != 2 || item.ID <= 0 || slices.Contains(seen[:len(found)], item.ID) || item.title() == "" {
			continue
		}
		seen[len(found)] = item.ID
		found = append(found, item.subject)
		if len(found) == len(seen) {
			break
		}
	}
	return found, nil
}

func renderAnimeSearch(items []subject) plugin.Result {
	if len(items) == 0 {
		return plugin.Result{Text: "没有找到匹配的 Bangumi 动画条目。"}
	}
	var reply strings.Builder
	reply.WriteString("Bangumi 动画搜索")
	for i, item := range items {
		title := item.title()
		if original := feed.PlainText(item.Name, subjectTitleMax); original != "" && original != title {
			title += "（原名：" + original + "）"
		}
		fmt.Fprintf(&reply, "\n%d. ", i+1)
		writeSubject(&reply, title, item.ID)
	}
	if len(items) == maxSearchResults {
		fmt.Fprintf(&reply, "\n最多显示 %d 条结果；没找到想要的动画时，可尝试更具体的关键词。", maxSearchResults)
	}
	reply.WriteString(watchlistHint)
	return plugin.Result{Text: reply.String()}
}

func queryAnimeSearch(ctx context.Context, keyword string) (plugin.Result, error) {
	items, err := searchAnime(ctx, keyword)
	if err != nil {
		return plugin.Result{}, err
	}
	return renderAnimeSearch(items), nil
}
