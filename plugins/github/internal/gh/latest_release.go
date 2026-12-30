package gh

import (
	"context"
	"strconv"
	"time"
)

// LatestReleases 一次遍历最近最多 500 条发布记录，分别挑出最新已发布的正式版与测试版。
// 不含草稿；某渠道不存在时返回零值。
func (c *Client) LatestReleases(ctx context.Context, repo string) (stable, beta Release, err error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	const (
		size     = 100
		maxPages = 5
	)
	base := "/repos/" + repo + "/releases?per_page=" + strconv.Itoa(size) + "&page="
	newer := func(a, b Release) bool {
		return b.Published.IsZero() || a.Published.After(b.Published) || (a.Published.Equal(b.Published) && a.Tag > b.Tag)
	}
	for page := 1; page <= maxPages; page++ {
		var list []Release
		if err := c.get(ctx, base+strconv.Itoa(page), &list); err != nil {
			return Release{}, Release{}, err
		}
		for _, v := range list {
			if v.Draft || v.Published.IsZero() {
				continue
			}
			if v.Prerelease {
				if newer(v, beta) {
					beta = v
				}
			} else if newer(v, stable) {
				stable = v
			}
		}
		if len(list) < size {
			break
		}
	}
	return stable, beta, nil
}

// LatestPublished 按真正的发布时间挑出指定种类的最新版本。列表可能把旧版本排在前面，不能只看第一页。
// 没有找到时返回零值。
func (c *Client) LatestPublished(ctx context.Context, repo string, prerelease bool) (Release, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	const size = 100
	base := "/repos/" + repo + "/releases?per_page=" + strconv.Itoa(size) + "&page="
	var latest Release
	for page := 1; ; page++ {
		var list []Release
		if err := c.get(ctx, base+strconv.Itoa(page), &list); err != nil {
			return Release{}, err
		}
		for _, v := range list {
			if v.Draft || v.Published.IsZero() || v.Prerelease != prerelease {
				continue
			}
			if latest.Published.IsZero() || v.Published.After(latest.Published) || v.Published.Equal(latest.Published) && v.Tag > latest.Tag {
				latest = v
			}
		}
		if len(list) < size {
			return latest, nil
		}
	}
}
