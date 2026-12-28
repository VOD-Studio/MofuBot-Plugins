package issue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/form"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
)

// 提交之前要先解决的事。
var (
	ErrToken      = errors.New("还没有填 GitHub 令牌")
	ErrMissing    = errors.New("还有必填的栏目没填")
	ErrPrivate    = errors.New("这像是安全问题，不能直接公开")
	ErrConsent    = errors.New("还有人没有同意公开自己说的话")
	ErrBusy       = errors.New("正在处理，稍等一下")
	ErrLong       = errors.New("正文太长，GitHub 最多收 65536 个字符")
	ErrStale      = errors.New("草稿变了，请查看最新内容并重新审核")
	ErrBinding    = errors.New("这个群不再绑定原仓库，不能提交")
	ErrLegacy     = errors.New("这份旧草稿不能验证材料来源及授权，请重新发 /issue")
	ErrVisibility = errors.New("仓库可见性或同意规则变了，请重新审核后再提交")
)

const maxBody = 65000

// Fields 是管理员在页面上改的内容，nil 的不改。
type Fields struct {
	Title  *string
	Values map[string]string
	Labels []string
	Target *int
}

// Save 保存管理员改过的内容，仍然遮一遍，返回有没有遮住新的内容。
func (d *Desk) Save(ctx context.Context, id string, sheet int, in Fields) (masked bool, err error) {
	_, err = d.Edit(ctx, id, func(v *Draft) error {
		if err := v.checkReview(sheet); err != nil {
			return err
		}
		masked, err = v.apply(in)
		return err
	})
	return masked, err
}

func (v *Draft) checkSheet(sheet int) error {
	if v.Sheet != sheet {
		return ErrStale
	}
	if v.RepoID == 0 {
		return ErrLegacy
	}
	return nil
}

func (v *Draft) checkReview(sheet int) error {
	if err := v.checkSheet(sheet); err != nil {
		return err
	}
	if v.State != Open || v.Organizing {
		return ErrBusy
	}
	return nil
}

func (v *Draft) apply(in Fields) (masked bool, err error) {
	clean := func(s string) string {
		s = strings.TrimSpace(s)
		out := v.mask(s)
		masked = masked || out != s
		return out
	}
	if in.Target != nil {
		if n := *in.Target; n != 0 && !slices.ContainsFunc(v.Similar, func(s Similar) bool { return s.Number == n }) {
			return false, ErrStale
		}
		v.Target = *in.Target
	}
	if in.Title != nil {
		v.Title = heading(clean(*in.Title))
	}
	for _, f := range v.Form.Fields {
		if s, ok := in.Values[f.ID]; ok {
			if f.Kind != form.Checkboxes && f.Kind != form.Dropdown {
				s = clean(s)
			}
			if v.Values == nil {
				v.Values = make(map[string]string)
			}
			v.Values[f.ID] = s
		}
	}
	if in.Labels != nil {
		v.Labels = in.Labels
	}
	v.Sheet++
	return masked, nil
}

// Pick 勾选或取消一张图。
func (d *Desk) Pick(ctx context.Context, id, name string, on bool, sheet int) error {
	_, err := d.Edit(ctx, id, func(v *Draft) error {
		if err := v.checkReview(sheet); err != nil {
			return err
		}
		i := slices.IndexFunc(v.Media, func(m Media) bool { return m.Name == name })
		if i < 0 {
			return ErrGone
		}
		v.Media[i].Pick = on
		v.Sheet++
		return nil
	})
	return err
}

// Publicize 表示管理员看过了，不是安全问题。
func (d *Desk) Publicize(ctx context.Context, id string, sheet int) error {
	if _, err := d.Edit(ctx, id, func(v *Draft) error {
		if err := v.checkReview(sheet); err != nil {
			return err
		}
		v.Private = false
		v.Sheet++
		return nil
	}); err != nil {
		return err
	}
	return d.show(ctx, id)
}

// Drop 放弃一份草稿。
func (d *Desk) Drop(ctx context.Context, id string) error {
	v, err := d.Edit(ctx, id, func(v *Draft) error { v.State = Dropped; v.forget(); return nil })
	if err != nil {
		return err
	}
	if v.Card != "" {
		err = d.show(ctx, id)
	}
	d.discard(ctx, v)
	return err
}

// Submit 检查草稿，然后在后台上传图片并提交。能返回的错误都是还没有开始提交。
func (d *Desk) Submit(ctx context.Context, id string, sheet int, in Fields) error {
	if d.GitHub.Token == "" {
		return ErrToken
	}
	unlock, ok := d.lock(id)
	if !ok {
		return ErrBusy
	}
	var snap Draft
	missing := false
	err := drafts.Update(ctx, d.host, id, func(v *Draft) error {
		switch v.State {
		case "":
			return ErrGone
		case Posting:
			if err := v.checkSheet(sheet); err != nil {
				return err
			}
		case Open:
			if err := v.checkReview(sheet); err != nil {
				return err
			}
			if v.Private {
				return ErrPrivate
			}
			if len(v.Silent()) > 0 {
				return ErrConsent
			}
			if _, err := v.apply(in); err != nil {
				return err
			}
			missing = v.Target == 0 && (len(v.Missing()) > 0 || strings.TrimSpace(v.Title) == "")
		default:
			return ErrClosed
		}
		v.Note, v.Updated = "", d.Now()
		snap = *v
		return nil
	})
	if err != nil || missing {
		unlock()
		if err != nil {
			return err
		}
		return ErrMissing
	}
	d.later(ctx, id, func(ctx context.Context) error {
		defer unlock()
		err := d.submit(ctx, snap)
		if err == nil || errors.Is(err, ErrStale) || errors.Is(err, ErrVisibility) {
			return nil
		}
		// 确定还没写入或已被拒绝，才允许编辑。否则先核对是否已提交。
		store, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		return errors.Join(err, drafts.Update(store, d.host, id, func(v *Draft) error {
			if v.Sheet != snap.Sheet || v.State != Open && v.State != Posting {
				return nil
			}
			v.Note = "没有提交成功：" + err.Error()
			var e early
			if errors.As(err, &e) {
				v.State = Open
			}
			v.Sheet++
			return nil
		}))
	})
	return nil
}

// early 是还没有开始写 issue 就出的错。
type early struct{ error }

func (e early) Unwrap() error { return e.error }

func (d *Desk) update(ctx context.Context, id string, change func(*Draft)) error {
	return drafts.Update(ctx, d.host, id, func(v *Draft) error {
		if v.State == "" {
			return ErrGone
		}
		change(v)
		return nil
	})
}

func (d *Desk) submit(ctx context.Context, v Draft) error {
	if v.State == Posting {
		repo, err := d.GitHub.Repo(ctx, v.Repo)
		if err != nil {
			return err
		}
		if !v.sameRepo(repo) {
			return ErrBinding
		}
		done, err := d.landed(ctx, v)
		if err != nil {
			return err
		}
		if done.Number > 0 {
			return d.finish(ctx, v, done.Number, done.URL)
		}
	}
	if err := v.preflightBody(); err != nil {
		return early{err}
	}
	for _, m := range v.Media {
		if !m.Pick || m.URL != "" {
			continue
		}
		if slices.ContainsFunc(v.Uploads, func(u Upload) bool { return u.Name == m.Name }) {
			return early{fmt.Errorf("附件 %s 上次上传结果不明；为避免重复，请取消勾选再提交", m.Name)}
		}
		f, err := os.Open(filepath.Join(d.folder(v.ID), m.Name))
		if err == nil {
			var stat os.FileInfo
			stat, err = f.Stat()
			_ = f.Close()
			if err == nil && (!stat.Mode().IsRegular() || stat.Size() == 0 || stat.Size() != int64(m.Size)) {
				err = ErrMissing
			}
		}
		if err != nil {
			return early{fmt.Errorf("附件 %s 已缺失或改动，请取消勾选再提交", m.Name)}
		}
	}
	if v.Target > 0 {
		if _, err := d.GitHub.Get(ctx, v.Repo, v.Target); err != nil {
			return early{err}
		}
	}
	var labels []string
	if v.Target == 0 && len(v.Labels) > 0 {
		current, err := d.GitHub.Labels(ctx, v.Repo)
		if err != nil {
			return early{err}
		}
		for _, l := range v.Labels {
			if slices.Contains(current, l) {
				labels = append(labels, l)
			}
		}
	}
	// 文件和目标已预检。最后核对仓库和群绑定，并用同一个版本冻结提交内容。
	repo, err := d.destination(ctx, v)
	if err != nil {
		return early{err}
	}
	if !repo.Permissions.Push && slices.ContainsFunc(v.Media, func(m Media) bool { return m.Pick && m.URL == "" }) {
		return early{errors.New("令牌不能往这个仓库传附件，需要写入权限")}
	}
	if err := drafts.Update(ctx, d.host, v.ID, func(x *Draft) error {
		if x.Sheet != v.Sheet || x.State != v.State {
			return ErrStale
		}
		x.State = Posting
		return nil
	}); err != nil {
		return early{err}
	}
	uploaded := false
	for i, m := range v.Media {
		if !m.Pick || m.URL != "" {
			continue
		}
		if uploaded {
			if _, err := d.destination(ctx, v); err != nil {
				return early{err}
			}
		}
		raw, err := os.ReadFile(filepath.Join(d.folder(v.ID), m.Name))
		if err != nil {
			return early{fmt.Errorf("附件 %s 已缺失，请取消勾选再提交", m.Name)}
		}
		if err := d.update(ctx, v.ID, func(x *Draft) {
			x.Uploads = append(x.Uploads, Upload{Name: m.Name})
		}); err != nil {
			return early{err}
		}
		address, err := d.GitHub.Upload(ctx, repo.ID, "attachment-"+m.Name, m.MIME, raw)
		// 远端可能已经收下，即使客户端超时也要保存上传状态。
		if err == nil || gh.Refused(err) {
			store, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			storeErr := d.update(store, v.ID, func(x *Draft) {
				at := slices.IndexFunc(x.Uploads, func(u Upload) bool { return u.Name == m.Name })
				if err != nil {
					x.Uploads = slices.Delete(x.Uploads, at, at+1)
				} else {
					x.Uploads[at].URL = address
					x.Media[i].URL = address
				}
			})
			cancel()
			if storeErr != nil {
				return early{errors.Join(err, storeErr)}
			}
		}
		if err != nil {
			slog.Warn("附件上传失败", "draft", v.ID, "name", m.Name, "error", err)
			return early{fmt.Errorf("附件 %s 上传失败：%w", m.Name, err)}
		}
		v.Media[i].URL, uploaded = address, true
	}
	body := v.Body()
	if utf8.RuneCountInString(body) > maxBody {
		return early{ErrLong}
	}
	if uploaded {
		// 上传可能耗时很久，写 Issue 前再核对可见性及绑定。
		if _, err := d.destination(ctx, v); err != nil {
			return early{err}
		}
	}
	if v.Target > 0 {
		address, err := d.GitHub.Comment(ctx, v.Repo, v.Target, body)
		if err != nil {
			return postError(err)
		}
		return d.finish(ctx, v, v.Target, address)
	}
	out, err := d.GitHub.Create(ctx, v.Repo, gh.NewIssue{Title: v.Title, Body: body, Labels: labels, Assignees: v.Form.Assignees, Type: v.Form.Type})
	if err != nil {
		return postError(err)
	}
	d.mu.Lock()
	delete(d.repos, v.Repo) // 下次查重要看得到它
	d.mu.Unlock()
	return d.finish(ctx, v, out.Number, out.URL)
}

func postError(err error) error {
	if gh.Refused(err) {
		return early{err}
	}
	return err
}

func (d *Desk) destination(ctx context.Context, v Draft) (gh.Repo, error) {
	repo, err := d.GitHub.Repo(ctx, v.Repo)
	if err != nil {
		return repo, err
	}
	set, err := d.Settings(ctx)
	if err != nil {
		return repo, err
	}
	if !v.sameRepo(repo) || !slices.Contains(set.Repos, v.Repo) || !slices.Contains(set.Rooms[Key(v.Room)], v.Repo) {
		return repo, ErrBinding
	}
	require := !repo.Private && (v.MadePrivate || !set.Quiet || v.RequirePublic)
	if repo.Private != v.RepoPrivate || require != v.RequirePublic {
		err := drafts.Update(ctx, d.host, v.ID, func(x *Draft) error {
			if x.Sheet != v.Sheet || x.State != Open && x.State != Posting {
				return ErrStale
			}
			x.RepoPrivate, x.RequirePublic = repo.Private, require
			x.MadePrivate = x.MadePrivate || repo.Private
			x.State, x.Note, x.Target = Open, ErrVisibility.Error(), 0
			x.Sheet++
			x.Material++
			for i := range x.Media {
				x.Media[i].Pick = false
			}
			return nil
		})
		if err != nil {
			return repo, err
		}
		return repo, errors.Join(ErrVisibility, d.show(ctx, v.ID))
	}
	if repo.Archived || !repo.HasIssues {
		return repo, errors.New("仓库已归档或未开启 Issues")
	}
	return repo, nil
}

func (v *Draft) sameRepo(repo gh.Repo) bool {
	return repo.ID == v.RepoID && strings.EqualFold(repo.Name, v.Repo)
}

func (v *Draft) preflightBody() error {
	length := utf8.RuneCountInString(v.Body())
	for _, m := range v.Media {
		if m.Pick && m.URL == "" {
			// 上传后才有 URL；给链接及 Markdown 留余量，避免卡在正文上限附近。
			length += 2048 + 32
		}
	}
	if length > maxBody {
		return ErrLong
	}
	return nil
}

func (v *Draft) uploadNotice() string {
	if len(v.Uploads) == 0 {
		return ""
	}
	return "。此前的远端附件可能已经上传，插件不能撤回；详情见后台草稿"
}

// forget 去掉已经用不上的原话，只留下标题和有关的人。
func (v *Draft) forget() {
	if v.RepoID == 0 {
		for _, m := range v.Media {
			if m.URL != "" {
				v.Uploads = append(v.Uploads, Upload{Name: m.Name, URL: m.URL})
			}
		}
	}
	v.Lines, v.Files, v.Media, v.Values, v.Similar, v.ModelSources = nil, nil, nil, nil, nil, nil
}

// Mark 开头的注释说明 issue 是这里提交的。
const Mark = "<!-- mofubot-issue: "

func mark(id string) string { return Mark + id + " -->" }

// landed 找上次提交有没有写进去。
func (d *Desk) landed(ctx context.Context, v Draft) (gh.Issue, error) {
	var list []gh.Issue
	var more bool
	var err error
	after := v.Created.Add(-time.Hour) // 两边的时钟可能差一点
	if v.Target > 0 {
		list, err = d.GitHub.Comments(ctx, v.Repo, v.Target, after)
	} else {
		list, more, err = d.GitHub.Newest(ctx, v.Repo, after)
	}
	if err != nil {
		return gh.Issue{}, err
	}
	for _, one := range list {
		if strings.Contains(one.Body, mark(v.ID)) {
			if v.Target > 0 {
				one.Number = v.Target
			}
			return one, nil
		}
	}
	if more {
		return gh.Issue{}, errors.New("后来新建的 issue 太多，没法核对有没有提交过，请到 GitHub 上看一眼")
	}
	return gh.Issue{}, nil
}

// Body 写出要发到 GitHub 的正文。
func (v *Draft) Body() string {
	media, foot := "Screenshots and videos", "Collected from a group chat with MofuBot. Names are removed."
	if chinese(v.Form) {
		media, foot = "截图和视频", "由 MofuBot 从群聊反馈整理，已隐去姓名。"
	}
	var b strings.Builder
	if v.Target > 0 {
		// 追加到别的 issue 时，没填的栏目不写。
		sheet := v.Form
		sheet.Fields = slices.DeleteFunc(slices.Clone(sheet.Fields), func(f form.Field) bool {
			return f.Kind == form.Checkboxes || strings.TrimSpace(v.Values[f.ID]) == ""
		})
		b.WriteString(Calm(sheet.Body(v.Values)))
	} else {
		b.WriteString(Calm(v.Form.Body(v.Values)))
	}
	first := true
	for _, m := range v.Media {
		if !m.Pick || m.URL == "" {
			continue
		}
		if first {
			b.WriteString("\n\n### " + media)
			first = false
		}
		if m.Video {
			b.WriteString("\n\n" + m.URL) // 单独一段的网址会显示成播放器
		} else {
			b.WriteString("\n\n![](" + m.URL + ")")
		}
	}
	b.WriteString("\n\n---\n" + foot + "\n" + mark(v.ID))
	return strings.TrimSpace(b.String())
}

var ping = regexp.MustCompile("(?s)```+.*?(?:\n```+|$)|`[^`\n]*`|(^|[^\\w@/`])@([A-Za-z0-9])")

// Calm 让正文里的 @ 不会提醒 GitHub 上同名的人，显示出来不变。代码里的本来就不会提醒。
func Calm(s string) string {
	return ping.ReplaceAllStringFunc(s, func(m string) string {
		if strings.HasPrefix(m, "`") {
			return m
		}
		return strings.Replace(m, "@", "@<!-- -->", 1)
	})
}

func chinese(t form.Template) bool {
	return strings.ContainsFunc(t.Name+t.Fields[0].Label, func(r rune) bool { return unicode.Is(unicode.Han, r) })
}

// finish 记下结果，告诉群里，然后删掉图片。
func (d *Desk) finish(ctx context.Context, v Draft, n int, address string) error {
	if err := d.update(ctx, v.ID, func(x *Draft) {
		x.State, x.Number, x.URL, x.Note, x.Updated = Posted, n, address, "", d.Now()
		x.forget()
	}); err != nil {
		return err
	}
	v.State, v.Number, v.URL = Posted, n, address
	edited := v.Card != "" && d.editCard(ctx, &v)
	text := fmt.Sprintf("已经提交到 GitHub：#%d\n%s", n, address)
	if v.Target > 0 {
		text = fmt.Sprintf("和 #%d 是同一个问题，已经补充到那里：\n%s", n, address)
	}
	if len(v.People) > v.Reporter {
		text = v.People[v.Reporter].mention() + " " + text
	}
	if sent := d.post(ctx, &v, text, nil); (edited || sent != "") && v.Target == 0 {
		if err := d.update(ctx, v.ID, func(x *Draft) { x.Receipt = true }); err != nil {
			slog.Warn("没有记下群里的提交回执", "draft", v.ID, "error", err)
		}
	}
	d.discard(ctx, v)
	return nil
}

// sweep 删掉没有用到的图片。
func (d *Desk) sweep(id string, stay map[string]bool) {
	files, _ := os.ReadDir(d.folder(id))
	for _, f := range files {
		name := strings.TrimSuffix(strings.TrimSuffix(f.Name(), ".view"), ".thumb")
		if !stay[name] {
			_ = os.Remove(filepath.Join(d.folder(id), f.Name()))
		}
	}
}

// Rooms 列出机器人在的群和私聊。
func (d *Desk) Rooms(ctx context.Context) ([]plugin.ChatRoom, error) {
	return d.host.ChatRooms(ctx, plugin.ChatRoomsParams{})
}
