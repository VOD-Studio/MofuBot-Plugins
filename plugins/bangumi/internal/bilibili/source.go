package bilibili

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot-plugins/internal/feed"
)

const (
	biliAPI      = "https://api.bilibili.com/x/polymer/web-dynamic/v1/feed/space?host_mid="
	rssHubRoute  = "/bilibili/user/dynamic/"
	dynamicPage  = "https://t.bilibili.com/"
	maxFeedItems = 32
	fetchTimeout = 6 * time.Second
)

var (
	errFormat     = errors.New("数据源未返回可识别的完整动态列表")
	errRisk       = errors.New("B 站暂时限制了匿名访问")
	errRSSHubBase = errors.New("RSSHub 基址须为公开 HTTPS 地址，可带路径前缀，但不可带登录信息、查询参数或片段")
)

type dynamicSource struct {
	rssPrefix string
}

type dynamic struct {
	ID      string `json:"id"`
	When    int64  `json:"when"`
	Kind    string `json:"kind,omitempty"`
	Title   string `json:"title"`
	Summary string `json:"summary,omitempty"`
}

type biliItem struct {
	ID      string `json:"id_str"`
	Type    string `json:"type"`
	Modules struct {
		Author struct {
			UID json.Number `json:"mid"`
			TS  json.Number `json:"pub_ts"`
		} `json:"module_author"`
		Body struct {
			Desc struct {
				Text string `json:"text"`
			} `json:"desc"`
			Major struct {
				Archive struct {
					Title string `json:"title"`
					Desc  string `json:"desc"`
				} `json:"archive"`
				Article struct {
					Title string `json:"title"`
					Desc  string `json:"desc"`
				} `json:"article"`
				Opus struct {
					Title   string `json:"title"`
					Summary struct {
						Text string `json:"text"`
					} `json:"summary"`
				} `json:"opus"`
			} `json:"major"`
		} `json:"module_dynamic"`
	} `json:"modules"`
}

func configuredSource(value any) (dynamicSource, error) {
	if value == nil {
		return dynamicSource{}, nil
	}
	raw, ok := value.(string)
	if !ok {
		return dynamicSource{}, errRSSHubBase
	}
	if strings.TrimSpace(raw) == "" {
		return dynamicSource{}, nil
	}
	base := feed.ParseHTTPS(raw)
	if base == nil || base.RawQuery != "" || base.ForceQuery || strings.Contains(raw, "#") || base.RawPath != "" {
		return dynamicSource{}, errRSSHubBase
	}
	prefix := strings.TrimSuffix(base.Path, "/")
	if prefix != "" && (path.Clean(prefix) != prefix || strings.HasSuffix(prefix, strings.TrimSuffix(rssHubRoute, "/")) || strings.Contains(prefix, rssHubRoute) || strings.ContainsFunc(prefix, func(r rune) bool {
		return !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || strings.ContainsRune("/._~-", r))
	})) {
		return dynamicSource{}, errRSSHubBase
	}
	base.Path = prefix + rssHubRoute
	return dynamicSource{rssPrefix: base.String()}, nil
}

func (w *Watcher) UsesRSSHub() bool {
	source := w.source.Load()
	return source != nil && source.rssPrefix != ""
}

type PostStatus int

const (
	Available PostStatus = iota
	Restricted
	Unavailable
)

// CheckPosts uses the same source as /bili, never a UID from someone's follows.
func (w *Watcher) CheckPosts(ctx context.Context) PostStatus {
	_, err := w.fetch(ctx, "946974")
	switch {
	case errors.Is(err, errRisk):
		return Restricted
	case err != nil:
		return Unavailable
	default:
		return Available
	}
}

func (w *Watcher) fetch(ctx context.Context, uid string) ([]dynamic, error) {
	source := w.source.Load()
	if source == nil {
		return nil, errors.New("B 站动态插件尚未初始化")
	}
	select {
	case w.slots <- struct{}{}:
		defer func() { <-w.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	if source.rssPrefix != "" {
		data, err := w.read(ctx, source.rssPrefix+uid, feed.MaxBytes)
		if err != nil {
			return nil, errors.New("RSSHub 暂不可用，请稍后再试或请管理员检查公开动态源")
		}
		items, err := parseRSSHub(data, uid)
		if err != nil {
			return nil, errors.New("RSSHub 未返回有效动态，请管理员检查路由、UID 和动态链接格式")
		}
		return items, nil
	}
	data, err := w.read(ctx, biliAPI+uid, feed.MaxBytes)
	if err != nil {
		return nil, errors.New("暂时无法读取 B 站公开动态，可能是网络问题或访问受限；请稍后再试，或请管理员配置 RSSHub")
	}
	items, err := parseBili(data, uid)
	if errors.Is(err, errRisk) {
		return nil, fmt.Errorf("%w，请稍后再试，或请管理员配置公开 RSSHub 动态源", errRisk)
	}
	if err != nil {
		return nil, errors.New("B 站未返回有效动态，请核对 UID、稍后再试，或请管理员配置 RSSHub")
	}
	return items, nil
}

func parseBili(data []byte, uid string) ([]dynamic, error) {
	var response struct {
		Code *int `json:"code"`
		Data *struct {
			HasMore bool       `json:"has_more"`
			Items   []biliItem `json:"items"`
		} `json:"data"`
	}
	if json.Unmarshal(data, &response) != nil || response.Code == nil {
		return nil, errFormat
	}
	switch *response.Code {
	case -101, -352, -403, -412, -509:
		return nil, errRisk
	case 0:
	default:
		return nil, errFormat
	}
	if response.Data == nil || response.Data.Items == nil || len(response.Data.Items) > maxFeedItems || response.Data.HasMore && len(response.Data.Items) == 0 {
		return nil, errFormat
	}
	items := make([]dynamic, 0, len(response.Data.Items))
	for _, item := range response.Data.Items {
		if item.Type == "DYNAMIC_TYPE_LIVE_RCMD" {
			continue // 正在直播状态不算一条已发布动态。
		}
		when, err := item.Modules.Author.TS.Int64()
		if err != nil || !validTime(when) || item.Modules.Author.UID.String() != uid || !positiveID(item.ID) {
			return nil, errFormat
		}
		body := item.Modules.Body
		entry := dynamic{ID: item.ID, When: when}
		switch item.Type {
		case "DYNAMIC_TYPE_AV":
			entry.Kind = "视频"
			entry.Title = cleanText(body.Major.Archive.Title, 90)
			entry.Summary = cleanText(body.Desc.Text, 140)
			if entry.Summary == "" {
				entry.Summary = cleanText(body.Major.Archive.Desc, 140)
			}
		case "DYNAMIC_TYPE_WORD", "DYNAMIC_TYPE_DRAW", "DYNAMIC_TYPE_ARTICLE", "DYNAMIC_TYPE_FORWARD":
			entry.Kind = "图文"
			if item.Type == "DYNAMIC_TYPE_FORWARD" {
				entry.Kind = "转发"
			}
			entry.Title = cleanText(body.Major.Opus.Title, 90)
			entry.Summary = cleanText(body.Major.Opus.Summary.Text, 140)
			if entry.Title == "" {
				entry.Title = cleanText(body.Major.Article.Title, 90)
			}
			if entry.Summary == "" {
				entry.Summary = cleanText(body.Desc.Text, 140)
			}
			if entry.Summary == "" {
				entry.Summary = cleanText(body.Major.Article.Desc, 140)
			}
		default:
			entry.Title = cleanText(body.Major.Opus.Title, 90)
			entry.Summary = cleanText(body.Desc.Text, 140)
		}
		items = append(items, entry)
	}
	return newestFirst(items), nil
}

func parseRSSHub(data []byte, uid string) ([]dynamic, error) {
	var doc struct {
		XMLName xml.Name `xml:"rss"`
		Channel *struct {
			Link  string `xml:"link"`
			Items []struct {
				Title       string `xml:"title"`
				Description string `xml:"description"`
				Link        string `xml:"link"`
				GUID        string `xml:"guid"`
				Published   string `xml:"pubDate"`
			} `xml:"item"`
		} `xml:"channel"`
	}
	decoder := xml.NewDecoder(bytes.NewReader(data))
	if decoder.Decode(&doc) != nil || doc.Channel == nil || len(doc.Channel.Items) > maxFeedItems {
		return nil, errFormat
	}
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if text, ok := token.(xml.CharData); err != nil || !ok || len(bytes.TrimSpace(text)) != 0 {
			return nil, errFormat
		}
	}
	channel := feed.ParseHTTPS(doc.Channel.Link)
	if channel == nil || !strings.EqualFold(channel.Hostname(), "space.bilibili.com") || strings.TrimSuffix(channel.Path, "/") != "/"+uid+"/dynamic" {
		return nil, errFormat
	}
	items := make([]dynamic, 0, len(doc.Channel.Items))
	for _, item := range doc.Channel.Items {
		link := strings.TrimSpace(item.Link)
		if link == "" {
			link = item.GUID
		}
		id, when := rssDynamicID(link), rssTime(item.Published)
		if id == "" || !validTime(when) {
			return nil, errFormat
		}
		items = append(items, dynamic{ID: id, When: when, Title: cleanText(item.Title, 90), Summary: cleanText(item.Description, 140)})
	}
	return newestFirst(items), nil
}

func rssDynamicID(link string) string {
	u := feed.ParseHTTPS(link)
	if u == nil || u.RawPath != "" {
		return ""
	}
	value := strings.TrimSuffix(u.Path, "/")
	var id string
	switch strings.ToLower(u.Hostname()) {
	case "t.bilibili.com":
		id, _ = strings.CutPrefix(value, "/")
	case "www.bilibili.com":
		value, ok := strings.CutPrefix(value, "/opus/")
		if ok {
			id = value
		}
	}
	if !positiveID(id) {
		return ""
	}
	return id
}

func rssTime(raw string) int64 {
	for _, layout := range [...]string{time.RFC1123Z, time.RFC1123, "Mon, 2 Jan 2006 15:04:05 -0700", time.RFC3339} {
		if date, err := time.Parse(layout, strings.TrimSpace(raw)); err == nil {
			return date.Unix()
		}
	}
	return 0
}

func validTime(seconds int64) bool { return seconds > 0 && seconds <= 253402300799 }

func positiveID(id string) bool {
	if len(id) == 0 || len(id) > 20 || id[0] < '1' || id[0] > '9' {
		return false
	}
	for i := 1; i < len(id); i++ {
		if id[i] < '0' || id[i] > '9' {
			return false
		}
	}
	_, err := strconv.ParseUint(id, 10, 64)
	return err == nil
}

func newestFirst(items []dynamic) []dynamic {
	slices.SortStableFunc(items, func(a, b dynamic) int {
		return cmp.Compare(b.When, a.When)
	})
	seen := make(map[string]struct{}, len(items))
	return slices.DeleteFunc(items, func(entry dynamic) bool {
		_, duplicate := seen[entry.ID]
		seen[entry.ID] = struct{}{}
		return duplicate
	})
}

var inertLinks = strings.NewReplacer(".", "．", "@", "＠", "/", "／", "\\", "＼")

func cleanText(raw string, limit int) string {
	return inertLinks.Replace(feed.PlainText(raw, limit))
}
