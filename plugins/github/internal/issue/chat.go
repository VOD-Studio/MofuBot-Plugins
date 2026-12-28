package issue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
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
	if m.Forward != nil {
		return say("不能用转发消息发起 issue。请用自己的话说明，或回复原作者的消息。")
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
		if found[0].Forward != nil {
			return say("不能用转发消息作反馈。请回复原作者的消息。")
		}
		if found[0].Sender.Self || found[0].Sender.Automated {
			return say("请回复群友说的那条，不要回复机器人的。")
		}
		v.Seed = found[0].ID
		if list, err = d.near(ctx, found[0]); err != nil {
			return plugin.Result{}, err
		}
	default:
		v.Seed = m.ID
		if list, err = d.near(ctx, own); err != nil {
			return plugin.Result{}, err
		}
	}
	// 命令本身换成去掉 /issue 的那一条。时间参数不是反馈正文。
	list = tidy(slices.DeleteFunc(list, func(x plugin.ChatMessage) bool { return x.ID == m.ID }), v.Seed)
	if ranged {
		own.Text = ""
	}
	if len(own.Attachments) > 0 {
		v.CommandMediaLine = own.ID
	}
	if own.Text != "" || len(own.Attachments) > 0 {
		if v.Seed == m.ID {
			list = tidy(append(list, own), v.Seed)
		} else {
			list = append(list, own)
		}
	}
	if len(list) == 0 {
		return say("这段时间里没有找到群友说的话。")
	}
	v.Starter = v.join(m.Sender)
	if err := drafts.Put(ctx, d.host, v.ID, v); err != nil {
		return plugin.Result{}, err
	}
	d.later(ctx, v.ID, func(ctx context.Context) error { return d.prepare(ctx, v, list, set) })
	return say(fmt.Sprintf("收到，正在收集 %s 的 issue 草稿。允许发给模型整理和同意公开是两回事，请看群里的确认卡。", repo))
}

// Choice 从参数里认出仓库名，群里只有一个仓库或没有写时用第一个。
func Choice(repos []string, args string) (repo, rest string) {
	word, rest, _ := strings.Cut(args, " ")
	for _, r := range repos {
		_, short, _ := strings.Cut(r, "/")
		if strings.EqualFold(word, r) || strings.EqualFold(word, short) {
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
	info, err := d.Repo(ctx, v.Repo, true)
	if err == nil && info.ID == 0 {
		err = ErrBinding
	}
	if err != nil {
		return d.cancelPreparation(ctx, v, "连不上仓库 "+v.Repo+"，请管理员在后台检查设置。", err)
	}
	v.take(list)
	d.fetch(ctx, &v, list)
	v.Lines = slices.DeleteFunc(v.Lines, func(l Line) bool {
		return l.Text == "" &&
			!slices.ContainsFunc(v.Media, func(m Media) bool { return m.Line == l.ID }) &&
			!slices.ContainsFunc(v.Files, func(f File) bool { return f.Line == l.ID })
	})
	if len(v.Lines) == 0 {
		return d.cancelPreparation(ctx, v, "没有能整理的原话或附件。"+v.Note, nil)
	}
	v.RepoID, v.RepoPrivate, v.MadePrivate = info.ID, info.Private, info.Private
	v.RequirePublic = !info.Private && !set.Quiet
	v.State, v.Organizing, v.Material = Open, true, 1
	// 先存待授权的材料，不向模型或搜索发送内容。
	if _, err := d.Edit(ctx, v.ID, func(x *Draft) error { v.Updated = x.Updated; *x = v; return nil }); err != nil {
		d.discard(ctx, v)
		return err
	}
	return d.show(ctx, v.ID)
}

func (d *Desk) cancelPreparation(ctx context.Context, v Draft, text string, cause error) error {
	_, err := d.Edit(ctx, v.ID, func(x *Draft) error { x.State, x.Note = Dropped, text; return nil })
	d.discard(ctx, v)
	if err == nil {
		d.post(ctx, &v, "没有整理成："+text, nil)
	}
	return errors.Join(cause, err)
}

// trim 删掉没有选进来的本地图片。
func (v *Draft) trim(d *Desk) {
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
		return "这份 issue 不提了。" + v.uploadNotice(), nil
	}
	if v.State == Posted {
		return fmt.Sprintf("已经提交到 GitHub：#%d %s\n%s", v.Number, v.Title, v.URL), nil
	}
	var b strings.Builder
	switch {
	case v.Private:
		b.WriteString("这个问题要先由管理员看过，再决定怎么报告。")
	case v.Organizing:
		fmt.Fprintf(&b, "收到了给 %s 的 issue 材料，还没有发给模型。", v.Repo)
	default:
		fmt.Fprintf(&b, "给 %s 的 issue 已有草稿。", v.Repo)
	}
	if missing := v.asks(); !v.Organizing && !v.Private && len(missing) > 0 && v.Rounds < maxRounds {
		b.WriteString("\n" + v.People[v.Reporter].mention() + " 还缺这几项。直接回复这条即补入后台草稿；给模型整理和公开需另行确认：\n")
		for _, f := range missing {
			b.WriteString("· " + f.Label)
			if hint := short(f); hint != "" {
				b.WriteString("（" + hint + "）")
			}
			b.WriteByte('\n')
		}
	}
	var rows [][]plugin.ChatButton
	suffix := ":" + v.ID + ":" + strconv.Itoa(v.Material)
	ask := func(people []Party, text string, row ...plugin.ChatButton) {
		if len(people) == 0 {
			return
		}
		b.WriteString("\n\n")
		for _, p := range people {
			b.WriteString(p.mention() + " ")
		}
		b.WriteString(text)
		rows = append(rows, row)
	}
	modelNote := "你允许把候选发言、打码的日志、图片或视频封面发送给本站配置的模型吗？模型整理不等于同意公开。"
	if !v.Organizing {
		modelNote = "你允许把尚未确认的补充发言发送给本站配置的模型填表吗？不选也会留在后台供管理员查看。"
	}
	ask(v.modelPeople(), modelNote,
		plugin.ChatButton{Text: "允许发给模型", Data: "model" + suffix},
		plugin.ChatButton{Text: "不发给模型", Data: "local" + suffix})
	if !v.Private {
		ask(v.Silent(), "你是否同意将这份草稿中来自你的材料公开到 GitHub（可能用于标题查重、正文或勾选的附件）？",
			plugin.ChatButton{Text: "同意公开", Data: "ok" + suffix},
			plugin.ChatButton{Text: "别用我的", Data: "no" + suffix})
	}
	b.WriteString("\n管理员确认以后才会提交。")
	rows = append(rows, []plugin.ChatButton{{Text: "不提了", Data: "drop:" + v.ID}})
	return b.String(), rows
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
	if err != nil || v.State != Open || v.Organizing || v.RepoID == 0 {
		return plugin.MessageResult{}, nil
	}
	if m.Forward != nil {
		_, err := d.host.ChatSend(ctx, plugin.ChatSendParams{Room: m.Room, ReplyTo: m.ID, Text: "这是转发消息，没有收进草稿。请用自己的话补充。"})
		return plugin.MessageResult{Handled: true}, err
	}
	i := v.party(m.Sender.ID)
	if i != v.Starter && !slices.ContainsFunc(v.Lines, func(l Line) bool { return l.By == i }) && !m.Sender.Manage || strings.TrimSpace(m.Text) == "" && len(m.Attachments) == 0 {
		return plugin.MessageResult{}, nil
	}
	d.later(ctx, id, func(ctx context.Context) error { return d.supplement(ctx, id, m) })
	return plugin.MessageResult{Handled: true}, nil
}

// supplement 先把补充材料留在后台。新材料不能沿用作者对旧材料的授权。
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
	if slices.ContainsFunc(v.Lines, func(l Line) bool { return l.ID == m.ID }) {
		return nil
	}
	lines, media, files := len(v.Lines), len(v.Media), len(v.Files)
	oldNote := v.Note
	v.take([]plugin.ChatMessage{m})
	d.fetch(ctx, &v, []plugin.ChatMessage{m})
	line := v.Lines[lines]
	freshMedia, freshFiles := v.Media[media:], v.Files[files:]
	out, err := d.Edit(ctx, id, func(x *Draft) error {
		if v.Note != oldNote && x.Note == oldNote {
			x.Note = v.Note
		}
		if line.Text == "" && len(freshMedia) == 0 && len(freshFiles) == 0 {
			return nil
		}
		i := x.join(m.Sender)
		if x.People[i].Consent == Refused {
			// 不让正在读取的补充覆盖先一步作出的拒绝。
			return ErrStale
		}
		line.By = i
		for j := range freshMedia {
			freshMedia[j].By = i
		}
		for j := range freshFiles {
			freshFiles[j].By = i
		}
		x.People[i].Consent, x.People[i].Model = "", ""
		x.Media, x.Files = append(x.Media, freshMedia...), append(x.Files, freshFiles...)
		if line.Text != "" && !x.Organizing {
			if missing := x.asks(); len(missing) == 1 && missing[0].Kind != form.Dropdown {
				if x.Values == nil {
					x.Values = make(map[string]string)
				}
				d.reply(ctx, x, line.Text) // 只有一个非选择项，不会调用模型。
			} else if len(missing) > 0 && !x.LocalOnly {
				line.Supplement = true
			}
			x.Rounds++
		}
		x.Lines = append(x.Lines, line)
		x.Material++
		x.Sheet++
		return nil
	})
	if err != nil {
		return err
	}
	answer := "补充已留在后台；请看确认卡，允许模型整理和同意公开要分别确认。"
	if !slices.ContainsFunc(out.Lines, func(l Line) bool { return l.ID == m.ID }) {
		answer = "没有收到可用的补充材料。" + v.Note
	}
	if _, err := d.host.ChatSend(ctx, plugin.ChatSendParams{Room: m.Room, ReplyTo: m.ID, Text: answer}); err != nil {
		slog.Warn("没有发到群里", "draft", id, "error", err)
	}
	return d.show(ctx, id)
}

// Press 处理那条消息下面的按钮。谁都能点，先看他是不是有关的人。
func (d *Desk) Press(ctx context.Context, p plugin.PressParams) (plugin.PressResult, error) {
	what, data, _ := strings.Cut(p.Data, ":")
	id, material, _ := strings.Cut(data, ":")
	v, err := d.Get(ctx, id)
	if errors.Is(err, ErrGone) || err == nil && (v.Room != p.Room || v.Card != p.MessageID) {
		return plugin.PressResult{Toast: "这份草稿已经不在了"}, nil
	}
	if err != nil {
		return plugin.PressResult{}, err
	}
	if v.State == Posting {
		return plugin.PressResult{Toast: "已经在提交了，来不及去掉" + v.uploadNotice()}, nil
	}
	if v.State != Open {
		return plugin.PressResult{Toast: "这份草稿已经处理过了"}, nil
	}
	i := v.party(p.Person.ID)
	switch what {
	case "ok", "no", "model", "local":
		rev, err := strconv.Atoi(material)
		if err != nil || v.RepoID == 0 || rev != v.Material {
			return plugin.PressResult{Toast: "材料变了，请看最新的确认卡"}, nil
		}
		if !v.spoke(i) {
			return plugin.PressResult{Toast: "没有用到你说的话，不用选"}, nil
		}
		if what == "no" {
			if err := d.without(ctx, id, p.Person.ID, func(x *Draft) error {
				if x.Material != rev {
					return ErrStale
				}
				return nil
			}); errors.Is(err, ErrClosed) {
				return plugin.PressResult{Toast: "已经在提交了，来不及去掉"}, nil
			} else if errors.Is(err, ErrStale) {
				return plugin.PressResult{Toast: "材料变了，请看最新的确认卡"}, nil
			} else if err != nil {
				return plugin.PressResult{}, err
			}
			return plugin.PressResult{Toast: "好，不用你说的话和发的图" + v.uploadNotice()}, nil
		}
		_, err = d.Edit(ctx, id, func(x *Draft) error {
			if x.Material != rev {
				return ErrStale
			}
			if what == "ok" {
				if !x.RequirePublic || x.Private {
					return ErrStale
				}
				x.People[i].Consent = Agreed
			} else if slices.ContainsFunc(x.modelPeople(), func(p Party) bool { return p.ID == x.People[i].ID }) {
				if what == "local" {
					x.People[i].Model = Refused
					if x.Organizing {
						x.LocalOnly = true
					}
				} else {
					x.People[i].Model = Agreed
				}
			}
			x.Sheet++
			return nil
		})
		if errors.Is(err, ErrStale) {
			return plugin.PressResult{Toast: "材料变了，请看最新的确认卡"}, nil
		}
		if err != nil {
			return plugin.PressResult{}, err
		}
		d.later(ctx, id, func(ctx context.Context) error { return d.advance(ctx, id) })
		return plugin.PressResult{Toast: "记下了"}, nil
	case "drop":
		if !p.Person.Manage && (i < 0 || i != v.Starter && i != v.Reporter) {
			return plugin.PressResult{Toast: "只有发起的人、反馈的人和群管理员可以放弃"}, nil
		}
		d.later(ctx, id, func(ctx context.Context) error { return d.Drop(ctx, id) })
		return plugin.PressResult{Toast: "好，不提了" + v.uploadNotice()}, nil
	}
	return plugin.PressResult{}, nil
}

// Without 去掉一个人说的话和发的图，再重新整理。先存下来再返回，之后不管提交还是补充，都不会再用到。
// 去掉反馈的人时整份放弃。
func (d *Desk) Without(ctx context.Context, id, person string, sheet int) error {
	return d.without(ctx, id, person, func(x *Draft) error { return x.checkSheet(sheet) })
}

func (d *Desk) without(ctx context.Context, id, person string, check func(*Draft) error) error {
	v, err := d.Edit(ctx, id, func(x *Draft) error {
		if err := check(x); err != nil {
			return err
		}
		i := x.party(person)
		if !x.spoke(i) {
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
		return d.advance(ctx, id)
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
	v.Target, v.ModelSources, v.Organizing, v.Searched = 0, nil, true, false
	for j := range v.Media {
		v.Media[j].Pick = false
	}
	v.Note = "去掉了" + v.People[i].Alias + "说的话，要重新整理并请管理员重新审核"
	v.Sheet++
	v.Material++
	if len(v.Lines) == 0 || i == v.Reporter && v.Form.Name != "" || !slices.ContainsFunc(v.Lines, func(l Line) bool { return l.ID == v.Seed }) && v.Seed != "" {
		v.State, v.Title, v.Note = Dropped, "放弃的反馈", ""
		v.forget()
	}
}

// LocalDraft 让管理员跳过模型，用已经收下的材料在后台整理。
func (d *Desk) LocalDraft(ctx context.Context, id string, sheet int) error {
	if _, err := d.Edit(ctx, id, func(v *Draft) error {
		if err := v.checkSheet(sheet); err != nil {
			return err
		}
		v.LocalOnly = true
		v.Sheet++
		return nil
	}); err != nil {
		return err
	}
	d.later(ctx, id, func(ctx context.Context) error { return d.advance(ctx, id) })
	return nil
}

// advance 只把作者已明确允许的材料发给模型。重新整理时用版本阻止过期结果写回。
func (d *Desk) advance(ctx context.Context, id string) error {
	unlock, err := d.wait(ctx, id)
	if err != nil {
		return err
	}
	defer unlock()
	v, err := d.Get(ctx, id)
	if err != nil || v.State != Open {
		return err
	}
	sheet := v.Sheet
	check := func() error {
		current, err := d.Get(ctx, id)
		if err == nil && (current.Sheet != sheet || current.State != Open) {
			err = ErrStale
		}
		return err
	}
	if v.Organizing {
		if len(v.modelPeople()) > 0 {
			return d.show(ctx, id)
		}
		info, ok := d.CachedRepo(v.Repo)
		if !ok && !v.LocalOnly {
			info, err = d.Repo(ctx, v.Repo, false)
			if err != nil {
				return err
			}
		}
		if v.LocalOnly {
			template := v.Form
			if template.Name == "" {
				template = info.Set.Find("")
			}
			v.plain(template, slices.IndexFunc(v.Lines, func(l Line) bool { return l.ID == v.Seed }))
		} else {
			for _, l := range v.Lines {
				if !slices.Contains(v.ModelSources, l.By) {
					v.ModelSources = append(v.ModelSources, l.By)
				}
			}
			if err := check(); err != nil {
				return err
			}
			d.organize(ctx, &v, info)
		}
		v.Organizing = false
		search := v.searchAllowed()
		if search {
			if err := check(); err != nil {
				return err
			}
		}
		v.Similar = d.alike(ctx, v.Repo, v.Title, info, search)
	} else {
		changed := false
		for i := range v.Lines {
			l := &v.Lines[i]
			if !l.Supplement || !v.LocalOnly && v.People[l.By].Model == "" {
				continue
			}
			if !v.LocalOnly && v.People[l.By].Model == Agreed && len(v.asks()) > 0 {
				if err := check(); err != nil {
					return err
				}
				if v.Values == nil {
					v.Values = make(map[string]string)
				}
				// 补充请求只有作者同意的这句话，不准从未发送的日志填值。
				reply := v
				reply.Files = nil
				d.reply(ctx, &reply, l.Text)
				v.Note = reply.Note
			}
			l.Supplement, changed = false, true
		}
		if v.searchAllowed() && !v.Searched {
			if info, ok := d.CachedRepo(v.Repo); ok {
				if err := check(); err != nil {
					return err
				}
				v.Similar = d.alike(ctx, v.Repo, v.Title, info, true)
				changed = true
			}
		}
		if !changed {
			return d.show(ctx, id)
		}
	}
	v.Searched = v.searchAllowed()
	_, err = d.Edit(ctx, id, func(x *Draft) error {
		if x.Sheet != sheet {
			return ErrStale
		}
		v.Card, v.Updated, v.Sheet = x.Card, x.Updated, sheet+1
		*x = v
		return nil
	})
	if errors.Is(err, ErrStale) || errors.Is(err, ErrClosed) {
		return nil
	}
	if err != nil {
		return err
	}
	v.trim(d)
	return d.show(ctx, id)
}

// organize 保留发起人主动附在命令上的附件，附近的其他附件仍由模型筛选。
func (d *Desk) organize(ctx context.Context, v *Draft, info Info) {
	lineID := v.CommandMediaLine
	var command Line
	var media []Media
	var files []File
	if lineID != "" {
		if i := slices.IndexFunc(v.Lines, func(l Line) bool { return l.ID == lineID }); i >= 0 {
			command = v.Lines[i]
			for _, m := range v.Media {
				if m.Line == lineID {
					media = append(media, m)
				}
			}
			for _, f := range v.Files {
				if f.Line == lineID {
					files = append(files, f)
				}
			}
		}
	}
	d.write(ctx, v, info)
	if command.ID != "" && (len(media) > 0 || len(files) > 0) && !slices.ContainsFunc(v.Lines, func(l Line) bool { return l.ID == lineID }) {
		v.Lines = append(v.Lines, command)
		v.Media, v.Files = append(v.Media, media...), append(v.Files, files...)
	}
}

func (v *Draft) searchAllowed() bool {
	return !v.RepoPrivate && !v.Private && len(v.unapproved()) == 0
}
