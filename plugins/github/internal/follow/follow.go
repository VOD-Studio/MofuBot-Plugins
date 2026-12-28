// Package follow 让群友在群里查看和处理 issue，并在自己反馈的问题有进展时收到消息。
package follow

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/redact"
)

const (
	pageSize = 5
	// keepCard 是群里的卡片多久以后不再接受操作。
	keepCard = 7 * 24 * time.Hour
)

// Follow 处理 /issues 和它发出的卡片。
type Follow struct {
	Desk *issue.Desk

	host *plugin.Host
	work sync.WaitGroup
	poll sync.Mutex
	mu   sync.Mutex
	me   string
	// arranged 表示已经登记过定时任务。
	arranged bool
	// busy 是正在执行的卡片，连点两下只算一次。
	busy map[string]bool
}

// Init 在插件启动时调用。
func (f *Follow) Init(h *plugin.Host) { f.host, f.busy = h, map[string]bool{} }

// Wait 等后台的事做完，测试用。
func (f *Follow) Wait() { f.work.Wait() }

// 卡片在等什么。
const (
	viewing    = ""
	commenting = "comment"
)

// view 是群里的一张卡片，记着它说的是哪个 issue。
type view struct {
	Repo   string `json:"repo"`
	Number int    `json:"number,omitempty"`
	// Query 和 State 是列表的条件，Page 从 1 开始。
	Query string `json:"query,omitempty"`
	State string `json:"state,omitempty"`
	Page  int    `json:"page,omitempty"`
	// Mode 是 commenting 时，Text 是等着确认的评论，By 是写它的人。
	Mode string `json:"mode,omitempty"`
	Text string `json:"text,omitempty"`
	By   string `json:"by,omitempty"`
	// Mark 写进评论里，Tried 是开始发表的时间。没有回音时再点，先按这两样找有没有发出去。
	Mark  string    `json:"mark,omitempty"`
	Tried time.Time `json:"tried,omitzero"`
	At    time.Time `json:"at"`
	// Card 是消息编号，Room 是哪个群。按钮要对得上才算。
	Card string         `json:"card,omitempty"`
	Room plugin.RoomRef `json:"room"`
}

var (
	views = plugin.Collection[view]{Name: "views", Scope: plugin.PerPlugin}
	// cards 从群里的消息找到 views 里的键。
	cards = plugin.Collection[string]{Name: "view-cards", Scope: plugin.PerPlugin}
	ref   = regexp.MustCompile(`^#?(\d{1,9})$`)
)

// Usage 是 /issues 的用法。
const Usage = "查看 GitHub issue：\n" +
	"· /issues 最近开放的\n· /issues 关键词 按标题找\n· /issues 12 看 #12\n" +
	"看 #12 时，群管理员可以回复那条消息来评论，也可以关闭或重新打开。"

func say(text string) (plugin.Result, error) { return plugin.Result{Text: text}, nil }

// Command 处理 /issues。结果带按钮，所以自己发到群里。
func (f *Follow) Command(ctx context.Context, args string, s plugin.Scope) (plugin.Result, error) {
	m := s.Message
	if m == nil || !s.Room || s.Direct {
		return say("请在群里用 /issues。")
	}
	set, err := f.Desk.Settings(ctx)
	if err != nil {
		return plugin.Result{}, err
	}
	repos := set.Rooms[issue.Key(m.Room)]
	if len(repos) == 0 {
		return say("这个群还没有选仓库，请管理员在 MofuBot 后台的 GitHub 里选好再用。")
	}
	args = strings.TrimSpace(args)
	if strings.EqualFold(args, "help") || args == "?" {
		return say(Usage)
	}
	v := view{Room: m.Room, Page: 1, State: "open", At: f.Desk.Now()}
	v.Repo, args = issue.Choice(repos, args)
	if n := ref.FindStringSubmatch(args); n != nil {
		v.Number, _ = strconv.Atoi(n[1])
	} else {
		v.Query = issue.Clip(args, 60)
	}
	if err := f.send(ctx, v, m.ID, set); err != nil {
		slog.Warn("没有查到 issue", "repo", v.Repo, "error", err)
		return say("没有查到：" + reason(err))
	}
	return plugin.Result{}, nil
}

// reason 是能在群里说的原因。
// headline 是给群里和模型看的标题，别人写的也遮一遍。
func headline(i gh.Issue, n int) string { return issue.Clip(redact.Text(i.Title), n) }

func reason(err error) string {
	for _, e := range []error{gh.ErrToken, gh.ErrLimit, gh.ErrOffline} {
		if errors.Is(err, e) {
			return e.Error()
		}
	}
	if errors.Is(err, gh.ErrAccess) {
		return "没有这个 issue，或者看不到"
	}
	return "GitHub 没有给出结果"
}

func (f *Follow) send(ctx context.Context, v view, to string, set issue.Settings) error {
	id := strings.ToLower(rand.Text()[:10])
	text, buttons, err := f.render(ctx, id, v, set)
	if err != nil {
		return err
	}
	sent, err := f.host.ChatSend(ctx, plugin.ChatSendParams{Room: v.Room, ReplyTo: to, Text: text, Buttons: buttons})
	if err != nil {
		return err
	}
	v.Card = sent.MessageID
	if err := views.Put(ctx, f.host, id, v); err != nil {
		return err
	}
	return cards.Put(ctx, f.host, cardKey(v.Room, v.Card), id)
}

func cardKey(r plugin.RoomRef, message string) string { return issue.Key(r) + "|" + message }

// update 换掉卡片的内容。
func (f *Follow) update(ctx context.Context, id string, v view, set issue.Settings) error {
	text, buttons, err := f.render(ctx, id, v, set)
	if err != nil {
		return err
	}
	if err := views.Put(ctx, f.host, id, v); err != nil {
		return err
	}
	return f.host.ChatEdit(ctx, plugin.ChatEditParams{Room: v.Room, MessageID: v.Card, Text: text, Buttons: buttons})
}

func (f *Follow) render(ctx context.Context, id string, v view, set issue.Settings) (string, [][]plugin.ChatButton, error) {
	if v.Number > 0 {
		return f.one(ctx, id, v, set)
	}
	return f.list(ctx, id, v)
}

func (f *Follow) list(ctx context.Context, id string, v view) (string, [][]plugin.ChatButton, error) {
	var found []gh.Issue
	more := false
	if v.Query == "" {
		// PR 也混在里面，多取一些再分页。
		all, _, err := f.Desk.GitHub.Listed(ctx, v.Repo, "open", 1, 100)
		if err != nil {
			return "", nil, err
		}
		found = all
	} else {
		all, err := f.Desk.Find(ctx, v.Repo, v.Query)
		if err != nil {
			return "", nil, err
		}
		found = all
	}
	from := min((v.Page-1)*pageSize, len(found))
	to := min(from+pageSize, len(found))
	more = to < len(found)
	var b strings.Builder
	if v.Query == "" {
		b.WriteString(v.Repo + " 开放中的 issue")
	} else {
		fmt.Fprintf(&b, "%s 里和「%s」有关的 issue", v.Repo, v.Query)
	}
	if len(found) == 0 {
		return b.String() + "：没有找到。", nil, nil
	}
	b.WriteString("：\n")
	var row []plugin.ChatButton
	for _, i := range found[from:to] {
		fmt.Fprintf(&b, "\n#%d %s", i.Number, headline(i, 80))
		if v.Query != "" {
			b.WriteString("（" + state(i) + "）")
		}
		row = append(row, plugin.ChatButton{Text: "#" + strconv.Itoa(i.Number), Data: "see:" + id + ":" + strconv.Itoa(i.Number)})
	}
	b.WriteString("\n\n点编号看详情。")
	buttons := [][]plugin.ChatButton{row}
	var move []plugin.ChatButton
	if v.Page > 1 {
		move = append(move, plugin.ChatButton{Text: "上一页", Data: "page:" + id + ":" + strconv.Itoa(v.Page-1)})
	}
	if more {
		move = append(move, plugin.ChatButton{Text: "下一页", Data: "page:" + id + ":" + strconv.Itoa(v.Page+1)})
	}
	if len(move) > 0 {
		buttons = append(buttons, move)
	}
	return b.String(), buttons, nil
}

func state(i gh.Issue) string {
	switch {
	case i.State == "open":
		return "开放中"
	case i.Reason == "not_planned":
		return "已关闭，不处理"
	case i.Reason == "duplicate":
		return "已关闭，重复"
	}
	return "已解决"
}

var (
	hidden  = regexp.MustCompile(`(?s)<!--.*?-->`)
	picture = regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)|(?m)^https://github\.com/user-attachments/\S+$`)
	blank   = regexp.MustCompile(`\n{3,}`)
)

// plain 把 Markdown 正文写成适合群里看的几行，别人写的内容也遮一遍。
func plain(s string, n int) string {
	s = hidden.ReplaceAllString(strings.ReplaceAll(s, "\r\n", "\n"), "")
	s = picture.ReplaceAllString(s, "［图片］")
	s = strings.ReplaceAll(strings.ReplaceAll(s, "_No response_", "没有填"), "### ", "")
	return issue.Clip(redact.Text(strings.TrimSpace(blank.ReplaceAllString(s, "\n\n"))), n)
}

func (f *Follow) one(ctx context.Context, id string, v view, set issue.Settings) (string, [][]plugin.ChatButton, error) {
	i, err := f.Desk.GitHub.Get(ctx, v.Repo, v.Number)
	if err != nil {
		return "", nil, err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "#%d %s\n%s", i.Number, headline(i, 256), state(i))
	var labels []string
	for _, l := range i.Labels {
		labels = append(labels, l.Name)
	}
	if len(labels) > 0 {
		b.WriteString(" · " + strings.Join(labels, "、"))
	}
	fmt.Fprintf(&b, " · %d 条评论", i.Comments)
	if v.Mode == commenting {
		return b.String() + "\n\n要用机器人的账号公开发表这条评论吗？\n\n" + v.Text, [][]plugin.ChatButton{{
			{Text: "发表", Data: "post:" + id}, {Text: "算了", Data: "back:" + id},
		}}, nil
	}
	if text := plain(i.Body, 600); text != "" {
		b.WriteString("\n\n" + text)
	}
	if i.Comments > 0 {
		// 只要最后一条。
		if list, err := f.Desk.GitHub.Comments(ctx, v.Repo, v.Number, i.Updated.Add(-30*24*time.Hour)); err == nil && len(list) > 0 {
			last := list[len(list)-1]
			fmt.Fprintf(&b, "\n\n最近一条评论，%s：%s", last.User.Login, plain(last.Body, 300))
		}
	}
	rows := [][]plugin.ChatButton{{{Text: "在 GitHub 上看", URL: i.URL}}}
	if !set.Locked && f.Desk.GitHub.Token != "" {
		b.WriteString("\n\n群管理员回复这条消息就能评论。")
		if i.State == "open" {
			rows = append(rows, []plugin.ChatButton{{Text: "已解决，关闭", Data: "done:" + id}, {Text: "不处理，关闭", Data: "wont:" + id}})
		} else {
			rows = append(rows, []plugin.ChatButton{{Text: "重新打开", Data: "open:" + id}})
		}
	}
	if v.Page > 0 && v.Card != "" {
		rows = append(rows, []plugin.ChatButton{{Text: "回到列表", Data: "list:" + id}})
	}
	return b.String(), rows, nil
}

// Message 接住群管理员对一个 issue 的回复，先让他看一眼再发表。
func (f *Follow) Message(ctx context.Context, p plugin.MessageParams) (plugin.MessageResult, error) {
	m := p.Message
	text := strings.TrimSpace(m.Text)
	if m.ReplyTo == "" || m.Edited || m.Direct || m.Sender.Self || m.Sender.Automated || !m.Sender.Manage || text == "" || strings.HasPrefix(text, "/") {
		return plugin.MessageResult{}, nil
	}
	id, ok, err := cards.Get(ctx, f.host, cardKey(m.Room, m.ReplyTo))
	if err != nil || !ok {
		return plugin.MessageResult{}, err
	}
	v, ok, err := views.Get(ctx, f.host, id)
	if err != nil || !ok || v.Number == 0 || f.stale(v) {
		return plugin.MessageResult{}, err
	}
	set, err := f.Desk.Settings(ctx)
	if err != nil || !allowed(set, v) {
		return plugin.MessageResult{}, err
	}
	v.Mode, v.By, v.Text = commenting, m.Sender.ID, redact.Text(issue.Clip(text, 3000))
	v.Mark, v.Tried = strings.ToLower(rand.Text()), time.Time{}
	f.later(ctx, func(ctx context.Context) error { return f.update(ctx, id, v, set) })
	return plugin.MessageResult{Handled: true}, nil
}

func (f *Follow) stale(v view) bool { return f.Desk.Now().Sub(v.At) > keepCard }

// shared 表示这个群现在还用着这个仓库，不用了的不能再从旧卡片里看。
func shared(set issue.Settings, v view) bool {
	return slices.Contains(set.Rooms[issue.Key(v.Room)], v.Repo)
}

// allowed 表示这个群现在还能处理这个仓库的 issue。
func allowed(set issue.Settings, v view) bool { return !set.Locked && shared(set, v) }

func (f *Follow) later(ctx context.Context, run func(ctx context.Context) error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	f.work.Go(func() {
		defer cancel()
		if err := run(ctx); err != nil {
			slog.Error("处理 issue 卡片失败", "error", err)
		}
	})
}

// Press 处理卡片上的按钮，不是这里的按钮时 ok 为假。
func (f *Follow) Press(ctx context.Context, p plugin.PressParams) (out plugin.PressResult, ok bool, err error) {
	what, rest, _ := strings.Cut(p.Data, ":")
	if what == "mute" {
		out, err = f.mute(ctx, rest, p.Person)
		return out, true, err
	}
	if !slices.Contains([]string{"see", "page", "list", "done", "wont", "open", "post", "back"}, what) {
		return out, false, nil
	}
	id, value, _ := strings.Cut(rest, ":")
	v, found, err := views.Get(ctx, f.host, id)
	if err != nil {
		return out, true, err
	}
	if !found || v.Room != p.Room || v.Card != p.MessageID || f.stale(v) {
		return plugin.PressResult{Toast: "这条消息太旧了，请重新发 /issues"}, true, nil
	}
	set, err := f.Desk.Settings(ctx)
	if err != nil {
		return out, true, err
	}
	if !shared(set, v) {
		return plugin.PressResult{Toast: "这个群已经不用这个仓库了"}, true, nil
	}
	n, _ := strconv.Atoi(value)
	switch what {
	case "see":
		v.Number, v.Mode = n, viewing
	case "page":
		v.Page = max(n, 1)
	case "list":
		v.Number, v.Mode = 0, viewing
	default:
		if !p.Person.Manage {
			return plugin.PressResult{Toast: "只有群管理员可以操作"}, true, nil
		}
		if !allowed(set, v) {
			return plugin.PressResult{Toast: "这个群不能再操作这个仓库了"}, true, nil
		}
		return f.act(ctx, what, id, v, set, p.Person)
	}
	f.later(ctx, func(ctx context.Context) error { return f.update(ctx, id, v, set) })
	return out, true, nil
}

func (f *Follow) act(ctx context.Context, what, id string, v view, set issue.Settings, who plugin.ChatPerson) (plugin.PressResult, bool, error) {
	f.mu.Lock()
	if f.busy[id] {
		f.mu.Unlock()
		return plugin.PressResult{Toast: "正在处理"}, true, nil
	}
	f.busy[id] = true
	f.mu.Unlock()
	free := func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		delete(f.busy, id)
	}
	toast := "好"
	run := func(context.Context) error { return nil }
	switch what {
	case "back":
	case "post":
		if v.Mode != commenting || v.Text == "" {
			free()
			return plugin.PressResult{Toast: "已经发过了"}, true, nil
		}
		if v.By != who.ID {
			free()
			return plugin.PressResult{Toast: "请写评论的人自己点"}, true, nil
		}
		draft := v
		run = func(ctx context.Context) error { return f.publish(ctx, id, draft) }
	case "done", "wont", "open":
		target, why := "closed", "completed"
		if what == "wont" {
			why = "not_planned"
		}
		if what == "open" {
			target = "open"
		}
		run = func(ctx context.Context) error {
			_, err := f.Desk.GitHub.SetState(ctx, v.Repo, v.Number, target, why)
			return err
		}
	}
	v.clear()
	f.later(ctx, func(ctx context.Context) error {
		defer free()
		if err := run(ctx); err != nil {
			_, _ = f.host.ChatSend(ctx, plugin.ChatSendParams{Room: v.Room, ReplyTo: v.Card, Text: "没有成功：" + failed(err)})
			return err
		}
		return f.update(ctx, id, v, set)
	})
	return plugin.PressResult{Toast: toast}, true, nil
}

func (v *view) clear() { v.Mode, v.Text, v.By, v.Mark, v.Tried = viewing, "", "", "", time.Time{} }

// publish 发表等着确认的评论。写进去却没有回音，或者卡片没更新成时，再点一次也不会发两份。
func (f *Follow) publish(ctx context.Context, id string, v view) error {
	mark := "<!-- mofubot-comment: " + v.Mark + " -->"
	sent := false
	if !v.Tried.IsZero() {
		list, err := f.Desk.GitHub.Comments(ctx, v.Repo, v.Number, v.Tried.Add(-time.Hour)) // 两边的时钟可能差一点
		if err != nil {
			return err
		}
		sent = slices.ContainsFunc(list, func(c gh.Issue) bool { return strings.Contains(c.Body, mark) })
	} else {
		v.Tried = f.Desk.Now()
		if err := views.Put(ctx, f.host, id, v); err != nil {
			return err
		}
	}
	if !sent {
		if _, err := f.Desk.GitHub.Comment(ctx, v.Repo, v.Number, issue.Calm(v.Text)+"\n\n"+mark); err != nil {
			return err
		}
	}
	v.clear()
	return views.Put(ctx, f.host, id, v)
}

func failed(err error) string {
	if errors.Is(err, gh.ErrAccess) {
		return "令牌没有权限"
	}
	return reason(err)
}
