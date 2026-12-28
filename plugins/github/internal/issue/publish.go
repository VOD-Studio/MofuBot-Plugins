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

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/form"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
)

// 提交之前要先解决的事。
var (
	ErrToken   = errors.New("还没有填 GitHub 令牌")
	ErrMissing = errors.New("还有必填的栏目没填")
	ErrPrivate = errors.New("这像是安全问题，不能直接公开")
	ErrConsent = errors.New("还有人没有同意公开自己说的话")
	ErrBusy    = errors.New("正在处理，稍等一下")
	ErrLong    = errors.New("正文太长，GitHub 最多收 65536 个字符")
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
func (d *Desk) Save(ctx context.Context, id string, in Fields) (masked bool, err error) {
	_, err = d.Edit(ctx, id, func(v *Draft) error {
		masked = false
		clean := func(s string) string {
			s = strings.TrimSpace(s)
			out := v.mask(s)
			masked = masked || out != s
			return out
		}
		if in.Title != nil {
			v.Title = heading(clean(*in.Title))
		}
		if v.Values == nil {
			v.Values = map[string]string{}
		}
		for _, f := range v.Form.Fields {
			if s, ok := in.Values[f.ID]; ok {
				if f.Kind != form.Checkboxes && f.Kind != form.Dropdown {
					s = clean(s)
				}
				v.Values[f.ID] = s
			}
		}
		if in.Labels != nil {
			v.Labels = in.Labels
		}
		if in.Target != nil {
			v.Target = *in.Target
		}
		v.Sheet++
		return nil
	})
	return masked, err
}

// Pick 勾选或取消一张图。
func (d *Desk) Pick(ctx context.Context, id, name string, on bool) error {
	_, err := d.Edit(ctx, id, func(v *Draft) error {
		i := slices.IndexFunc(v.Media, func(m Media) bool { return m.Name == name })
		if i < 0 {
			return ErrGone
		}
		v.Media[i].Pick = on
		return nil
	})
	return err
}

// Publicize 表示管理员看过了，不是安全问题。
func (d *Desk) Publicize(ctx context.Context, id string) error {
	if _, err := d.Edit(ctx, id, func(v *Draft) error { v.Private = false; return nil }); err != nil {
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
func (d *Desk) Submit(ctx context.Context, id string) error {
	if d.GitHub.Token == "" {
		return ErrToken
	}
	unlock, ok := d.lock(id)
	if !ok {
		return ErrBusy
	}
	again := false
	err := drafts.Update(ctx, d.host, id, func(v *Draft) error {
		switch {
		case v.State == "":
			return ErrGone
		case v.State != Open && v.State != Posting:
			return ErrClosed
		case v.Private:
			return ErrPrivate
		case len(v.Silent()) > 0:
			return ErrConsent
		case v.Target == 0 && (len(v.Missing()) > 0 || strings.TrimSpace(v.Title) == ""):
			return ErrMissing
		}
		again = v.State == Posting
		v.State, v.Updated, v.Note = Posting, d.Now(), ""
		return nil
	})
	if err != nil {
		unlock()
		return err
	}
	d.later(ctx, id, func(ctx context.Context) error {
		defer unlock()
		err := d.submit(ctx, id, again)
		if err == nil {
			return nil
		}
		// 被拒绝时确定没有写进去，可以改了再提。没有回音时不知道写没写，下次提交先核对。
		return errors.Join(err, d.update(ctx, id, func(v *Draft) {
			v.Note = "没有提交成功：" + err.Error()
			var e early
			if gh.Refused(err) || errors.As(err, &e) {
				v.State = Open
			}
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

func (d *Desk) submit(ctx context.Context, id string, again bool) error {
	before := func(err error) error { return early{err} }
	v, err := d.Get(ctx, id)
	if err != nil {
		return err
	}
	info, err := d.Repo(ctx, v.Repo, false)
	if err != nil && !again {
		return before(err)
	} else if err != nil {
		return err
	}
	if again {
		done, err := d.landed(ctx, v)
		if err != nil {
			return err
		}
		if done.Number > 0 {
			return d.finish(ctx, v, done.Number, done.URL)
		}
	}
	for i, m := range v.Media {
		if !m.Pick || m.URL != "" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(d.folder(id), m.Name))
		if err != nil {
			return before(errors.New("图片不见了，请取消勾选再提交"))
		}
		address, err := d.GitHub.Upload(ctx, info.ID, "attachment-"+m.Name, m.MIME, raw)
		if err != nil {
			slog.Warn("图片没有传上去", "draft", id, "name", m.Name, "error", err)
			if errors.Is(err, gh.ErrAccess) {
				err = errors.New("令牌不能往这个仓库传图片，需要写入权限")
			}
			return before(fmt.Errorf("第 %d 个附件没有传上去：%w", i+1, err))
		}
		v.Media[i].URL = address
		// 传上去就删不掉，记住网址，重试时不再传一遍。
		if err := d.update(ctx, id, func(x *Draft) {
			if i < len(x.Media) {
				x.Media[i].URL = address
			}
		}); err != nil {
			return before(err)
		}
	}
	body := v.Body()
	if len([]rune(body)) > maxBody {
		return before(ErrLong)
	}
	if v.Target > 0 {
		if _, err := d.GitHub.Get(ctx, v.Repo, v.Target); err != nil {
			return before(err)
		}
		address, err := d.GitHub.Comment(ctx, v.Repo, v.Target, body)
		if err != nil {
			return err
		}
		return d.finish(ctx, v, v.Target, address)
	}
	// 仓库里没有的标签会让 GitHub 新建一个，不要。
	labels := slices.DeleteFunc(slices.Clone(v.Labels), func(l string) bool { return !slices.Contains(info.Labels, l) })
	out, err := d.GitHub.Create(ctx, v.Repo, gh.NewIssue{Title: v.Title, Body: body, Labels: labels, Assignees: v.Form.Assignees, Type: v.Form.Type})
	if err != nil {
		return err
	}
	d.mu.Lock()
	delete(d.repos, v.Repo) // 下次查重要看得到它
	d.mu.Unlock()
	return d.finish(ctx, v, out.Number, out.URL)
}

// forget 去掉已经用不上的原话，只留下标题和有关的人。
func (v *Draft) forget() { v.Lines, v.Files, v.Media, v.Values, v.Similar = nil, nil, nil, nil, nil }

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
