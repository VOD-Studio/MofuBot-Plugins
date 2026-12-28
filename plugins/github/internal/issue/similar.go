package issue

import (
	"cmp"
	"context"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
)

var (
	prefix = regexp.MustCompile(`^\s*(?:\[[^\]]{1,32}\]|【[^】]{1,32}】|[a-z]+(?:\([^)]{1,32}\))?[:：])\s*`)
	term   = regexp.MustCompile(`[A-Za-z0-9][A-Za-z0-9_.+-]*|\p{Han}+`)
)

// alike 找出标题相近的 issue。GitHub 的搜索不会切分中文，所以再和最近 100 个逐个比。
func (d *Desk) alike(ctx context.Context, repo, title string, info Info, search bool) []Similar {
	list := info.Recent
	var words []string
	if search {
		words = anchors(title)
		list = slices.Clone(list)
	}
	for _, w := range words {
		found, err := d.GitHub.Search(ctx, repo, w)
		if err != nil {
			slog.Warn("查重没有搜完", "repo", repo, "error", err)
			break
		}
		list = append(list, found...)
	}
	mine := pairs(title)
	seen := map[int]bool{}
	var out []Similar
	for _, v := range list {
		if seen[v.Number] || v.Pull != nil {
			continue
		}
		seen[v.Number] = true
		if s := dice(mine, pairs(v.Title)); s >= 0.4 {
			out = append(out, Similar{v.Number, Clip(v.Title, 200), v.State, v.URL, s})
		}
	}
	slices.SortFunc(out, func(a, b Similar) int {
		return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(b.Number, a.Number))
	})
	return out[:min(len(out), 5)]
}

// Find 按标题找 issue，最像的在前。
func (d *Desk) Find(ctx context.Context, repo, query string) ([]gh.Issue, error) {
	list, _, err := d.GitHub.Listed(ctx, repo, "all", 1, 100)
	if err != nil {
		return nil, err
	}
	words := strings.Fields(strings.ToLower(query))
	list = slices.DeleteFunc(list, func(v gh.Issue) bool {
		title := strings.ToLower(v.Title)
		return slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(title, w) })
	})
	found, err := d.GitHub.Search(ctx, repo, query)
	if err != nil {
		if len(list) > 0 {
			return list, nil
		}
		return nil, err
	}
	for _, v := range found {
		if v.Pull == nil && !slices.ContainsFunc(list, func(x gh.Issue) bool { return x.Number == v.Number }) {
			list = append(list, v)
		}
	}
	return list, nil
}

// anchors 挑出最有特点的两个词去搜。
func anchors(title string) []string {
	var out []string
	for _, w := range term.FindAllString(prefix.ReplaceAllString(title, ""), -1) {
		if r := []rune(w); unicode.Is(unicode.Han, r[0]) && len(r) > 4 {
			w = string(r[:4])
		}
		if len([]rune(w)) >= 2 {
			out = append(out, w)
		}
	}
	slices.SortStableFunc(out, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	return out[:min(len(out), 2)]
}

// pairs 是标题里相邻的两个字。
func pairs(title string) map[string]int {
	r := []rune(strings.ToLower(strings.Join(term.FindAllString(prefix.ReplaceAllString(title, ""), -1), "")))
	out := map[string]int{}
	for i := 0; i+1 < len(r); i++ {
		out[string(r[i:i+2])]++
	}
	return out
}

func dice(a, b map[string]int) float64 {
	total, same := 0, 0
	for k, n := range a {
		total += n
		same += min(n, b[k])
	}
	for _, n := range b {
		total += n
	}
	if total == 0 {
		return 0
	}
	return 2 * float64(same) / float64(total)
}
