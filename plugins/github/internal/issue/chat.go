package issue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/form"
)

// Usage 是 /issue 的用法。
const Usage = "把群里的反馈整理成 GitHub issue：\n" +
	"· 回复一条消息发 /issue，会带上它前后有关的话、图片和视频\n" +
	"· /issue 30m 整理最近 30 分钟，/issue 14:00-14:30 整理这段时间\n" +
	"· /issue 后面直接写问题也行\n" +
	"整理好以后由管理员确认，才会发到 GitHub。"

func say(text string) (plugin.Result, error) { return plugin.Result{Text: text}, nil }

// Command 处理 /issue。
func (d *Desk) Command(ctx context.Context, args string, s plugin.Scope) (plugin.Result, error) {
	m := s.Message
	if m == nil || !s.Room || s.Direct {
		return say("请在群里用 /issue，回复一条消息就能把它整理成 issue。")
	}
	set, err := d.Settings(ctx)
	if err != nil {
		return plugin.Result{}, err
	}
	repos := set.Rooms[Key(m.Room)]
	if len(repos) == 0 {
		return say("这个群还没有选仓库，请管理员在 MofuBot 后台的 GitHub 里选好再用。")
	}
	if set.Who == Managers && !m.Sender.Manage {
		return say("只有群管理员可以整理 issue。")
	}
	repo, args := Choice(repos, strings.TrimSpace(args))
	from, to, ranged := period(args, d.Now().In(d.zone))
	if m.ReplyTo == "" && !ranged && args == "" && len(m.Attachments) == 0 {
		return say(Usage)
	}
	if text, err := d.crowded(ctx, m); err != nil || text != "" {
		return plugin.Result{Text: text}, err
	}

	v := Draft{ID: d.newID(), State: Working, Repo: repo, Room: m.Room, RoomName: m.RoomName, Created: d.Now(), Updated: d.Now()}
	var list []plugin.ChatMessage
	own := *m // 命令后面写的话也算一条
	own.Text, own.ReplyTo = args, m.ReplyTo
	switch {
	case ranged:
		if list, err = d.host.ChatMessages(ctx, plugin.ChatMessagesParams{Room: m.Room, From: from.Unix(), To: to.Unix(), Limit: 200}); err != nil {
			return plugin.Result{}, err
		}
	case m.ReplyTo != "":
		found, err := d.host.ChatMessages(ctx, plugin.ChatMessagesParams{Room: m.Room, IDs: []string{m.ReplyTo}})
		if err != nil {
			return plugin.Result{}, err
		}
		if len(found) == 0 {
			return say("没有找到你回复的那条消息，可能是太早了。请让他重新发一遍，再回复新的那条。")
		}
		if found[0].Sender.Self || found[0].Sender.Automated {
			return say("请回复群友说的那条，不要回复机器人的。")
		}
		v.Seed = found[0].ID
		if list, err = d.near(ctx, found[0]); err != nil {
			return plugin.Result{}, err
		}
		if args != "" {
			list = append(list, own)
		}
	default:
		v.Seed = m.ID
		if list, err = d.near(ctx, own); err != nil {
			return plugin.Result{}, err
		}
	}
	// 命令本身换成去掉 /issue 的那一条。
	list = slices.DeleteFunc(list, func(x plugin.ChatMessage) bool { return x.ID == m.ID && x.Text != own.Text })
	if v.Seed == "" || v.Seed == m.ID || args == "" {
		list = tidy(list, v.Seed)
	} else {
		note := list[len(list)-1]
		list = append(tidy(list[:len(list)-1], v.Seed), note)
	}
	if len(list) == 0 {
		return say("这段时间里没有找到群友说的话。")
	}
	v.Starter = v.join(m.Sender)
	v.People[v.Starter].Consent = Agreed // 自己发的命令，自己的话不用再问
	if err := drafts.Put(ctx, d.host, v.ID, v); err != nil {
		return plugin.Result{}, err
	}
	d.later(ctx, v.ID, func(ctx context.Context) error { return d.prepare(ctx, v, list, set) })
	return say(fmt.Sprintf("收到，正在整理成 %s 的 issue。", repo))
}

// Choice 从参数里认出仓库名，群里只有一个仓库或没有写时用第一个。
func Choice(repos []string, args string) (repo, rest string) {
	word, rest, _ := strings.Cut(args, " ")
	for _, r := range repos {
		_, short, _ := strings.Cut(r, "/")
		if len(repos) > 1 && (strings.EqualFold(word, r) || strings.EqualFold(word, short)) {
			return r, strings.TrimSpace(rest)
		}
	}
	return repos[0], args
}

// crowded 在用得太多时返回说明。
func (d *Desk) crowded(ctx context.Context, m *plugin.ChatMessage) (string, error) {
	list, err := d.All(ctx)
	if err != nil {
		return "", err
	}
	mine, open := 0, 0
	for _, v := range list {
		if v.Room != m.Room {
			continue
		}
		if len(v.People) > v.Starter && v.People[v.Starter].ID == m.Sender.ID && d.Now().Sub(v.Created) < time.Hour {
			mine++
		}
		if v.State == Working || v.State == Open {
			open++
		}
	}
	switch {
	case mine >= perPerson && !m.Sender.Manage:
		return fmt.Sprintf("你这一小时已经整理了 %d 份，歇会儿再来。", mine), nil
	case open >= perRoom:
		return fmt.Sprintf("这个群有 %d 份草稿等着确认，请管理员先处理。", open), nil
	}
	return "", nil
}

// prepare 读消息、取附件、写草稿，然后在群里说明进度。
func (d *Desk) prepare(ctx context.Context, v Draft, list []plugin.ChatMessage, set Settings) error {
	info, err := d.Repo(ctx, v.Repo, false)
	if err != nil {
		v.State, v.Note = Dropped, err.Error()
		if err := drafts.Put(ctx, d.host, v.ID, v); err != nil {
			return err
		}
		d.post(ctx, &v, "没有整理成：连不上仓库 "+v.Repo+"。请管理员到后台的 GitHub 里看看设置。", nil)
		return err
	}
	v.take(list)
	d.fetch(ctx, &v, list)
	d.write(ctx, &v, info)
	v.trim(d, set.Quiet || info.Private)
	v.Similar = d.alike(ctx, v.Repo, v.Title, info)
	v.State = Open
	// 期间可能已经被放弃了。
	if _, err := d.Edit(ctx, v.ID, func(x *Draft) error { v.Updated = x.Updated; *x = v; return nil }); err != nil {
		return err
	}
	return d.show(ctx, v.ID)
}

// trim 去掉没有话留下来的人，并决定要问谁。quiet 表示不用问。
func (v *Draft) trim(d *Desk, quiet bool) {
	for i := range v.People {
		if p := &v.People[i]; p.Consent == "" && (quiet || !v.spoke(i)) {
			p.Consent = Agreed
		}
	}
	// 没有选进来的图不留。
	stay := map[string]bool{}
	for _, m := range v.Media {
		stay[m.Name] = true
	}
	d.sweep(v.ID, stay)
}

func (p Party) mention() string { return "<@" + p.ID + ">" }

func (v *Draft) mentions() []plugin.ChatPerson {
	var out []plugin.ChatPerson
	for _, p := range v.People {
		out = append(out, plugin.ChatPerson{ID: p.ID, Name: p.Name, Username: p.Username})
	}
	return out
}

// card 写出群里那条说明进度的消息。
func (v *Draft) card() (string, [][]plugin.ChatButton) {
	if v.State == Dropped {
		return "这份 issue 不提了。", nil
	}
	if v.State == Posted {
		return fmt.Sprintf("已经提交到 GitHub：#%d %s\n%s", v.Number, v.Title, v.URL), nil
	}
	var b strings.Builder
	if v.Private {
		// 不在群里说是什么问题，免得提醒了别人。
		return "收到了。这个问题要先由管理员看过，再决定怎么报告。", [][]plugin.ChatButton{{{Text: "不提了", Data: "drop:" + v.ID}}}
	}
	title := v.Title
	if title == "" {
		title = "还没有标题"
	}
	fmt.Fprintf(&b, "整理好了一份给 %s 的 issue：\n「%s」\n", v.Repo, title)
	who := v.People[v.Reporter]
	if missing := v.asks(); len(missing) > 0 && v.Rounds < maxRounds {
		b.WriteString("\n" + who.mention() + " 还缺这几项，直接回复这条消息就行：\n")
		for _, f := range missing {
			b.WriteString("· " + f.Label)
			if hint := short(f); hint != "" {
				b.WriteString("（" + hint + "）")
			}
			b.WriteByte('\n')
		}
	}
	var row []plugin.ChatButton
	if silent := v.Silent(); len(silent) > 0 {
		b.WriteByte('\n')
		for _, p := range silent {
			b.WriteString(p.mention() + " ")
		}
		b.WriteString("你说的话和发的图会用在里面，issue 是公开的，名字会隐去。可以吗？\n")
		row = append(row, plugin.ChatButton{Text: "可以", Data: "ok:" + v.ID}, plugin.ChatButton{Text: "别用我的", Data: "no:" + v.ID})
	}
	b.WriteString("\n管理员确认以后才会发出去。")
	row = append(row, plugin.ChatButton{Text: "不提了", Data: "drop:" + v.ID})
	return b.String(), [][]plugin.ChatButton{row}
}

const maxRounds = 3

func short(f form.Field) string {
	if len(f.Options) > 0 {
		var names []string
		for _, o := range f.Options {
			names = append(names, o.Label)
		}
		return Clip(strings.Join(names, " / "), 80)
	}
	line, _, _ := strings.Cut(f.Hint, "\n")
	return Clip(line, 60)
}

// post 在群里回复那条消息。发不出去只记日志，草稿在后台仍然能处理。
func (d *Desk) post(ctx context.Context, v *Draft, text string, buttons [][]plugin.ChatButton) string {
	sent, err := d.host.ChatSend(ctx, plugin.ChatSendParams{Room: v.Room, ReplyTo: v.Seed, Text: text, Mentions: v.mentions(), Buttons: buttons})
	if err != nil {
		slog.Warn("没有发到群里", "draft", v.ID, "error", err)
		return ""
	}
	return sent.MessageID
}

// show 发出或更新群里的那条消息。
func (d *Desk) show(ctx context.Context, id string) error {
	v, err := d.Get(ctx, id)
	if err != nil {
		return err
	}
	if v.Card != "" {
		d.editCard(ctx, &v)
		return nil
	}
	text, buttons := v.card()
	card := d.post(ctx, &v, text, buttons)
	if card == "" {
		return nil
	}
	if err := cards.Put(ctx, d.host, cardKey(v.Room, card), id); err != nil {
		return err
	}
	_, err = d.Edit(ctx, id, func(x *Draft) error { x.Card = card; return nil })
	return err
}

func (d *Desk) editCard(ctx context.Context, v *Draft) bool {
	text, buttons := v.card()
	if err := d.host.ChatEdit(ctx, plugin.ChatEditParams{Room: v.Room, MessageID: v.Card, Text: text, Mentions: v.mentions(), Buttons: buttons}); err != nil {
		slog.Warn("没有更新群里的消息", "draft", v.ID, "error", err)
		return false
	}
	return true
}

// Message 接住群友对那条消息的回复，其他消息不管。
func (d *Desk) Message(ctx context.Context, p plugin.MessageParams) (plugin.MessageResult, error) {
	m := p.Message
	if m.ReplyTo == "" || m.Edited || m.Direct || m.Sender.Self || m.Sender.Automated || strings.HasPrefix(strings.TrimSpace(m.Text), "/") {
		return plugin.MessageResult{}, nil
	}
	id, ok, err := cards.Get(ctx, d.host, cardKey(m.Room, m.ReplyTo))
	if err != nil || !ok {
		return plugin.MessageResult{}, err
	}
	v, err := d.Get(ctx, id)
	if err != nil || v.State != Open {
		return plugin.MessageResult{}, nil
	}
	i := v.party(m.Sender.ID)
	if !v.spoke(i) && !(i >= 0 && i == v.Starter) && !m.Sender.Manage || strings.TrimSpace(m.Text) == "" && len(m.Attachments) == 0 {
		return plugin.MessageResult{}, nil
	}
	d.later(ctx, id, func(ctx context.Context) error { return d.supplement(ctx, id, m) })
	return plugin.MessageResult{Handled: true}, nil
}

// supplement 收下补充的话和图。他知道这是给 issue 用的，不用再问愿不愿意。
func (d *Desk) supplement(ctx context.Context, id string, m plugin.ChatMessage) error {
	unlock, err := d.wait(ctx, id)
	if err != nil {
		return err
	}
	defer unlock()
	v, err := d.Get(ctx, id)
	if err != nil || v.State != Open {
		return err
	}
	known, gone := v.party(m.Sender.ID) >= 0, v.refused()
	before := len(v.Media)
	v.take([]plugin.ChatMessage{m})
	d.fetch(ctx, &v, []plugin.ChatMessage{m})
	text := strings.TrimSpace(m.Text)
	if text != "" && len(v.asks()) > 0 {
		d.reply(ctx, &v, text)
	}
	out, err := d.Edit(ctx, id, func(x *Draft) error {
		if !known {
			i := x.join(m.Sender)
			x.People[i].Consent = Agreed
		}
		if no := x.refused(); !slices.Equal(no, gone) {
			// 处理的时候有人不愿意公开了：他的话不能放回来，各栏等重新整理。
			stay := func(by int) bool { return x.People[by].Consent != Refused || slices.Contains(gone, x.People[by].Alias) }
			x.Lines = slices.DeleteFunc(slices.Clone(v.Lines), func(l Line) bool { return !stay(l.By) })
			x.Media = slices.DeleteFunc(slices.Clone(v.Media), func(m Media) bool { return !stay(m.By) })
			x.Files = slices.DeleteFunc(slices.Clone(v.Files), func(f File) bool { return !stay(f.By) })
			return nil
		}
		if i := x.party(m.Sender.ID); x.People[i].Consent == Refused {
			x.People[i].Consent = Agreed // 之前的话已经去掉了，这次是自己补充的
		}
		x.Lines, x.Media, x.Files, x.Note, x.Seen = v.Lines, v.Media, v.Files, v.Note, v.Seen
		if x.Values == nil {
			x.Values = map[string]string{}
		}
		for k, text := range v.Values {
			if strings.TrimSpace(x.Values[k]) == "" { // 管理员可能同时在改
				x.Values[k] = text
				x.Sheet++
			}
		}
		if text != "" {
			x.Rounds++
		}
		return nil
	})
	if err != nil {
		return err
	}
	if text == "" && m.Album != "" {
		return nil // 一次发来几张图，不用每张都回一句
	}
	answer := "记下了，"
	if missing := out.asks(); len(missing) > 0 && out.Rounds < maxRounds {
		var names []string
		for _, f := range missing {
			names = append(names, f.Label)
		}
		answer += "还缺：" + strings.Join(names, "、") + "。继续回复上面那条就行。"
	} else {
		answer += "等管理员确认。"
	}
	if added := len(out.Media) - before; added > 0 {
		answer = strings.Replace(answer, "记下了", fmt.Sprintf("记下了，也收到 %d 个附件", added), 1)
	}
	if _, err := d.host.ChatSend(ctx, plugin.ChatSendParams{Room: m.Room, ReplyTo: m.ID, Text: answer}); err != nil {
		slog.Warn("没有发到群里", "draft", id, "error", err)
	}
	return d.show(ctx, id)
}

// Press 处理那条消息下面的按钮。谁都能点，先看他是不是有关的人。
func (d *Desk) Press(ctx context.Context, p plugin.PressParams) (plugin.PressResult, error) {
	what, id, _ := strings.Cut(p.Data, ":")
	v, err := d.Get(ctx, id)
	if errors.Is(err, ErrGone) || err == nil && (v.Room != p.Room || v.Card != p.MessageID) {
		return plugin.PressResult{Toast: "这份草稿已经不在了"}, nil
	}
	if err != nil {
		return plugin.PressResult{}, err
	}
	if v.State != Open {
		return plugin.PressResult{Toast: "这份草稿已经处理过了"}, nil
	}
	i := v.party(p.Person.ID)
	switch what {
	case "ok", "no":
		if !v.spoke(i) {
			return plugin.PressResult{Toast: "没有用到你说的话，不用选"}, nil
		}
		if what == "no" {
			// 先记下来再答应他。已经开始提交的话来不及了，要如实说。
			if err := d.Without(ctx, id, p.Person.ID); errors.Is(err, ErrClosed) {
				return plugin.PressResult{Toast: "已经在提交了，来不及去掉"}, nil
			} else if err != nil {
				return plugin.PressResult{}, err
			}
			return plugin.PressResult{Toast: "好，不用你说的话和发的图"}, nil
		}
		if _, err := d.Edit(ctx, id, func(x *Draft) error {
			if x.People[i].Consent == "" {
				x.People[i].Consent = Agreed
			}
			return nil
		}); err != nil {
			return plugin.PressResult{}, err
		}
		d.later(ctx, id, func(ctx context.Context) error { return d.show(ctx, id) })
		return plugin.PressResult{Toast: "谢谢"}, nil
	case "drop":
		if !p.Person.Manage && (i < 0 || i != v.Starter && i != v.Reporter) {
			return plugin.PressResult{Toast: "只有发起的人、反馈的人和群管理员可以放弃"}, nil
		}
		d.later(ctx, id, func(ctx context.Context) error { return d.Drop(ctx, id) })
		return plugin.PressResult{Toast: "好，不提了"}, nil
	}
	return plugin.PressResult{}, nil
}

// Without 去掉一个人说的话和发的图，再重新整理。先存下来再返回，之后不管提交还是补充，都不会再用到。
// 去掉反馈的人时整份放弃。
func (d *Desk) Without(ctx context.Context, id, person string) error {
	v, err := d.Edit(ctx, id, func(x *Draft) error {
		i := x.party(person)
		if i < 0 {
			return ErrGone
		}
		x.leave(i)
		return nil
	})
	if err != nil {
		return err
	}
	d.later(ctx, id, func(ctx context.Context) error {
		if v.State == Dropped {
			err := d.show(ctx, id)
			d.discard(ctx, v)
			return err
		}
		return d.redo(ctx, id)
	})
	return nil
}

// leave 去掉一个人留下的东西。标题和各栏是用大家的话写的，也不能留。
func (v *Draft) leave(i int) {
	v.People[i].Consent = Refused
	v.Lines = slices.DeleteFunc(v.Lines, func(l Line) bool { return l.By == i })
	v.Media = slices.DeleteFunc(v.Media, func(m Media) bool { return m.By == i })
	v.Files = slices.DeleteFunc(v.Files, func(f File) bool { return f.By == i })
	v.Title, v.Values, v.Similar, v.Seen = "", nil, nil, nil
	v.Note = "去掉了" + v.People[i].Alias + "说的话，要重新整理"
	v.Sheet++
	if i == v.Reporter || len(v.Lines) == 0 {
		v.State, v.Title, v.Note = Dropped, "放弃的反馈", ""
		v.forget()
	}
}

// refused 列出不愿意公开的人。
func (v *Draft) refused() []string {
	var out []string
	for _, p := range v.People {
		if p.Consent == Refused {
			out = append(out, p.Alias)
		}
	}
	return out
}

// redo 用剩下的话重新整理。
func (d *Desk) redo(ctx context.Context, id string) error {
	unlock, err := d.wait(ctx, id)
	if err != nil {
		return err
	}
	defer unlock()
	v, err := d.Get(ctx, id)
	if err != nil || v.State != Open {
		return err
	}
	info, err := d.Repo(ctx, v.Repo, false)
	if err != nil {
		return errors.Join(err, d.update(ctx, id, func(x *Draft) { x.note("没有整理成，请自己填") }), d.show(ctx, id))
	}
	gone := v.refused()
	v.Note = ""
	d.write(ctx, &v, info)
	if len(gone) > 0 {
		v.note("去掉了" + strings.Join(gone, "、") + "说的话并重新整理，之前手动改过的要重新改")
	}
	v.trim(d, false)
	v.Similar = d.alike(ctx, v.Repo, v.Title, info)
	_, err = d.Edit(ctx, id, func(x *Draft) error {
		if !slices.Equal(x.refused(), gone) {
			return errAgain
		}
		out := v
		out.People = slices.Clone(v.People)
		for i, p := range x.People {
			if p.Consent != "" { // 整理的时候又有人回答了
				out.People[i].Consent = p.Consent
			}
		}
		out.Card, out.Updated, out.Target, out.Sheet = x.Card, x.Updated, x.Target, x.Sheet+1
		*x = out
		return nil
	})
	if errors.Is(err, errAgain) || errors.Is(err, ErrClosed) {
		return nil // 又有人不愿意，他那次会再整理；或者已经放弃了
	}
	if err != nil {
		return err
	}
	return d.show(ctx, id)
}

var errAgain = errors.New("又有人不愿意公开")
