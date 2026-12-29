package board

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/ui"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/docs"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/follow"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/form"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/notice"
)

const pageSize = 30

// Board 是后台的界面。
type Board struct {
	Desk   *issue.Desk
	Follow *follow.Follow
	Notice *notice.Notice
	Docs   *docs.Library
	Zone   *time.Location
}

// Handler 返回要登记的界面。
func (b *Board) Handler() plugin.UIHandler {
	return plugin.UIHandler{ID: issue.Screen, Open: b.open, Act: b.act}
}

func (b *Board) open(ctx context.Context, r plugin.UIRequest) (ui.View, error) {
	l := lang(r.Lang)
	if r.Viewer.Audience != plugin.ForAdmin {
		return ui.View{}, plugin.ErrRefused
	}
	v := ui.View{Nav: []ui.NavItem{
		{Label: l.t("草稿", "Drafts", "下書き"), To: "/", Icon: "list"},
		{Label: l.t("通知", "Notices", "通知"), To: "/notices", Icon: "bell"},
		{Label: l.t("文档问答", "Docs", "文書 Q&A"), To: "/docs", Icon: "bookmark"},
		{Label: l.t("仓库和群", "Repositories and chats", "リポジトリとグループ"), To: "/settings", Icon: "sliders"},
	}}
	var err error
	parts := strings.Split(strings.Trim(r.Route.Path, "/"), "/")
	switch {
	case parts[0] == "settings":
		v.Children, err = b.settings(ctx, l)
	case parts[0] == "notices" && r.Route.Path == "/notices/detail":
		v.Children, err = b.noticeDetail(ctx, l, r.Param("key", ""))
	case parts[0] == "notices":
		v.Children, err = b.notices(ctx, l)
	case parts[0] == "docs":
		v.Children, err = b.docs(ctx, l)
	case parts[0] == "draft" && len(parts) == 2:
		v.Children, err = b.draft(ctx, l, parts[1])
	case parts[0] == "draft" && len(parts) == 4 && parts[2] == "media":
		v.Children, err = b.media(ctx, l, parts[1], parts[3])
	default:
		v.Children, err = b.list(ctx, l, r)
	}
	if err != nil {
		v.Children = ui.Nodes{ui.Failed{Title: l.t("没有打开", "Couldn't open this", "開けませんでした"), Text: l.fail(err), Retry: &ui.Action{To: "/"}}}
	}
	return v, nil
}

func (b *Board) list(ctx context.Context, l lang, r plugin.UIRequest) (ui.Nodes, error) {
	all, err := b.Desk.All(ctx)
	if err != nil {
		return nil, err
	}
	set, err := b.Desk.Settings(ctx)
	if err != nil {
		return nil, err
	}
	state := r.Param("state", issue.Open)
	groups := map[string][]issue.Draft{}
	for _, d := range all {
		key := d.State
		if key == issue.Working || key == issue.Posting {
			key = issue.Open
		}
		groups[key] = append(groups[key], d)
	}
	tab := func(key, name string) ui.Option {
		return ui.Option{Value: key, Label: name, Note: strconv.Itoa(len(groups[key]))}
	}
	list := groups[state]
	page, _ := strconv.Atoi(r.Param("page", "1"))
	page = min(max(page, 1), (len(list)+pageSize-1)/pageSize+1)
	from := min((page-1)*pageSize, len(list))
	to := min(from+pageSize, len(list))
	items := make([]ui.ListItem, 0, to-from)
	for _, d := range list[from:to] {
		title := d.Title
		if title == "" {
			title = l.t("正在整理…", "Working on it…", "整理中…")
			if d.State == issue.Dropped {
				title = l.t("没有整理成", "Couldn't make a draft", "下書きを作れませんでした")
			}
		}
		items = append(items, ui.ListItem{
			Key: d.ID, Title: title, Text: strings.Join([]string{d.Repo, d.RoomName, l.when(d.Created, b.Zone)}, " · "),
			Trail: b.tags(l, d), Action: &ui.Action{To: "/draft/" + d.ID},
		})
	}
	out := ui.List{ID: "drafts", Items: items}
	if len(list) > pageSize {
		out.Page = &ui.Paging{Param: "page", Note: fmt.Sprintf("%d / %d", page, (len(list)+pageSize-1)/pageSize)}
		if page > 1 {
			out.Page.Prev = strconv.Itoa(page - 1)
		}
		if to < len(list) {
			out.Page.Next = strconv.Itoa(page + 1)
		}
	}
	empty := ui.Empty{
		Icon: "list", Title: l.t("没有草稿", "No drafts", "下書きはありません"),
		Text: l.t("在群里回复一条消息发 /issue，整理好的草稿会出现在这里。", "Reply to a message in a chat with /issue. The draft shows up here.", "グループでメッセージに /issue と返信すると、下書きがここに出ます。"),
	}
	if len(set.Rooms) == 0 || b.Desk.GitHub.Token == "" {
		empty.Text = l.t("先接上仓库，再选哪个群可以用。", "Connect a repository first, then choose which chats can use it.", "先にリポジトリをつなぎ、使えるグループを選んでください。")
		empty.Children = ui.Nodes{ui.Button{ID: "setup", Label: l.t("去设置", "Set up", "設定する"), Look: "primary", Action: ui.Action{To: "/settings"}}}
	}
	out.Empty = ui.Nodes{empty}
	return ui.Nodes{
		ui.Tabs{ID: "state", Param: "state", Value: state, Items: []ui.Option{
			tab(issue.Open, l.t("待提交", "To review", "確認待ち")), tab(issue.Posted, l.t("已提交", "Posted", "送信済み")), tab(issue.Dropped, l.t("已放弃", "Dropped", "破棄")),
		}},
		out,
	}, nil
}

func (b *Board) tags(l lang, d issue.Draft) ui.Nodes {
	var out ui.Nodes
	add := func(tone, text string) { out = append(out, ui.Tag{Text: text, Tone: tone}) }
	switch d.State {
	case issue.Working:
		add(ui.Sky, l.t("整理中", "Working", "整理中"))
	case issue.Posting:
		add(ui.Sky, l.t("提交中", "Posting", "送信中"))
	case issue.Posted:
		add(ui.Mint, "#"+strconv.Itoa(d.Number))
	case issue.Open:
		if d.Organizing {
			add(ui.Sky, l.t("等模型授权", "Waiting for model permission", "モデル送信の同意待ち"))
		}
		if d.Private {
			add(ui.Danger, l.t("可能是安全问题", "Possible security problem", "セキュリティの可能性"))
		}
		if n := len(d.Missing()); n > 0 {
			add(ui.Lemon, fmt.Sprintf(l.t("缺 %d 项", "%d missing", "未入力 %d"), n))
		}
		if len(d.Silent()) > 0 {
			add(ui.Lemon, l.t("等本人同意", "Waiting for consent", "本人の同意待ち"))
		}
		if len(d.Similar) > 0 {
			add(ui.Lilac, l.t("有相似的", "Similar issues", "似た issue あり"))
		}
		if len(out) == 0 {
			add(ui.Mint, l.t("可以提交", "Ready", "送信できます"))
		}
	}
	return out
}

func (b *Board) draft(ctx context.Context, l lang, id string) (ui.Nodes, error) {
	d, err := b.Desk.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	top := ui.Nodes{ui.Breadcrumbs{Items: []ui.Crumb{{Text: l.t("草稿", "Drafts", "下書き"), To: "/"}, {Text: d.Repo}}}}
	if d.Note != "" {
		top = append(top, ui.Container{Surface: "card", Tone: ui.Lemon, Children: ui.Nodes{ui.Text{Text: d.Note}}})
	}
	if uploads := b.uploads(l, d); len(uploads) > 0 {
		top = append(top, ui.Container{Surface: "card", Tone: ui.Lemon, Children: uploads})
	}
	if d.RepoID == 0 && (d.State == issue.Open || d.State == issue.Posting) {
		text := l.fail(issue.ErrLegacy)
		if slices.ContainsFunc(d.Media, func(m issue.Media) bool { return m.MIME == "image/gif" || m.MIME == "video/webm" }) {
			text += l.t("。旧 GIF 或 WebM 可能还含有元数据。", ". Older GIF or WebM files can still contain metadata.", "。以前の GIF や WebM にはメタデータが残ることがあります。")
		}
		if d.State == issue.Posting {
			text += l.t("。上次可能已提交，请先到 GitHub 核对。", ". Check GitHub first; the last attempt may already have posted.", "。前回の送信が完了している可能性があるので、先に GitHub で確認してください。")
		}
		notice := ui.Empty{Icon: "alert", Title: l.t("旧草稿", "Older draft", "以前の下書き"), Text: text}
		if d.State == issue.Open {
			notice.Children = ui.Nodes{b.dropButton(l, d)}
		}
		return append(top, notice), nil
	}
	switch d.State {
	case issue.Working:
		return append(top, ui.Job{ID: "job", Label: l.t("正在读消息、取图片、整理草稿", "Reading messages, fetching pictures and writing the draft", "メッセージと画像を読んで下書きを作っています"), Value: -1, State: "running"}), nil
	case issue.Posting:
		if b.Desk.Running(id) {
			return append(top, ui.Job{ID: "job", Label: l.t("正在提交到 GitHub", "Posting to GitHub", "GitHub に送信中"), Value: -1, State: "running"}), nil
		}
		return append(top, ui.Empty{
			Icon: "alert", Title: l.t("上次提交没有得到结果", "The last attempt had no answer", "前回の送信は結果が分かりませんでした"),
			Text:     l.t("可能已经发出去了。再提交时会先到 GitHub 核对，不会发两遍。", "It may have been posted. Trying again checks GitHub first, so it is not posted twice.", "送信済みかもしれません。もう一度送ると先に GitHub を確認するので、二重にはなりません。"),
			Children: ui.Nodes{ui.Button{ID: "retry", Label: l.t("核对并提交", "Check and post", "確認して送信"), Look: "primary", Action: ui.Action{Do: "submit", Args: reviewArgs(d)}}},
		}), nil
	case issue.Posted:
		return append(top, ui.Empty{
			Icon: "like", Title: fmt.Sprintf(l.t("已经提交：#%d", "Posted as #%d", "送信しました：#%d"), d.Number), Text: d.Title,
			Children: ui.Nodes{ui.Button{ID: "view", Label: l.t("在 GitHub 上看", "View on GitHub", "GitHub で見る"), Look: "primary", Action: ui.Action{Href: d.URL}}},
		}), nil
	case issue.Dropped:
		return append(top, ui.Empty{Icon: "archive", Title: l.t("这份草稿已经放弃", "This draft was dropped", "この下書きは破棄されました"), Text: d.Title}), nil
	}
	if d.Organizing {
		return append(top, ui.Empty{
			Icon: "list", Title: l.t("等群友选择要不要给模型整理", "Waiting for permission to use the model", "モデルへの送信許可を待っています"),
			Text:     l.t("不必等也能在后台整理；公开授权仍单独确认。", "You can skip the model and work on the draft here. Public posting still needs separate permission.", "モデルを使わずに管理画面で整理できます。公開には別途同意が必要です。"),
			Children: ui.Nodes{ui.Button{ID: "local", Label: l.t("只在后台整理", "Skip the model", "モデルを使わず整理"), Action: ui.Action{Do: "local", Args: reviewArgs(d)}}, b.dropButton(l, d)},
		}, ui.Stack{Children: b.source(l, d)}), nil
	}
	if d.Private {
		top = append(top, b.warn(l, d))
	}
	return append(top, ui.Split{ID: "draft", Narrow: "tabs", Panes: []ui.Pane{
		{Title: "Issue", Width: ui.Fill, Children: b.sheet(l, d), Foot: b.foot(l, d)},
		{Title: l.t("原话和图片", "Messages and media", "元の発言と画像"), Width: ui.L, Children: b.source(l, d)},
	}}), nil
}

// warn 说明可能是安全问题，并给出仓库让人私下报告的地方。
func (b *Board) warn(l lang, d issue.Draft) ui.Node {
	row := ui.Nodes{ui.Button{ID: "public", Label: l.t("不是安全问题", "Not a security problem", "セキュリティの問題ではない"), Action: ui.Action{Do: "public", Args: reviewArgs(d), Confirm: &ui.Confirm{
		Title: l.t("可以公开吗？", "Can this be public?", "公開してもよいですか？"), Text: l.t("确认以后才能提交成公开的 issue。", "After this it can be posted as a public issue.", "確認すると公開の issue として送れます。"), Label: l.t("可以公开", "It can be public", "公開してよい"),
	}}}}
	if info, ok := b.Desk.CachedRepo(d.Repo); ok {
		for i, k := range info.Links {
			if strings.HasPrefix(k.URL, "https://") {
				row = append(row, ui.Button{ID: "link-" + strconv.Itoa(i), Label: k.Name, Icon: "external", Action: ui.Action{Href: k.URL}})
			}
		}
	}
	return ui.Container{Surface: "card", Tone: ui.Danger, Children: ui.Nodes{
		ui.Text{Style: "title", Text: l.t("这像是安全漏洞，先别公开", "This looks like a vulnerability. Don't make it public yet", "脆弱性のようです。まだ公開しないでください")},
		ui.Text{Text: l.t("公开以后，在修好之前别人就能利用它。", "Once public, others could use it before it is fixed.", "公開すると、直る前に悪用されるおそれがあります。")},
		ui.Row{Gap: ui.S, Wrap: true, Children: row},
	}}
}

func (b *Board) sheet(l lang, d issue.Draft) ui.Nodes {
	must := l.t("必填", "Required", "必須")
	fields := ui.Nodes{ui.Field{Key: "title", Kind: "text", Label: l.t("标题", "Title", "タイトル"), Value: d.Title}}
	if len(d.Similar) > 0 {
		options := []ui.Option{{Value: "0", Label: l.t("新建一个 issue", "Create a new issue", "新しい issue を作る")}}
		for _, s := range d.Similar {
			options = append(options, ui.Option{Value: strconv.Itoa(s.Number), Label: fmt.Sprintf(l.t("补充到 #%d %s", "Add to #%d %s", "#%d に追加 %s"), s.Number, s.Title)})
		}
		fields = append(fields, ui.Field{
			Key: "target", Kind: "select", Label: l.t("发到哪里", "Where to post", "送り先"), Value: strconv.Itoa(d.Target), Options: options, Required: true,
			Note: l.t("有标题相近的 issue，是同一个问题就补充到那里。", "Some issues have similar titles. If it is the same problem, add to it instead.", "タイトルが似た issue があります。同じ問題ならそちらに追加してください。"),
		})
	}
	for _, f := range d.Form.Fields {
		v := ui.Field{Key: "f:" + f.ID, Label: f.Label, Help: f.Hint, Value: d.Values[f.ID]}
		for _, o := range f.Options {
			name := o.Label
			if o.Required {
				name += "（" + must + "）"
			}
			v.Options = append(v.Options, ui.Option{Value: o.Label, Label: name})
		}
		switch {
		case f.Kind == form.Input:
			v.Kind = "text"
		case f.Kind == form.Textarea:
			v.Kind = "long"
		case f.Kind == form.Checkboxes || f.Multiple:
			v.Kind = "multi"
			var chosen []string
			for _, o := range f.Options {
				if f.Kind == form.Checkboxes && slices.Contains(form.Ticked(d.Values[f.ID]), o.Label) || f.Multiple && slices.Contains(strings.Split(d.Values[f.ID], ", "), o.Label) {
					chosen = append(chosen, o.Label)
				}
			}
			v.Value = chosen
		default:
			v.Kind = "select" // 界面自己会加上“未选择”
		}
		switch {
		case slices.Contains(d.Seen, f.ID):
			v.Note = l.t("这是从图片里读出来的，请核对。", "Read from a picture. Please check it.", "画像から読み取りました。確認してください。")
		case f.Required:
			v.Note = must
		}
		fields = append(fields, v)
	}
	if info, ok := b.Desk.CachedRepo(d.Repo); ok && len(info.Labels) > 0 {
		var options []ui.Option
		for _, name := range info.Labels {
			options = append(options, ui.Option{Value: name, Label: name})
		}
		fields = append(fields, ui.Field{Key: "labels", Kind: "multi", Label: l.t("标签", "Labels", "ラベル"), Options: options, Value: slices.DeleteFunc(slices.Clone(d.Labels), func(s string) bool { return !slices.Contains(info.Labels, s) })})
	}
	return ui.Nodes{
		ui.Row{Gap: ui.S, Wrap: true, Children: append(ui.Nodes{ui.Tag{Text: d.Form.Name, Tone: ui.Lilac}}, b.tags(l, d)...)},
		// 内容变了就换编号，不然浏览器里旧的内容会留着。
		ui.Form{ID: "edit-" + strconv.Itoa(d.Sheet), Children: fields, Submit: &ui.Action{Do: "save", Args: reviewArgs(d)}},
	}
}

func reviewArgs(d issue.Draft) map[string]any {
	return map[string]any{"id": d.ID, "sheet": strconv.Itoa(d.Sheet)}
}

func (b *Board) dropButton(l lang, d issue.Draft) ui.Button {
	return ui.Button{ID: "drop", Label: l.t("放弃", "Drop", "破棄"), Look: "danger", Action: ui.Action{Do: "drop", Args: reviewArgs(d), Confirm: &ui.Confirm{
		Title: l.t("放弃这份草稿？", "Drop this draft?", "この下書きを破棄しますか？"),
		Text:  l.t("会删除本地附件；已上传到 GitHub 的不能撤回。", "Local copies will be deleted. Uploads already on GitHub cannot be removed here.", "ローカルの添付ファイルは削除されます。GitHub にアップロード済みのものはここから削除できません。"),
		Label: l.t("放弃", "Drop", "破棄"), Danger: true,
	}}}
}

func (b *Board) uploads(l lang, d issue.Draft) ui.Nodes {
	uploads := d.Uploads
	if d.RepoID == 0 && len(uploads) == 0 {
		for _, m := range d.Media {
			if m.URL != "" {
				uploads = append(uploads, issue.Upload{Name: m.Name, URL: m.URL})
			}
		}
	}
	if len(uploads) == 0 {
		return nil
	}
	out := ui.Nodes{ui.Text{Text: l.t("GitHub 附件上传记录（插件不能撤回；取消勾选或放弃草稿只会去掉引用或本地文件）", "GitHub upload history (the plugin cannot retract uploads; deselecting or dropping removes only references or local copies)", "GitHub の添付ファイル履歴（プラグインから取り消せません。選択解除や破棄で消えるのは参照やローカルファイルだけです）")}}
	for _, u := range uploads {
		text := u.Name + " — " + l.t("上传结果不明，不会重传", "Upload unconfirmed; won't be re-uploaded", "アップロード結果不明・再送しません")
		if u.URL != "" {
			text = u.Name + " — " + l.t("已上传", "Uploaded", "アップロード済み")
			out = append(out, ui.Link{Text: text, Action: ui.Action{Href: u.URL}})
		} else {
			out = append(out, ui.Text{Text: text})
		}
	}
	return out
}

func (b *Board) foot(l lang, d issue.Draft) ui.Nodes {
	sheet := "edit-" + strconv.Itoa(d.Sheet)
	picked := 0
	for _, m := range d.Media {
		if m.Pick {
			picked++
		}
	}
	text := fmt.Sprintf(l.t("会发到 %s，带上勾选的 %d 个附件。公开仓库的附件持链接即可访问，插件不能撤回已上传的附件。", "This posts to %s with %d selected attachments. Anyone with the link can access attachments in a public repository. The plugin cannot retract uploads.", "%s に投稿し、選んだ添付ファイル %d 件を付けます。公開リポジトリの添付ファイルはリンクがあれば閲覧でき、プラグインから取り消せません。"), d.Repo, picked)
	submit := ui.Button{ID: "submit", Label: l.t("提交到 GitHub", "Post to GitHub", "GitHub に送信"), Look: "primary", Disabled: d.Private || len(d.Silent()) > 0, Action: ui.Action{
		Do: "submit", Args: reviewArgs(d), Form: sheet, Confirm: &ui.Confirm{Title: l.t("提交到 GitHub？", "Post to GitHub?", "GitHub に送信しますか？"), Text: text, Label: l.t("提交", "Post", "送信")},
	}}
	if d.Private {
		submit.Why = l.t("先确认不是安全问题", "First confirm it isn't a security problem", "先にセキュリティの問題でないことを確認してください")
	} else if n := len(d.Silent()); n > 0 {
		submit.Why = fmt.Sprintf(l.t("还有 %d 个人没同意公开，等他回答，或去掉他说的话", "%d people haven't agreed yet. Wait for them, or remove what they said", "%d 人がまだ同意していません。返事を待つか、その人の発言を外してください"), n)
	}
	return ui.Nodes{ui.Row{Gap: ui.S, Justify: "between", Wrap: true, Children: ui.Nodes{
		b.dropButton(l, d),
		ui.Row{Gap: ui.S, Children: ui.Nodes{
			ui.Button{ID: "save", Label: l.t("保存", "Save", "保存"), Action: ui.Action{Do: "save", Args: reviewArgs(d), Form: sheet}},
			submit,
		}},
	}}}
}

func (b *Board) source(l lang, d issue.Draft) ui.Nodes {
	var out ui.Nodes
	if len(d.Media) > 0 {
		var cells ui.Nodes
		for _, m := range d.Media {
			cell := ui.Nodes{
				ui.Press{ID: "open-" + m.Name, Label: b.kind(l, m), Action: ui.Action{To: "/draft/" + d.ID + "/media/" + m.Name}, Children: ui.Nodes{b.cover(l, d.ID, m)}},
				ui.Row{Gap: ui.XS, Justify: "between", Align: "center", Children: ui.Nodes{ui.Text{Style: "note", Text: b.kind(l, m) + " " + size(m.Size)}, b.pick(l, d, m)}},
			}
			cells = append(cells, ui.Stack{Gap: ui.XS, Children: append(cell, b.mediaWarning(l, m)...)})
		}
		out = append(out,
			ui.Heading{Level: 3, Text: l.t("图片和视频", "Pictures and videos", "画像と動画")},
			ui.Text{Style: "note", Text: l.t("勾选的才会发出去。先点开看清楚，里面有没有订阅链接、二维码或别人的聊天。", "Only the ticked ones are posted. Open each one first and look for subscription links, QR codes or private chats.", "選んだものだけ投稿されます。開いて、購読リンクや QR コード、他人の会話が写っていないか確かめてください。")},
			ui.Grid{Min: ui.XS, Gap: ui.S, Children: cells})
	}
	if len(d.Similar) > 0 {
		var items []ui.ListItem
		for _, s := range d.Similar {
			state := l.t("已关闭", "Closed", "クローズ済み")
			if s.State == "open" {
				state = l.t("开放中", "Open", "オープン")
			}
			items = append(items, ui.ListItem{Key: strconv.Itoa(s.Number), Title: fmt.Sprintf("#%d %s", s.Number, s.Title), Text: state, Action: &ui.Action{Href: s.URL}})
		}
		out = append(out, ui.Heading{Level: 3, Text: l.t("可能重复", "Possible duplicates", "重複の可能性")}, ui.List{ID: "similar", Items: items})
	}
	said := make([]ui.ListItem, 0, len(d.Lines))
	for i, m := range d.Lines {
		who := d.People[m.By]
		item := ui.ListItem{Key: strconv.Itoa(i), Title: who.Name, Text: m.Text}
		if who.Consent != issue.Agreed && d.RequirePublic {
			item.Trail = ui.Nodes{ui.Tag{Text: l.t("还没同意公开", "No consent yet", "未同意"), Tone: ui.Lemon}}
		}
		if link := original(d.Room, m.ID); link != "" {
			item.Menu = []ui.MenuItem{{Label: l.t("在 Telegram 里看", "Open in Telegram", "Telegram で開く"), Icon: "external", Action: ui.Action{Href: link}}}
		}
		if d.State == issue.Open {
			item.Menu = append(item.Menu, b.without(l, d, who))
		}
		said = append(said, item)
	}
	out = append(out, ui.Heading{Level: 3, Text: l.t("群里的原话", "What was said", "グループでの発言")},
		ui.Text{Style: "note", Text: l.t("名字只在这里显示，不会发到 GitHub。", "Names are shown only here and are not posted to GitHub.", "名前はここだけに表示され、GitHub には送られません。")},
		ui.List{ID: "said", Items: said})
	// 模型看过但没选中的作者，也可以要求去掉其对草稿的影响。
	for i, p := range d.Silent() {
		if !slices.ContainsFunc(d.Lines, func(line issue.Line) bool { return d.People[line.By].ID == p.ID }) {
			out = append(out, ui.List{ID: "contributor-" + strconv.Itoa(i), Items: []ui.ListItem{
				{Key: p.ID, Title: p.Name, Text: l.t("模型整理时参考过，尚未同意公开", "Used by the model; no permission to make public", "モデルが参照済み・公開は未承認"), Menu: []ui.MenuItem{b.without(l, d, p)}},
			}})
		}
	}
	for i, f := range d.Files {
		out = append(out, ui.Popover{ID: "file-" + strconv.Itoa(i), Label: f.Name, Icon: "list", Children: ui.Nodes{ui.Text{Style: "mono", Text: clip(f.Text, 4000)}}})
	}
	return out
}

func (b *Board) without(l lang, d issue.Draft, who issue.Party) ui.MenuItem {
	args := reviewArgs(d)
	args["person"] = who.ID
	return ui.MenuItem{Label: l.t("去掉他说的话", "Remove what they said", "この人の発言を外す"), Icon: "trash", Danger: true, Action: ui.Action{
		Do: "without", Args: args, Confirm: &ui.Confirm{
			Title: l.t("去掉他说的话和发的图？", "Remove their words and pictures?", "この人の発言と画像を外しますか？"),
			Text:  l.t("剩下的内容要重新整理审核。已上传的附件不能撤回。", "Review the rewritten draft before posting. Existing uploads cannot be retracted.", "まとめ直した内容をレビューしてください。アップロード済みのファイルは取り消せません。"),
			Label: l.t("去掉", "Remove", "外す"), Danger: true,
		},
	}}
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func (b *Board) kind(l lang, m issue.Media) string {
	if m.Video {
		return l.t("视频", "Video", "動画")
	}
	return l.t("图片", "Picture", "画像")
}

func (b *Board) pick(l lang, d issue.Draft, m issue.Media) ui.Node {
	if d.Organizing {
		return ui.Text{Style: "note", Text: l.t("整理后再勾选", "Select after drafting", "整理後に選択")}
	}
	args := reviewArgs(d)
	args["name"] = m.Name
	return ui.Toggle{ID: "pick-" + m.Name, Label: l.t("一起发出去", "Post this", "一緒に投稿"), Value: m.Pick, Action: ui.Action{Do: "pick", Args: args}}
}

func (b *Board) mediaWarning(l lang, m issue.Media) ui.Nodes {
	switch {
	case m.MIME == "video/webm":
		return ui.Nodes{ui.Text{Tone: ui.Danger, Text: l.t("原文件可能保留元数据；确认可公开后才勾选。", "Metadata may remain in the original. Select only if it is safe to share.", "元ファイルにメタデータが残ることがあります。公開してよいか確認してから選択してください。")}}
	case m.MIME == "image/gif", m.Video:
		return ui.Nodes{ui.Text{Style: "note", Text: l.t("这里只显示封面，请到群里查看完整内容。", "This is a cover only. Review the full content in the chat.", "ここではサムネイルのみ表示します。グループで内容全体を確認してください。")}}
	}
	return nil
}

func (b *Board) cover(l lang, id string, m issue.Media) ui.Node {
	if raw := b.Desk.Picture(id, m.Name, false); len(raw) > 0 {
		return ui.Image{Src: data(raw), Alt: b.kind(l, m), Ratio: "1:1"}
	}
	return ui.Icon{Name: map[bool]string{true: "film", false: "image"}[m.Video]}
}

func data(raw []byte) ui.Source {
	return ui.Source("data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(raw))
}

func (b *Board) media(ctx context.Context, l lang, id, name string) (ui.Nodes, error) {
	d, err := b.Desk.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if d.RepoID == 0 {
		return nil, issue.ErrLegacy
	}
	i := slices.IndexFunc(d.Media, func(m issue.Media) bool { return m.Name == name })
	if i < 0 || d.State != issue.Open {
		return nil, issue.ErrGone
	}
	m := d.Media[i]
	at := func(n int) ui.Action { return ui.Action{To: "/draft/" + id + "/media/" + d.Media[n].Name} }
	out := ui.Nodes{
		ui.Breadcrumbs{Items: []ui.Crumb{{Text: l.t("草稿", "Drafts", "下書き"), To: "/"}, {Text: clip(d.Title, 30), To: "/draft/" + id}, {Text: fmt.Sprintf("%d / %d", i+1, len(d.Media))}}},
	}
	raw := b.Desk.Picture(id, name, true)
	if len(raw) > 0 {
		out = append(out, ui.Image{Src: data(raw), Alt: b.kind(l, m), Contain: true, Preview: true})
	} else {
		out = append(out, ui.Empty{Icon: "image", Title: l.t("这里显示不了预览", "No preview here", "ここではプレビューできません")})
	}
	link := original(d.Room, m.Line)
	if m.Video || m.MIME == "image/gif" || len(raw) == 0 {
		out = append(out, ui.Text{Text: l.t("这里只有封面或没有预览，请到群里看完整的，再决定要不要发。", "Only a cover, or nothing, is shown here. Watch the whole thing in the chat before you decide.", "ここでは全部は見られません。グループで最後まで見てから決めてください。")})
	}
	out = append(out, b.mediaWarning(l, m)...)
	row := ui.Nodes{ui.Text{Text: l.t("一起发出去", "Post this", "一緒に投稿")}, b.pick(l, d, m)}
	if link != "" {
		row = append(row, ui.Link{Text: l.t("在 Telegram 里看", "Open in Telegram", "Telegram で開く"), Action: ui.Action{Href: link}})
	}
	out = append(out, ui.Row{Gap: ui.S, Align: "center", Wrap: true, Children: row})
	var move ui.Nodes
	if i > 0 {
		move = append(move, ui.Button{ID: "previous", Label: l.t("上一个", "Previous", "前へ"), Icon: "left", Action: at(i - 1)})
	}
	if i+1 < len(d.Media) {
		move = append(move, ui.Button{ID: "next", Label: l.t("下一个", "Next", "次へ"), Icon: "forward", Action: at(i + 1)})
	}
	if len(move) > 0 {
		out = append(out, ui.Row{Gap: ui.S, Children: move})
	}
	return out, nil
}

func (b *Board) act(ctx context.Context, r plugin.UIRequest) (ui.Reply, error) {
	l := lang(r.Lang)
	if r.Viewer.Audience != plugin.ForAdmin {
		return ui.Reply{}, plugin.ErrRefused
	}
	id, _ := r.Args["id"].(string)
	done := func(zh, en, ja string) (ui.Reply, error) {
		return ui.Reply{Toast: &ui.Toast{Text: l.t(zh, en, ja), Tone: ui.Mint}, Reload: true}, nil
	}
	var err error
	switch r.Action {
	case "save", "submit", "pick", "without", "public", "local":
		revision, _ := r.Args["sheet"].(string)
		sheet, e := strconv.Atoi(revision)
		if e != nil || sheet < 0 {
			err = issue.ErrStale
			break
		}
		switch r.Action {
		case "save":
			var masked bool
			if masked, err = b.Desk.Save(ctx, id, sheet, b.fields(ctx, id, r.Form)); err != nil {
				break
			}
			if masked {
				return done("保存了，又遮住了一些不能公开的内容，请再看一遍", "Saved. More private details were masked, so take another look", "保存しました。公開できない内容をさらに伏せたので、もう一度確認してください")
			}
			return done("保存了", "Saved", "保存しました")
		case "submit":
			if err = b.Desk.Submit(ctx, id, sheet, b.fields(ctx, id, r.Form)); errors.Is(err, issue.ErrMissing) {
				return b.missing(ctx, l, id)
			} else if err == nil {
				return done("正在检查并提交", "Checking and posting", "確認して送信しています")
			}
		case "pick":
			name, _ := r.Args["name"].(string)
			on, _ := r.Args["value"].(bool)
			err = b.Desk.Pick(ctx, id, name, on, sheet)
		case "without":
			person, _ := r.Args["person"].(string)
			err = b.Desk.Without(ctx, id, person, sheet)
		case "public":
			err = b.Desk.Publicize(ctx, id, sheet)
		case "local":
			err = b.Desk.LocalDraft(ctx, id, sheet)
		}
		if err == nil {
			return ui.Reply{Reload: true}, nil
		}
	case "drop":
		if err = b.Desk.Drop(ctx, id); err == nil {
			return ui.Reply{Reload: true, Toast: &ui.Toast{Text: l.t("放弃了；已上传的附件不能撤回", "Dropped. Existing uploads cannot be retracted", "破棄しました。アップロード済みのファイルは取り消せません")}}, nil
		}
	default:
		return b.actSettings(ctx, l, r)
	}
	if errors.Is(err, issue.ErrStale) {
		return ui.Reply{Reload: true, Toast: &ui.Toast{Text: l.fail(err), Tone: ui.Lemon}}, nil
	}
	return ui.Reply{}, errors.New(l.fail(err))
}

// missing 把没填的标在表单上。
func (b *Board) missing(ctx context.Context, l lang, id string) (ui.Reply, error) {
	d, err := b.Desk.Get(ctx, id)
	if err != nil {
		return ui.Reply{}, errors.New(l.fail(err))
	}
	text := l.t("还没有填", "This is empty", "未入力です")
	out := ui.Reply{Reload: true, Errors: map[string]string{}, Toast: &ui.Toast{Text: l.fail(issue.ErrMissing), Tone: ui.Danger}}
	for _, f := range d.Missing() {
		out.Errors["f:"+f.ID] = text
	}
	if strings.TrimSpace(d.Title) == "" {
		out.Errors["title"] = text
	}
	return out, nil
}

func many(v any) []string {
	out := []string{}
	switch t := v.(type) {
	case []any:
		for _, one := range t {
			if s, ok := one.(string); ok {
				out = append(out, s)
			}
		}
	case string:
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}

// fields 读出表单，选项不在模板里的不要。
func (b *Board) fields(ctx context.Context, id string, in map[string]any) issue.Fields {
	out := issue.Fields{Values: map[string]string{}}
	if s, ok := in["title"].(string); ok {
		out.Title = &s
	}
	if s, ok := in["target"].(string); ok {
		if n, err := strconv.Atoi(s); err == nil && n >= 0 {
			out.Target = &n
		}
	}
	d, err := b.Desk.Get(ctx, id)
	if err != nil {
		return out
	}
	for _, f := range d.Form.Fields {
		raw, ok := in["f:"+f.ID]
		if !ok {
			continue
		}
		if len(f.Options) == 0 {
			if s, ok := raw.(string); ok {
				out.Values[f.ID] = s
			}
			continue
		}
		var chosen []string
		for _, o := range f.Options {
			if slices.Contains(many(raw), o.Label) {
				chosen = append(chosen, o.Label)
			}
		}
		separator := ", "
		if f.Kind == form.Checkboxes {
			separator = "\n"
		}
		out.Values[f.ID] = strings.Join(chosen, separator)
	}
	if raw, ok := in["labels"]; ok {
		out.Labels = many(raw)
	}
	return out
}

func (b *Board) settings(ctx context.Context, l lang) (ui.Nodes, error) {
	set, err := b.Desk.Settings(ctx)
	if err != nil {
		return nil, err
	}
	out := ui.Nodes{ui.Heading{Level: 2, Text: l.t("仓库", "Repositories", "リポジトリ")}}
	if b.Desk.GitHub.Token == "" {
		out = append(out, ui.Container{Surface: "card", Tone: ui.Lemon, Children: ui.Nodes{ui.Text{Text: l.t(
			"不填令牌也能订阅公开仓库、整理草稿。要提交 issue 或读取私有仓库，请在插件设置里填写 GitHub 令牌。",
			"Subscribe to public repositories and draft issues without a token. To post issues or read private repositories, add a GitHub token in the plugin settings.",
			"トークンなしでも公開リポジトリの購読と下書きができます。issue の投稿や非公開リポジトリの読み取りには GitHub トークンを設定してください。")}}})
	}
	rows := make([]ui.ListItem, 0, len(set.Repos))
	for _, repo := range set.Repos {
		row := ui.ListItem{Key: repo, Title: repo, Menu: []ui.MenuItem{
			{Label: l.t("在 GitHub 上看", "View on GitHub", "GitHub で見る"), Icon: "external", Action: ui.Action{Href: "https://github.com/" + repo}},
			{Label: l.t("移除", "Remove", "外す"), Danger: true, Action: ui.Action{Do: "remove", Args: map[string]any{"repo": repo}, Confirm: &ui.Confirm{
				Title: fmt.Sprintf(l.t("移除 %s？", "Remove %s?", "%s を外しますか？"), repo), Text: l.t("这个仓库的通知会停止，群里不能再用它提交 /issue。已有草稿保留。", "Subscriptions to this repository will stop and chats will lose /issue access. Existing drafts stay.", "このリポジトリの通知を停止し、グループからの /issue を解除します。下書きは残ります。"), Label: l.t("移除", "Remove", "外す"), Danger: true,
			}}},
		}}
		row.Text, row.Trail = b.check(l, repo)
		row.Menu = append(row.Menu, ui.MenuItem{Label: l.t("检查仓库", "Check repository", "リポジトリを確認"), Action: ui.Action{Do: "check", Args: map[string]any{"repo": repo}}})
		rows = append(rows, row)
	}
	out = append(out,
		ui.List{ID: "repos", Items: rows, Empty: ui.Nodes{ui.Text{Tone: ui.Muted, Text: l.t("还没有接仓库。", "No repositories yet.", "まだリポジトリがありません。")}}},
		ui.Form{ID: "add-" + strconv.Itoa(len(set.Repos)), Submit: &ui.Action{Do: "add"}, Children: ui.Nodes{
			ui.Field{Key: "repo", Kind: "text", Label: l.t("加一个仓库", "Add a repository", "リポジトリを追加"), Placeholder: "owner/name"},
			ui.Button{ID: "add", Label: l.t("检查并添加", "Check and add", "確認して追加"), Action: ui.Action{Do: "add", Form: "add-" + strconv.Itoa(len(set.Repos))}},
		}})
	rooms, err := b.destinations(ctx, true)
	fields := ui.Nodes{}
	switch {
	case err != nil:
		fields = append(fields, ui.Failed{Title: l.t("没有取到群", "Couldn't list the chats", "グループを取得できませんでした"), Text: l.fail(err)})
	case len(rooms) == 0:
		fields = append(fields, ui.Text{Tone: ui.Muted, Text: l.t("机器人还没有加进任何群。先在“接入”里连上 Telegram，再把机器人拉进群。", "The bot isn't in any chat yet. Connect Telegram, then add the bot to a group.", "ボットはまだどのグループにもいません。Telegram をつないで、ボットをグループに入れてください。")})
	case len(set.Repos) > 0:
		out = append(out, ui.Heading{Level: 2, Text: l.t("绑定群和通知", "Link a chat and choose notices", "グループの連携と通知")},
			l.noticeForm(set.Repos, rooms, true, nil), ui.Stack{ID: "release-preview", Children: ui.Nodes{}})
		options := repoOptions(set.Repos)
		for _, room := range rooms {
			key := issue.Key(room.RoomRef)
			if len(set.Rooms[key]) == 0 {
				continue
			}
			fields = append(fields, ui.Field{Key: "room:" + key, Kind: "multi", Label: l.destination(room), Help: key, Options: options, Value: set.Rooms[key]})
		}
		if len(fields) > 0 {
			out = append(out, ui.Heading{Level: 2, Text: l.t("已绑定的群", "Linked chats", "連携済みのグループ")},
				ui.Text{Style: "note", Text: l.t("第一个仓库是 /issue 的默认仓库。取消勾选可解除绑定，不会停止通知。", "The first repository is the default for /issue. Deselecting it unlinks the chat without stopping notices.", "最初のリポジトリが /issue の既定です。選択を外すと連携を解除します。通知は停止しません。")},
				ui.Button{ID: "subscriptions", Look: "quiet", Label: l.t("管理通知", "Manage notices", "通知を管理"), Action: ui.Action{To: "/notices"}})
		}
	}
	fields = append(fields, ui.Heading{Level: 2, Text: l.t("反馈设置", "Issue settings", "フィードバック設定")})
	who := set.Who
	if who == "" {
		who = issue.Everyone
	}
	fields = append(fields,
		ui.Field{Key: "who", Kind: "select", Label: l.t("谁可以用 /issue", "Who can use /issue", "/issue を使える人"), Value: who, Required: true, Options: []ui.Option{
			{Value: issue.Everyone, Label: l.t("所有人", "Everyone", "全員")}, {Value: issue.Managers, Label: l.t("群管理员", "Chat admins", "グループの管理者")},
		}},
		ui.Field{
			Key: "ask", Kind: "boolean", Label: l.t("公开之前先问本人", "Ask people before their words become public", "公開する前に本人に聞く"), Value: !set.Quiet,
			Help: l.t("这只决定公开提交前要不要询问，不能代替模型授权。私有仓库后来转为公开时仍会重新确认。", "This only controls whether to ask before posting to a public repository. Model permission is separate. A private repository becoming public always requires consent.", "公開リポジトリへの投稿前に同意を求める設定です。モデルへの送信とは別です。非公開から公開に変わるときは必ず同意を求めます。"),
		},
		ui.Field{
			Key: "manage", Kind: "boolean", Label: l.t("群管理员可以在群里评论、关闭和重新打开 issue", "Chat admins can comment on, close and reopen issues", "グループの管理者が issue にコメント、クローズ、再オープンできる"), Value: !set.Locked,
			Help: l.t("都用令牌的账号操作。评论发表之前会先给他看一遍。", "Everything is done as the token's account. A comment is shown for confirmation before it is posted.", "すべてトークンのアカウントで行います。コメントは投稿前に確認が出ます。"),
		},
		ui.Field{
			Key: "tell", Kind: "boolean", Label: l.t("有进展时告诉反馈的人", "Tell people when their issue moves", "進展があったら報告した人に知らせる"), Value: !set.Silent, Note: b.schedule(ctx, l),
			Help: l.t("维护者回复、关闭、重新打开，或正式版说明明确提到修复时私聊提醒。只有公开仓库可以改在原群提醒。", "Sends a private message for maintainer replies, closure, reopening and explicit fixes in stable release notes. Only public repositories allow a fallback to the original chat.", "メンテナーの返信、クローズ、再オープン、正式版で明記された修正を個別に通知します。公開リポジトリに限り元のグループにも通知できます。"),
		},
		ui.Button{ID: "keep", Label: l.t("保存", "Save", "保存"), Look: "primary", Action: ui.Action{Do: "rules", Form: "rules"}})
	return append(out, ui.Form{ID: "rules", Submit: &ui.Action{Do: "rules"}, Children: fields}), nil
}

// schedule 在没有定时权限时说明怎么办。
func (b *Board) schedule(ctx context.Context, l lang) string {
	if b.Follow.Arrange(ctx) == nil {
		return ""
	}
	return l.unscheduled()
}

func (l lang) unscheduled() string {
	return l.t("要先在插件的权限里允许“定时任务”。", "Allow scheduled tasks in the plugin's permissions first.", "先にプラグインの権限で定期実行を許可してください。")
}

// check 说明一个仓库能不能用。
func (b *Board) check(l lang, repo string) (string, ui.Nodes) {
	info, ok := b.Desk.CachedRepo(repo)
	if !ok {
		return l.t("尚未检查", "Not checked yet", "未確認"), nil
	}
	text := l.t("没有 issue 模板，只有标题和描述", "No issue templates, only a title and a description", "issue テンプレートなし（タイトルと説明のみ）")
	if len(info.Templates) > 0 {
		var names []string
		for _, t := range info.Templates {
			names = append(names, t.Name)
		}
		text = l.t("模板：", "Templates: ", "テンプレート：") + strings.Join(names, l.t("、", ", ", "、"))
	}
	var tags ui.Nodes
	if info.Private {
		tags = append(tags, ui.Tag{Text: l.t("私有", "Private", "非公開"), Tone: ui.Muted})
	}
	switch {
	case info.Archived || !info.HasIssues:
		tags = append(tags, ui.Tag{Text: l.t("仓库没有开 issue", "Issues are off", "issue が無効"), Tone: ui.Danger})
	case b.Desk.GitHub.Token == "":
		tags = append(tags, ui.Tag{Text: l.t("不能提交", "Can't post", "送信不可"), Tone: ui.Lemon})
	case !info.Permissions.Push:
		tags = append(tags, ui.Tag{Text: l.t("不能传图片", "Can't upload media", "画像を送れません"), Tone: ui.Lemon})
		text += l.t("。令牌没有写入权限，标签也贴不上", ". The token has no write access, so labels are left out too", "。トークンに書き込み権限がなく、ラベルも付きません")
	default:
		tags = append(tags, ui.Tag{Text: l.t("可以用", "Working", "使えます"), Tone: ui.Mint})
	}
	return text, tags
}

func (b *Board) actSettings(ctx context.Context, l lang, r plugin.UIRequest) (ui.Reply, error) {
	done := ui.Reply{Toast: &ui.Toast{Text: l.t("保存了", "Saved", "保存しました"), Tone: ui.Mint}, Reload: true}
	switch r.Action {
	case "check":
		repo, _ := r.Args["repo"].(string)
		set, err := b.Desk.Settings(ctx)
		if err != nil {
			return ui.Reply{}, err
		}
		if !slices.Contains(set.Repos, repo) {
			return ui.Reply{}, issue.ErrGone
		}
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if _, err := b.Desk.Repo(ctx, repo, true); err != nil {
			return ui.Reply{Toast: &ui.Toast{Text: l.fail(err), Tone: ui.Danger}}, nil
		}
		done.Toast.Text = l.t("已检查", "Checked", "確認しました")
		return done, nil
	case "add":
		text, _ := r.Form["repo"].(string)
		repo, ok := gh.Name(text)
		if !ok {
			return ui.Reply{Errors: map[string]string{"repo": l.t("写成 owner/name，或粘贴仓库的网址", "Use owner/name, or paste the repository URL", "owner/name の形か、リポジトリの URL を入れてください")}}, nil
		}
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		info, err := b.Desk.Repo(ctx, repo, true)
		if err != nil {
			return ui.Reply{Errors: map[string]string{"repo": l.fail(err)}}, nil
		}
		repo = info.Name // 用 GitHub 上的大小写
		return done, b.Desk.Change(ctx, func(s *issue.Settings) error {
			if !slices.ContainsFunc(s.Repos, func(v string) bool { return strings.EqualFold(v, repo) }) {
				s.Repos = append(s.Repos, repo)
			}
			return nil
		})
	case "remove":
		repo, _ := r.Args["repo"].(string)
		return done, b.Docs.Change(ctx, func(s *issue.Settings) error {
			s.Repos = slices.DeleteFunc(s.Repos, func(v string) bool { return v == repo })
			for k, v := range s.Rooms {
				if v = slices.DeleteFunc(v, func(v string) bool { return v == repo }); len(v) == 0 {
					delete(s.Rooms, k)
				} else {
					s.Rooms[k] = v
				}
			}
			s.Notices = slices.DeleteFunc(s.Notices, func(v issue.Notice) bool { return v.Repo == repo })
			delete(s.Answers, repo)
			return nil
		})
	case "rules":
		return done, b.Docs.Change(ctx, func(s *issue.Settings) error {
			if s.Rooms == nil {
				s.Rooms = map[string][]string{}
			}
			for k, raw := range r.Form {
				// 只改页面上列出来的群，暂时连不上的平台不受影响。
				room, ok := strings.CutPrefix(k, "room:")
				if !ok {
					continue
				}
				// 多选框按已绑定的顺序回传。调整别的选项不应改变 /issue 的默认仓库。
				var repos []string
				for _, repo := range many(raw) {
					if slices.Contains(s.Repos, repo) && !slices.Contains(repos, repo) {
						repos = append(repos, repo)
					}
				}
				if len(repos) == 0 {
					delete(s.Rooms, room)
				} else {
					s.Rooms[room] = repos
				}
			}
			if who, _ := r.Form["who"].(string); who == issue.Managers || who == issue.Everyone {
				s.Who = who
			}
			for key, off := range map[string]*bool{"ask": &s.Quiet, "manage": &s.Locked, "tell": &s.Silent} {
				if on, ok := r.Form[key].(bool); ok {
					*off = !on
				}
			}
			return nil
		})
	}
	if out, ok, err := b.actNotice(ctx, l, r); ok {
		return out, err
	}
	if out, ok, err := b.actDocs(ctx, l, r); ok {
		return out, err
	}
	return ui.Reply{}, errors.New(l.t("没有这个操作", "Unknown action", "この操作はありません"))
}
