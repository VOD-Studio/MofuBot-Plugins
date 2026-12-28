package docs

import (
	"context"
	"errors"
	"slices"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
)

var (
	errDocsOff = errors.New("管理员没有打开文档问答")
	errNoRoom  = errors.New("这里没有对应的 GitHub 仓库")
)

// version 隔离公开和私有的索引，也不沿用同名旧仓库的授权。
type version struct {
	ID      int64 `json:"repo_id"`
	Private bool  `json:"private,omitempty"`
}

type source struct {
	repo, room string
	info       gh.Repo
}

func (s source) version() version { return version{s.info.ID, s.info.Private} }

func enabled(set issue.Settings, repo string) bool {
	on, explicit := set.Answers[repo]
	return (!explicit || on) && slices.Contains(set.Repos, repo)
}

func bound(set issue.Settings, repo, room string) bool {
	return room != "" && slices.Contains(set.Rooms[room], repo)
}

func (s source) allowed(set issue.Settings) bool {
	return enabled(set, s.repo) && bound(set, s.repo, s.room) &&
		(!s.info.Private || set.PrivateAnswers[s.repo][s.room] == s.info.ID)
}

func allowedRoom(set issue.Settings, repo string, v version) string {
	if !enabled(set, repo) {
		return ""
	}
	for room := range set.Rooms {
		if bound(set, repo, room) && (!v.Private || set.PrivateAnswers[repo][room] == v.ID) {
			return room
		}
	}
	return ""
}

func (l *Library) metadata(ctx context.Context, repo string) (source, error) {
	info, err := l.Desk.GitHub.Repo(ctx, repo)
	if err == nil && (info.ID == 0 || info.Branch == "") {
		err = gh.ErrAccess
	}
	return source{repo: repo, info: info}, err
}

// observeLocked 丢掉已经不符合可见性或仓库身份的读取和回答。
func (l *Library) observeLocked(s source) {
	v := s.version()
	if previous := l.seen[s.repo]; previous != (version{}) && previous != v {
		l.forgetLocked(s.repo)
		for q := range l.active {
			if slices.ContainsFunc(q.sources, func(src source) bool { return src.repo == s.repo && src.version() != v }) {
				q.cancel()
			}
		}
	}
	l.seen[s.repo] = v
}

// Change 串行化权限设置与索引使用。只在持久化成功后撤销在途读取。
func (l *Library) Change(ctx context.Context, change func(*issue.Settings) error) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	var set issue.Settings
	var oldRepos, oldPrivate []string
	err := l.Desk.Change(ctx, func(s *issue.Settings) error {
		oldRepos = slices.Clone(s.Repos)
		oldPrivate = oldPrivate[:0]
		for repo := range s.PrivateAnswers {
			oldPrivate = append(oldPrivate, repo)
		}
		if err := change(s); err != nil {
			return err
		}
		for repo, rooms := range s.PrivateAnswers {
			for room := range rooms {
				if !bound(*s, repo, room) {
					delete(rooms, room)
				}
			}
			if !enabled(*s, repo) || len(rooms) == 0 {
				delete(s.PrivateAnswers, repo)
			}
		}
		for repo, on := range s.Answers {
			if on {
				delete(s.Answers, repo)
			}
		}
		set = *s
		return nil
	})
	if err != nil {
		return err
	}
	for q := range l.active {
		if slices.ContainsFunc(q.sources, func(s source) bool { return !s.allowed(set) }) {
			q.cancel()
		}
	}
	for repo, r := range l.busy {
		if !r.allowed(set) {
			l.stopLocked(repo)
		}
	}
	for _, repo := range oldRepos {
		v := l.seen[repo]
		if allowedRoom(set, repo, v) == "" || (v.ID == 0 && len(set.PrivateAnswers[repo]) == 0 && slices.Contains(oldPrivate, repo)) {
			l.forgetLocked(repo)
		}
		if !slices.Contains(set.Repos, repo) {
			delete(l.seen, repo)
		}
	}
	return nil
}

// Grant 只在指定群仍绑定仓库、且 GitHub 确认仓库当前为私有时授予读取权。
func (l *Library) Grant(ctx context.Context, repo, room string, on bool) error {
	check := func(set issue.Settings) error {
		if !slices.Contains(set.Repos, repo) || !bound(set, repo, room) {
			return errNoRoom
		}
		if on && !enabled(set, repo) {
			return errDocsOff
		}
		return nil
	}
	var id int64
	if on {
		set, err := l.Desk.Settings(ctx)
		if err != nil {
			return err
		}
		if err := check(set); err != nil {
			return err
		}
		s, err := l.metadata(ctx, repo)
		if err != nil {
			return err
		}
		if !s.info.Private {
			return errors.New("这是公开仓库，不需要私有文档授权")
		}
		id = s.info.ID
	}
	return l.Change(ctx, func(set *issue.Settings) error {
		if err := check(*set); err != nil {
			return err
		}
		if !on {
			delete(set.PrivateAnswers[repo], room)
			return nil
		}
		if set.PrivateAnswers == nil {
			set.PrivateAnswers = map[string]map[string]int64{}
		}
		if set.PrivateAnswers[repo] == nil {
			set.PrivateAnswers[repo] = map[string]int64{}
		}
		set.PrivateAnswers[repo][room] = id
		return nil
	})
}

// Read 在确认至少一个群可以查询后，手动刷新仓库的文档。
func (l *Library) Read(ctx context.Context, repo string) error {
	set, err := l.Desk.Settings(ctx)
	if err != nil {
		return err
	}
	if allowedRoom(set, repo, version{}) == "" {
		return errDocsOff
	}
	s, err := l.metadata(ctx, repo)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	set, err = l.Desk.Settings(ctx)
	if err != nil {
		return err
	}
	l.observeLocked(s)
	s.room = allowedRoom(set, repo, s.version())
	if s.room == "" {
		return errDocsOff
	}
	old := l.index(repo, func(v version) bool { return v == s.version() })
	l.startLocked(ctx, s, old)
	return nil
}

type question struct {
	sources []source
	cancel  context.CancelFunc
}

func (l *Library) authorize(ctx context.Context, scope plugin.Scope) (context.Context, *question, error) {
	if !scope.Room || scope.SiteID == "" || scope.RoomID == "" {
		return nil, nil, errNoRoom
	}
	room := issue.Key(plugin.RoomRef{SiteID: scope.SiteID, RoomID: scope.RoomID})
	set, err := l.Desk.Settings(ctx)
	if err != nil {
		return nil, nil, err
	}
	repos := set.Rooms[room]
	if len(repos) == 0 {
		return nil, nil, errNoRoom
	}
	var found []source
	var why error
	for _, repo := range repos {
		if !enabled(set, repo) {
			continue
		}
		s, err := l.metadata(ctx, repo)
		if err != nil {
			why = err
			continue
		}
		s.room = room
		found = append(found, s)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(found) > 0 {
		set, err = l.Desk.Settings(ctx)
		if err != nil {
			return nil, nil, err
		}
		for _, s := range found {
			l.observeLocked(s)
		}
		found = slices.DeleteFunc(found, func(s source) bool { return !s.allowed(set) })
	}
	if len(found) == 0 {
		if why != nil {
			return nil, nil, errors.New(reason(why))
		}
		return nil, nil, errDocsOff
	}
	ctx, cancel := context.WithCancel(ctx)
	q := &question{sources: found, cancel: cancel}
	l.active[q] = struct{}{}
	return ctx, q, nil
}

func (l *Library) end(q *question) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.active, q)
	q.cancel()
}

// verify 关键词模型可能等很久，把文档交给回答模型前再查可见性。
func (l *Library) verify(ctx context.Context, sources []indexed) error {
	for _, s := range sources {
		if ctx.Err() != nil {
			return errDocsOff
		}
		latest, err := l.metadata(ctx, s.repo)
		if err != nil {
			return errors.New(reason(err))
		}
		l.mu.Lock()
		if ctx.Err() == nil {
			l.observeLocked(latest)
		}
		l.mu.Unlock()
		if s.version() != latest.version() {
			return errDocsOff
		}
	}
	if ctx.Err() != nil {
		return errDocsOff
	}
	return nil
}
