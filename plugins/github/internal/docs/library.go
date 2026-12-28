// Package docs 读仓库的 README、文档、Wiki 和发布说明，用里面写的回答群里的问题，并注明出处。
package docs

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
)

// 文档从哪里来。
const (
	File    = "file"
	Wiki    = "wiki"
	Release = "release"
)

const (
	// fresh 以内不再去看有没有更新。
	fresh = time.Hour
	// 一个仓库最多读这么多，太大的文件多半是生成的。
	mostFiles, mostWiki, largest = 300, 100, 256 << 10
	// patience 是第一次读文档时，提问的人最多等多久。
	patience = 25 * time.Second
)

// ErrReading 表示第一次读还没有读完。
var ErrReading = errors.New("正在第一次读仓库的文档，过一两分钟再问")

// Page 是一篇文档。
type Page struct {
	Kind  string `json:"kind"`
	Title string `json:"title"`
	URL   string `json:"url"`
	// SHA 不变时不用重新下载。
	SHA  string `json:"sha,omitempty"`
	Text string `json:"text"`
}

// Index 是一个仓库的全部文档。
type Index struct {
	version
	At    time.Time `json:"at"`
	Pages []Page    `json:"pages"`
	// Latest 是最新的正式版本，用来回答“最新版是多少”。
	Latest *Passage `json:"latest,omitempty"`

	shelf *shelf
}

// Count 数某一类有几篇。
func (i *Index) Count(kind string) (n int) {
	for _, p := range i.Pages {
		if p.Kind == kind {
			n++
		}
	}
	return n
}

// Library 保存各个仓库的文档。
type Library struct {
	Desk *issue.Desk

	host *plugin.Host
	dir  string
	work sync.WaitGroup
	mu   sync.Mutex
	have map[string]*Index
	// busy 是正在读的仓库，读完时关闭。failed 是上次没有读成的原因。
	busy   map[string]*reading
	failed map[string]error
	seen   map[string]version
	active map[*question]struct{}
}

// reading 是正在读的一次，撤销用来读取的权限时取消。
type reading struct {
	source
	done   chan struct{}
	cancel context.CancelFunc
}

// Init 在插件启动时调用。
func (l *Library) Init(h *plugin.Host, dir string) error {
	l.host, l.dir = h, filepath.Join(dir, "docs")
	l.have, l.busy, l.failed = map[string]*Index{}, map[string]*reading{}, map[string]error{}
	l.seen, l.active = map[string]version{}, map[*question]struct{}{}
	return os.MkdirAll(l.dir, 0o700)
}

// Wait 等后台的事做完，测试用。
func (l *Library) Wait() { l.work.Wait() }

func (l *Library) file(repo string) string {
	return filepath.Join(l.dir, strings.ReplaceAll(strings.ToLower(repo), "/", "~")+".json")
}

// index 只载入有明确来源、仍能用的文档。调用方持有 l.mu。
func (l *Library) index(repo string, allowed func(version) bool) *Index {
	if v := l.have[repo]; v != nil {
		if allowed(v.version) {
			return v
		}
		return nil
	}
	raw, err := os.ReadFile(l.file(repo))
	var v Index
	if err != nil || json.Unmarshal(raw, &v) != nil || v.ID == 0 || !allowed(v.version) {
		return nil
	}
	v.shelf = arrange(v.Pages)
	l.have[repo] = &v
	return &v
}

func (l *Library) stopLocked(repo string) {
	if r := l.busy[repo]; r != nil {
		r.cancel()
		delete(l.busy, repo)
	}
}

func (l *Library) forgetLocked(repo string) {
	l.stopLocked(repo)
	delete(l.have, repo)
	delete(l.failed, repo)
	_ = os.Remove(l.file(repo))
}

// Status 只展示本地索引状态，不探测 GitHub。
func (l *Library) Status(ctx context.Context, repo string) (*Index, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	set, err := l.Desk.Settings(ctx)
	if err != nil {
		return nil, false, err
	}
	if !enabled(set, repo) {
		return nil, false, nil
	}
	v := l.index(repo, func(v version) bool {
		return (l.seen[repo] == version{} || l.seen[repo] == v) && allowedRoom(set, repo, v) != ""
	})
	return v, l.busy[repo] != nil, l.failed[repo]
}

// startLocked 启动一次已授权的读取，问答超时不会中断它，撤权会。
func (l *Library) startLocked(ctx context.Context, src source, old *Index) <-chan struct{} {
	repo := src.repo
	if r := l.busy[repo]; r != nil {
		return r.done
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
	me := &reading{source: src, done: make(chan struct{}), cancel: cancel}
	l.busy[repo] = me
	l.work.Go(func() {
		defer cancel()
		v, err := l.read(ctx, src, old)
		if l.keep(repo, me, v, err) {
			_, _ = l.host.Push(ctx, plugin.UIPushParams{UI: issue.Screen, Reload: true})
		}
	})
	return me.done
}

// keep 存下读好的文档，读到一半时关掉了的不要，返回假。
func (l *Library) keep(repo string, me *reading, v *Index, err error) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	defer close(me.done)
	if l.busy[repo] != me {
		return false
	}
	delete(l.busy, repo)
	if err == nil {
		err = l.save(repo, v)
	}
	if err != nil {
		slog.Warn("没有读完仓库的文档", "repo", repo, "error", err)
		l.failed[repo] = err
		return true
	}
	l.have[repo] = v
	delete(l.failed, repo)
	return true
}

func (l *Library) save(repo string, v *Index) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.WriteFile(l.file(repo)+".new", raw, 0o600); err != nil {
		return err
	}
	return os.Rename(l.file(repo)+".new", l.file(repo))
}

// ready 返回能检索的文档。旧了就在后台更新，这次先用旧的。
func (l *Library) ready(ctx context.Context, src source) (*Index, error) {
	repo := src.repo
	match := func(v version) bool { return v == src.version() }
	l.mu.Lock()
	if ctx.Err() != nil {
		l.mu.Unlock()
		return nil, ctx.Err()
	}
	v := l.index(repo, match)
	if v != nil {
		if l.Desk.Now().Sub(v.At) > fresh {
			l.startLocked(ctx, src, v)
		}
		l.mu.Unlock()
		return v, nil
	}
	done := l.startLocked(ctx, src, nil)
	l.mu.Unlock()

	select {
	case <-done:
	case <-time.After(patience):
		return nil, ErrReading
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	v, err := l.index(repo, match), l.failed[repo]
	if v == nil && err == nil {
		err = ErrReading
	}
	return v, err
}

func (l *Library) read(ctx context.Context, src source, old *Index) (*Index, error) {
	repo, info := src.repo, src.info
	out := &Index{version: src.version(), At: l.Desk.Now()}
	files, err := l.Desk.GitHub.Files(ctx, repo, info.Branch)
	if err != nil {
		return nil, err
	}
	known := map[string]string{}
	if old != nil {
		for _, p := range old.Pages {
			if p.SHA != "" {
				known[p.SHA] = p.Text
			}
		}
	}
	base := "https://github.com/" + repo + "/blob/" + (&url.URL{Path: info.Branch}).EscapedPath() + "/"
	files = pick(files)
	pages := make([]Page, len(files))
	errs := make([]error, len(files))
	var group sync.WaitGroup
	slots := make(chan struct{}, 6)
filesLoop:
	for i, f := range files {
		pages[i] = Page{Kind: File, Title: f.Path, URL: base + (&url.URL{Path: f.Path}).EscapedPath(), SHA: f.SHA}
		if text, ok := known[f.SHA]; ok {
			pages[i].Text = text
			continue
		}
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			break filesLoop
		}
		group.Go(func() {
			defer func() { <-slots }()
			raw, err := l.Desk.GitHub.Blob(ctx, repo, f.SHA)
			pages[i].Text, errs[i] = strings.ToValidUTF8(string(raw), ""), err
		})
	}
	group.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	out.Pages = pages
	if info.HasWiki && !info.Private {
		wiki, err := l.wiki(ctx, repo)
		if err != nil {
			return nil, err
		}
		out.Pages = append(out.Pages, wiki...)
	}
	releases, err := l.Desk.GitHub.Releases(ctx, repo)
	if err != nil {
		return nil, err
	}
	for _, r := range releases {
		day := r.Published.Format(time.DateOnly)
		if out.Latest == nil && !r.Prerelease {
			out.Latest = &Passage{Title: "最新版本", URL: r.URL, Text: repo + " 最新的正式版本是 " + r.Tag + "，" + day + " 发布。"}
		}
		out.Pages = append(out.Pages, Page{Kind: Release, Title: "发布说明 " + r.Tag + "（" + day + "）", URL: r.URL, Text: r.Body})
	}
	current, err := l.metadata(ctx, repo)
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	if ctx.Err() == nil {
		l.observeLocked(current)
	}
	l.mu.Unlock()
	if current.version() != src.version() {
		return nil, errDocsOff
	}
	out.shelf = arrange(out.Pages)
	return out, nil
}

var (
	// skipped 是不给使用者看的目录和文件。
	skipped = regexp.MustCompile(`(?i)(^|/)(\.[^/]+|node_modules|vendor|third_party|oh_modules|testdata|tests?|__tests__|fixtures|agents)/`)
	boring  = regexp.MustCompile(`(?i)^(changelog|license|licence|copying|notice|code_of_conduct|agents|claude|gemini|copilot-instructions|pull_request_template)\b`)
)

// pick 挑出文档：靠外面的在前，太大的不要。
func pick(files []gh.File) []gh.File {
	files = slices.DeleteFunc(slices.Clone(files), func(f gh.File) bool {
		switch strings.ToLower(path.Ext(f.Path)) {
		case ".md", ".mdx", ".markdown":
		default:
			return true
		}
		return f.Size == 0 || f.Size > largest || skipped.MatchString(f.Path) || boring.MatchString(path.Base(f.Path))
	})
	slices.SortStableFunc(files, func(a, b gh.File) int { return strings.Count(a.Path, "/") - strings.Count(b.Path, "/") })
	return files[:min(len(files), mostFiles)]
}

var (
	double = regexp.MustCompile(`\[\[(?:[^\]|]*\|)?([^\]|]+)\]\]`)
	single = regexp.MustCompile(`\]\(\s*<?([^)\s>]+)`)
)

// wiki 从首页和侧栏出发，顺着链接读 Wiki。GitHub 没有列出页面的接口，没有链接指着的页面读不到。
func (l *Library) wiki(ctx context.Context, repo string) (out []Page, err error) {
	home := "https://github.com/" + repo + "/wiki"
	queue := []string{"Home", "_Sidebar", "_Footer"}
	seen := map[string]bool{"home": true, "_sidebar": true, "_footer": true}
	for tries := 0; len(queue) > 0 && len(out) < mostWiki && tries < 2*mostWiki; tries++ {
		name := queue[0]
		queue = queue[1:]
		text, err := l.Desk.GitHub.WikiPage(ctx, repo, name)
		if err != nil {
			return nil, err
		}
		if text == "" {
			continue
		}
		if !strings.HasPrefix(name, "_") {
			address := home + "/" + url.PathEscape(name)
			if name == "Home" {
				address = home
			}
			out = append(out, Page{Kind: Wiki, Title: "Wiki " + strings.ReplaceAll(name, "-", " "), URL: address, Text: text})
		}
		for _, next := range links(text, repo) {
			if key := strings.ToLower(next); !seen[key] {
				seen[key] = true
				queue = append(queue, next)
			}
		}
	}
	return out, nil
}

// links 找出指向 Wiki 其他页面的链接。
func links(text, repo string) (out []string) {
	for _, m := range double.FindAllStringSubmatch(text, -1) {
		out = append(out, m[1])
	}
	for _, m := range single.FindAllStringSubmatch(text, -1) {
		to := m[1]
		if full, err := url.Parse(to); err == nil && full.Host != "" {
			rest, ok := strings.CutPrefix(strings.ToLower(full.Path), "/"+strings.ToLower(repo)+"/wiki/")
			if full.Host != "github.com" || !ok {
				continue
			}
			to = full.Path[len(full.Path)-len(rest):]
		}
		to = strings.TrimPrefix(to, "./")
		if i := strings.LastIndex(to, "wiki/"); i >= 0 {
			to = to[i+len("wiki/"):]
		}
		if name, err := url.PathUnescape(to); err == nil {
			out = append(out, name)
		}
	}
	for i, name := range out {
		name, _, _ = strings.Cut(name, "#")
		out[i] = strings.ReplaceAll(strings.TrimSpace(strings.TrimSuffix(name, ".md")), " ", "-")
	}
	return slices.DeleteFunc(out, func(s string) bool { return s == "" || len(s) > 200 || strings.ContainsAny(s, "/:?\\") })
}
