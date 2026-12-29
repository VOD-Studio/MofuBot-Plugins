package issue

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/form"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
)

const (
	// keepOpen 是没提交的草稿留多久，keepDone 是提交过和放弃了的记录留多久。
	keepOpen, keepDone = 30 * 24 * time.Hour, 180 * 24 * time.Hour
	// 每人每小时和每个群同时最多几份，免得有人刷模型的用量。
	perPerson, perRoom = 5, 30
	fresh              = 10 * time.Minute
	// stuck 是整理多久还没完就当作中断了。
	stuck = 15 * time.Minute
)

// Screen 是后台界面的编号，草稿变了就让它重新索取。
const Screen = "github"

// 谁可以用 /issue。
const (
	Everyone = "everyone"
	Managers = "managers"
)

// Settings 在后台页面里改。
type Settings struct {
	// Repos 是接进来的仓库。
	Repos []string `json:"repos,omitempty"`
	// Rooms 是每个群用哪些仓库，第一个是默认的。没有写的群不能用。
	Rooms map[string][]string `json:"rooms,omitempty"`
	// Who 是谁可以整理 issue，空的当作 Everyone。
	Who string `json:"who,omitempty"`
	// Quiet 表示不先问说话的人愿不愿意公开。
	Quiet bool `json:"quiet,omitempty"`
	// Locked 表示不让群管理员在群里评论、关闭和重新打开。
	Locked bool `json:"locked,omitempty"`
	// Silent 表示 issue 有进展时不告诉反馈的人。
	Silent bool `json:"silent,omitempty"`
	// Notices 是往哪里发仓库的动态。
	Notices []Notice `json:"notices,omitempty"`
	// Answers 只保留关闭状态。旧版的 true 不授权读取私有仓库。
	Answers map[string]bool `json:"answers,omitempty"`
	// PrivateAnswers 按仓库、群保存明确授予的 GitHub 仓库 ID。
	PrivateAnswers map[string]map[string]int64 `json:"private_answers,omitempty"`
}

// 可以通知的动态。
const (
	OnRelease    = "release"
	OnPrerelease = "prerelease"
	OnIssue      = "issue"
	OnPull       = "pull"
	OnFailure    = "failure"
	OnDigest     = "digest"
)

// Notice 是把一个仓库的动态发到一个群或私聊。同一个地方和仓库只有一条。
type Notice struct {
	// ID 在退订后重新订阅时更换。旧订阅保留空值。
	ID   string         `json:"id,omitempty"`
	Room plugin.RoomRef `json:"room"`
	Name string         `json:"name"`
	// Direct 表示是和管理员的私聊。
	Direct bool     `json:"direct,omitempty"`
	Repo   string   `json:"repo"`
	On     []string `json:"on,omitempty"`
	// Since 是每一样从什么时候打开的，在那以前的不发。
	Since map[string]time.Time `json:"since,omitempty"`
	// Versions 区分取消后重新打开的通知，包括简报。
	Versions map[string]string `json:"versions,omitempty"`
	// Digest 是几点发前一天的简报，-1 表示不发。
	Digest int `json:"digest"`
}

// Key 是一个群在 Settings.Rooms 里的键。
func Key(r plugin.RoomRef) string { return r.SiteID + "|" + r.RoomID }

var (
	drafts   = plugin.Collection[Draft]{Name: "drafts", Scope: plugin.PerPlugin}
	settings = plugin.Collection[Settings]{Name: "settings", Scope: plugin.PerPlugin}
	// cards 从群里的消息找到草稿，键是 Key 和消息编号。
	cards = plugin.Collection[string]{Name: "cards", Scope: plugin.PerPlugin}
)

// Desk 管着全部草稿。
type Desk struct {
	GitHub *gh.Client
	Now    func() time.Time

	host *plugin.Host
	dir  string
	zone *time.Location
	work sync.WaitGroup

	mu    sync.Mutex
	repos map[string]Info
	busy  map[string]chan struct{}
}

// Info 是一个仓库的情况和模板，缓存一会儿。
type Info struct {
	gh.Repo
	form.Set
	Labels []string
	Recent []gh.Issue
	at     time.Time
}

// Init 在插件启动时调用。
func (d *Desk) Init(h *plugin.Host, dir string, zone *time.Location) error {
	d.host, d.dir, d.zone = h, filepath.Join(dir, "media"), zone
	d.repos, d.busy = map[string]Info{}, map[string]chan struct{}{}
	if d.Now == nil {
		d.Now = time.Now
	}
	return os.MkdirAll(d.dir, 0o700)
}

// Wait 等后台的事做完，测试用。
func (d *Desk) Wait() { d.work.Wait() }

// later 在这次调用返回以后继续做。草稿存在 PerPlugin 里，发消息用 RoomRef，都不需要这次调用还有效。
func (d *Desk) later(ctx context.Context, id string, run func(ctx context.Context) error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
	d.work.Go(func() {
		defer cancel()
		if err := run(ctx); err != nil {
			slog.Error("处理草稿失败", "draft", id, "error", err)
		}
		d.refresh(ctx)
	})
}

func (d *Desk) refresh(ctx context.Context) {
	_, _ = d.host.Push(ctx, plugin.UIPushParams{UI: Screen, Reload: true})
}

// Settings 读取设置。
func (d *Desk) Settings(ctx context.Context) (Settings, error) {
	s, _, err := settings.Get(ctx, d.host, "main")
	return s, err
}

// Change 修改设置。
func (d *Desk) Change(ctx context.Context, change func(*Settings) error) error {
	return settings.Update(ctx, d.host, "main", change)
}

// Get 读取一份草稿。
func (d *Desk) Get(ctx context.Context, id string) (Draft, error) {
	v, ok, err := drafts.Get(ctx, d.host, id)
	if err == nil && !ok {
		err = ErrGone
	}
	return v, err
}

// ErrGone 表示草稿已经不在了。
var ErrGone = errors.New("这份草稿已经不在了")

// ErrClosed 表示草稿已经提交或放弃，不能再改。
var ErrClosed = errors.New("这份草稿已经提交或放弃了")

// Edit 修改一份还没有提交的草稿。change 可能执行几次，不能有别的作用。
func (d *Desk) Edit(ctx context.Context, id string, change func(*Draft) error) (out Draft, err error) {
	err = drafts.Update(ctx, d.host, id, func(v *Draft) error {
		switch v.State {
		case "":
			return ErrGone
		case Working, Open:
		default:
			return ErrClosed
		}
		v.Updated = d.Now()
		if err := change(v); err != nil {
			return err
		}
		out = *v
		return nil
	})
	return out, err
}

// All 列出全部草稿，新的在前，顺便删掉太旧的。
func (d *Desk) All(ctx context.Context) ([]Draft, error) {
	var out []Draft
	for after := ""; ; {
		list, next, err := drafts.List(ctx, d.host, "", after)
		if err != nil {
			return nil, err
		}
		for _, e := range list {
			v, age := e.Value, d.Now().Sub(e.Value.Updated)
			done := v.State == Posted || v.State == Dropped
			if done && age > keepDone || !done && age > keepOpen {
				if err := drafts.Delete(ctx, d.host, v.ID); err != nil {
					return nil, err
				}
				d.discard(ctx, v)
				continue
			}
			if v.State == Working && age > stuck {
				v.State, v.Note = Dropped, "整理到一半时中断了，请在群里重新发 /issue"
				if err := drafts.Put(ctx, d.host, v.ID, v); err != nil {
					return nil, err
				}
			}
			out = append(out, v)
		}
		if after = next; after == "" {
			break
		}
	}
	slices.SortFunc(out, func(a, b Draft) int { return cmp.Compare(b.ID, a.ID) })
	return out, nil
}

// discard 删掉图片和群消息的对应关系。
func (d *Desk) discard(ctx context.Context, v Draft) {
	if err := os.RemoveAll(d.folder(v.ID)); err != nil {
		slog.Warn("没有删掉草稿的图片", "draft", v.ID, "error", err)
	}
	if v.Card != "" {
		_ = cards.Delete(ctx, d.host, cardKey(v.Room, v.Card))
	}
}

func cardKey(r plugin.RoomRef, message string) string { return Key(r) + "|" + message }

func (d *Desk) folder(id string) string { return filepath.Join(d.dir, filepath.Base(id)) }

// newID 按时间排序，长度不变，后半截是随机的，放得进按钮的数据里。
func (d *Desk) newID() string {
	return strconv.FormatInt(d.Now().Unix(), 36) + strings.ToLower(rand.Text()[:6])
}

// CachedRepo 只读缓存；打开后台页面不向 GitHub 发请求。
func (d *Desk) CachedRepo(repo string) (Info, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	v, ok := d.repos[repo]
	return v, ok
}

// Repo 读取仓库的情况和模板。again 为真时不用缓存。
func (d *Desk) Repo(ctx context.Context, repo string, again bool) (Info, error) {
	v, ok := d.CachedRepo(repo)
	if ok && !again && d.Now().Sub(v.at) < fresh {
		return v, nil
	}
	v = Info{at: d.Now()}
	var err error
	if v.Repo, err = d.GitHub.Repo(ctx, repo); err != nil {
		return v, err
	}
	if v.Set, err = d.GitHub.Templates(ctx, repo); err != nil {
		return v, err
	}
	if v.Labels, err = d.GitHub.Labels(ctx, repo); err != nil {
		return v, err
	}
	if v.Recent, err = d.GitHub.Recent(ctx, repo, 100); err != nil {
		return v, err
	}
	d.mu.Lock()
	d.repos[repo] = v
	d.mu.Unlock()
	return v, nil
}

// lock 让同一份草稿不会同时提交两次。
func (d *Desk) lock(id string) (unlock func(), ok bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.busy[id] != nil {
		return nil, false
	}
	return d.claim(id), true
}

// claim 在持有 mu 时占用草稿；释放时通知等它的工作。
func (d *Desk) claim(id string) func() {
	done := make(chan struct{})
	d.busy[id] = done
	return func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		delete(d.busy, id)
		close(done)
	}
}

// wait 等前一件事做完再锁上。
func (d *Desk) wait(ctx context.Context, id string) (unlock func(), err error) {
	for ctx.Err() == nil {
		d.mu.Lock()
		done := d.busy[id]
		if done == nil {
			unlock := d.claim(id)
			d.mu.Unlock()
			return unlock, nil
		}
		d.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-done:
		}
	}
	return nil, ctx.Err()
}

// Running 表示正在提交，不是上次中断留下的。
func (d *Desk) Running(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.busy[id] != nil
}

// Health 检查接进来的仓库能不能用，结果给后台的诊断看。
func (d *Desk) Health(ctx context.Context) []plugin.Health {
	set, err := d.Settings(ctx)
	if err != nil {
		return []plugin.Health{{Name: "设置", Note: "读不出来"}}
	}
	var out []plugin.Health
	for _, repo := range set.Repos[:min(len(set.Repos), 20)] {
		_, err := d.GitHub.Repo(ctx, repo)
		h := plugin.Health{Name: repo, OK: err == nil}
		if err != nil {
			h.Note = err.Error()
		}
		out = append(out, h)
	}
	return out
}
