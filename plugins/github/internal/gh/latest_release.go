package gh

import (
	"context"
	"strconv"
	"time"
)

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
