package board

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/ui"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/notice"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/subscription"
)

var kinds = []string{issue.OnRelease, issue.OnPrerelease, issue.OnIssue, issue.OnPull, issue.OnFailure}

func (l lang) event(kind string) string {
	switch kind {
	case issue.OnRelease:
		return l.t("正式版更新日志", "Stable release notes", "正式版の更新情報")
	case issue.OnPrerelease:
		return l.t("测试版更新日志", "Pre-release notes", "テスト版の更新情報")
	case issue.OnIssue:
		return l.t("新 issue", "New issues", "新しい issue")
	case issue.OnPull:
		return l.t("新 PR", "New pull requests", "新しい PR")
	case issue.OnFailure:
		return l.t("主分支的检查失败和恢复", "Default branch checks", "既定ブランチの CI の失敗と復旧")
	case issue.OnDigest:
		return l.t("每日简报", "Daily digest", "毎日のまとめ")
	}
	return l.t("仓库动态", "Repository events", "リポジトリの更新")
}

func (l lang) gone() string {
	return l.t("这个仓库已经去掉了", "This repository was removed", "このリポジトリは削除されています")
}

func (b *Board) destinations(ctx context.Context, groupsOnly bool) ([]plugin.ChatRoom, error) {
	rooms, err := b.Desk.Rooms(ctx)
	if err != nil {
		return nil, err
	}
	return subscription.Targets(rooms, groupsOnly), nil
}

func (l lang) destination(r plugin.ChatRoom) string {
	name := r.Name
	if name == "" {
		name = r.RoomID
	}
	if r.Direct {
		return name + l.t("（私聊）", " (private)", "（個別）")
	}
	if id := subscription.Topic(r.RoomRef); id != "" {
		name = strings.TrimSuffix(name, " · #"+id)
		return name + l.t(" · 话题 #", " · Topic #", " · トピック #") + id
	}
	return name
}

func (l lang) noticeName(v issue.Notice) string {
	return l.destination(plugin.ChatRoom{RoomRef: v.Room, Name: v.Name, Direct: v.Direct}) + " ← " + v.Repo
}

func detailPath(key string) string { return "/notices/detail?key=" + url.QueryEscape(key) }

func (l lang) events(v issue.Notice) string {
	what := make([]string, 0, len(v.On)+1)
	for _, k := range v.On {
		what = append(what, l.event(k))
	}
	if v.Digest >= 0 {
		what = append(what, fmt.Sprintf(l.t("每天 %d 点的简报", "Digest at %d:00", "毎日 %d 時のまとめ"), v.Digest))
	}
	return strings.Join(what, l.t("、", ", ", "、"))
}

func (b *Board) notices(ctx context.Context, l lang) (ui.Nodes, error) {
	set, err := b.Desk.Settings(ctx)
	if err != nil {
		return nil, err
	}
	out := b.scheduleNote(ctx, l)
	rows := make([]ui.ListItem, 0, len(set.Notices))
	actions := map[string]bool{}
	for _, v := range set.Notices {
		key := subscription.Key(v)
		row := ui.ListItem{Key: key, Title: l.noticeName(v), Text: l.events(v), Action: &ui.Action{To: detailPath(key)}}
		if slices.Contains(v.On, issue.OnFailure) {
			denied, known := actions[v.Repo]
			if !known {
				denied, err = b.Notice.ActionsDenied(ctx, v.Repo)
				if err != nil {
					return nil, err
				}
				actions[v.Repo] = denied
			}
			if denied {
				row.Text += l.t(" · 无法读取 GitHub Actions，请检查令牌的 Actions 读取权限", " · Cannot read GitHub Actions. Check the token's Actions read access.", " · GitHub Actions を読み取れません。トークンの Actions 読み取り権限を確認してください。")
			}
		}
		row.Menu = []ui.MenuItem{{Label: l.t("通知记录与补发", "History and resend", "通知履歴と再送"), Action: *row.Action}, l.stopNotice(v)}
		rows = append(rows, row)
	}
	out = append(out, ui.List{ID: "notices", Items: rows, Empty: ui.Nodes{ui.Text{Tone: ui.Muted, Text: l.t("还没有通知。", "No notices yet.", "まだ通知はありません。")}}})
	rooms, err := b.destinations(ctx, false)
	switch {
	case err != nil:
		return append(out, ui.Failed{Title: l.t("没有取到群", "Couldn't list the chats", "グループを取得できませんでした"), Text: l.failure(notice.Failure(err))}), nil
	case len(rooms) == 0 || len(set.Repos) == 0:
		return append(out, ui.Text{Tone: ui.Muted, Text: l.t("先接上仓库，并把机器人加进群。想发给自己，就先私聊机器人说句话。", "Connect a repository and add the bot to a chat first. To get notices yourself, send the bot a private message.", "先にリポジトリをつなぎ、ボットをグループに入れてください。自分に送るには、先にボットに個別メッセージを送ります。")}), nil
	}
	return append(out,
		ui.Heading{Level: 2, Text: l.t("新增订阅", "New subscription", "購読を追加")},
		l.noticeForm(set.Repos, rooms, nil),
		ui.Stack{ID: "release-preview", Children: ui.Nodes{}},
	), nil
}

func (l lang) stopNotice(v issue.Notice) ui.MenuItem {
	label := l.t("停止通知", "Stop notices", "通知を停止")
	return ui.MenuItem{Label: label, Danger: true, Action: ui.Action{Do: "unnotice", Args: map[string]any{"key": subscription.Key(v), "stamp": subscription.Stamp(v)}, Confirm: &ui.Confirm{
		Title: label + "？", Label: label, Danger: true, Text: l.noticeName(v),
	}}}
}

func (b *Board) scheduleNote(ctx context.Context, l lang) ui.Nodes {
	if b.Notice.Arrange(ctx) != nil {
		return ui.Nodes{ui.Container{Surface: "card", Tone: ui.Lemon, Children: ui.Nodes{ui.Text{Text: l.inactive()}}}}
	}
	return ui.Nodes{ui.Text{Style: "note", Text: l.t("每 5 分钟检查一次，只自动推送订阅后的动态。点开订阅可测试、补发和查看记录。", "Checks every 5 minutes, starting at subscription time. Open a subscription to test it, resend a release or see its history.", "5 分ごとに購読後の更新を確認します。購読を開くとテスト、再送、履歴の確認ができます。")}}
}

func (l lang) inactive() string {
	return l.t("自动通知未运行。", "Automatic notices are inactive. ", "自動通知は停止中です。") + l.unscheduled()
}

func repoOptions(repos []string) []ui.Option {
	options := make([]ui.Option, 0, len(repos))
	for _, repo := range repos {
		options = append(options, ui.Option{Value: repo, Label: repo})
	}
	return options
}

func (l lang) eventFields(on []string, digest int) ui.Nodes {
	options := make([]ui.Option, 0, len(kinds))
	for _, k := range kinds {
		options = append(options, ui.Option{Value: k, Label: l.event(k)})
	}
	field := ui.Field{
		Key: "on", Kind: "multi", Label: l.t("自动通知", "Automatic notices", "自動通知"), Options: options, Value: on,
		Help: l.t("版本通知包含版本号、更新日志和下载页面。正式版与测试版分别订阅，草稿不推送。", "Each release includes the version, notes and download page. Stable and pre-releases are separate. Drafts are excluded.", "バージョン、更新内容、ダウンロードページを通知します。正式版とテスト版は個別に選択でき、下書きは通知しません。"),
	}
	hours := []ui.Option{{Value: "-1", Label: l.t("不发", "Off", "送らない")}}
	for h := range 24 {
		hours = append(hours, ui.Option{Value: strconv.Itoa(h), Label: fmt.Sprintf("%02d:00", h)})
	}
	return ui.Nodes{field, ui.Field{
		Key: "digest", Kind: "select", Label: l.event(issue.OnDigest), Options: hours, Value: strconv.Itoa(digest), Required: true,
		Help: l.t("前一天新开、解决的 issue，新开、合并的 PR 和发布的版本。没有动静的那天不发。", "Issues opened and resolved, pull requests opened and merged, and releases of the day before. Quiet days are skipped.", "前日に作成、解決された issue、作成、マージされた PR、リリースをまとめます。動きのない日は送りません。"),
	}}
}

func (l lang) roomOptions(rooms []plugin.ChatRoom) []ui.Option {
	var places []ui.Option
	names := make(map[string]int, len(rooms))
	for _, r := range rooms {
		name := l.destination(r)
		names[name]++
		places = append(places, ui.Option{Value: issue.Key(r.RoomRef), Label: name})
	}
	for i, p := range places {
		if names[p.Label] > 1 {
			places[i].Label += " · " + p.Value
		}
	}
	return places
}

// bindForm 只负责把仓库绑定到群或话题，开通群内命令，不重复配置通知项。
func (l lang) bindForm(repos []string, rooms []plugin.ChatRoom) ui.Form {
	action := ui.Action{Do: "bind", Args: map[string]any{"create": true}}
	fields := ui.Nodes{
		ui.Grid{Min: "m", Columns: 2, Children: ui.Nodes{
			ui.Field{Key: "repo", Kind: "select", Label: l.t("仓库", "Repository", "リポジトリ"), Options: repoOptions(repos), Value: repos[0], Required: true},
			ui.Field{
				Key: "room", Kind: "select", Label: l.t("目标群或话题", "Group or topic", "グループまたはトピック"), Options: l.roomOptions(rooms), Required: true,
				Note: l.t("没看到话题？先在目标话题里给机器人发一条消息。", "Missing topic? Message the bot in that topic first.", "トピックがない場合は、その中でボットにメッセージを送ってください。"),
			},
		}},
		ui.Text{Style: "note", Text: l.t(
			"绑定后即可在该群使用 /issue、/issues、/docs 和 /download。自动推送更新日志请到「通知」设置。",
			"Linking enables /issue, /issues, /docs and /download in this chat. Configure automatic push notifications in Notices.",
			"連携するとこのグループで /issue・/issues・/docs・/download が使えます。自動通知は「通知」で設定してください。",
		)},
	}
	return ui.Form{ID: "bind", Children: fields, Label: l.t("绑定群", "Link chat", "グループを連携"), Submit: &action}
}

func (l lang) noticeForm(repos []string, rooms []plugin.ChatRoom, draft map[string]any) ui.Form {
	repo, _ := draft["repo"].(string)
	if repo == "" {
		repo = repos[0]
	}
	room, _ := draft["room"].(string)
	on := []string{issue.OnRelease}
	digest := -1
	if draft != nil {
		on = many(draft["on"])
		if text, _ := draft["digest"].(string); text != "" {
			if h, err := strconv.Atoi(text); err == nil && h >= 0 && h < 24 {
				digest = h
			}
		}
	}
	action := ui.Action{Do: "notice", Args: map[string]any{"create": true}}
	fields := ui.Nodes{ui.Grid{Min: "m", Columns: 2, Children: ui.Nodes{
		ui.Field{Key: "repo", Kind: "select", Label: l.t("仓库", "Repository", "リポジトリ"), Options: repoOptions(repos), Value: repo, Required: true},
		ui.Field{
			Key: "room", Kind: "select", Label: l.t("群、话题或私聊", "Group, topic or private chat", "グループ・トピック・個別"), Options: l.roomOptions(rooms), Value: room, Required: true,
			Note: l.t("没看到话题？先在目标话题里给机器人发一条消息。", "Missing topic? Message the bot in that topic first.", "トピックがない場合は、その中でボットにメッセージを送ってください。"),
		},
	}}}
	fields = append(fields, l.eventFields(on, digest)...)
	fields = append(fields, l.previewButtons("notice", ""))
	return ui.Form{ID: "notice", Children: fields, Label: l.t("保存订阅", "Subscribe", "購読を保存"), Submit: &action}
}

func (b *Board) actNotice(ctx context.Context, l lang, r plugin.UIRequest) (ui.Reply, bool, error) {
	key, _ := r.Args["key"].(string)
	stamp, _ := r.Args["stamp"].(string)
	switch r.Action {
	case "unnotice":
		err := b.Desk.Change(ctx, func(s *issue.Settings) error {
			if v, ok := subscription.Find(*s, key); !ok || stamp != "" && stamp != subscription.Stamp(v) {
				return notice.ErrChanged
			}
			subscription.Stop(s, key)
			return nil
		})
		if err != nil {
			return l.noticeError(err), true, nil
		}
		out := ui.Reply{Toast: &ui.Toast{Text: l.t("通知已停止", "Notices stopped", "通知を停止しました"), Tone: ui.Mint}, Reload: true}
		if r.Route.Path == "/notices/detail" {
			out.To = "/notices"
		}
		return out, true, nil
	case "bind", "notice":
		out, err := b.saveNotice(ctx, l, r, key, stamp)
		return out, true, err
	case "notice-preview", "notice-test", "notice-resend":
		return b.deliver(ctx, l, r, key), true, nil
	}
	return ui.Reply{}, false, nil
}

func (b *Board) saveNotice(ctx context.Context, l lang, r plugin.UIRequest, key, stamp string) (ui.Reply, error) {
	bind := r.Action == "bind"
	wanted, _ := r.Form["room"].(string)
	repo, _ := r.Form["repo"].(string)
	if key != "" {
		set, err := b.Desk.Settings(ctx)
		if err != nil {
			return ui.Reply{}, err
		}
		v, ok := subscription.Find(set, key)
		if !ok || stamp != subscription.Stamp(v) {
			return l.noticeError(notice.ErrChanged), nil
		}
		wanted, repo = issue.Key(v.Room), v.Repo
	}
	hour := -1
	var on []string
	if !bind {
		text, _ := r.Form["digest"].(string)
		if h, err := strconv.Atoi(text); err == nil && h >= 0 && h < 24 {
			hour = h
		}
		chosen := many(r.Form["on"])
		for _, k := range kinds {
			if slices.Contains(chosen, k) {
				on = append(on, k)
			}
		}
		if len(on) == 0 && hour < 0 {
			return ui.Reply{Errors: map[string]string{"on": l.t("至少选一样，或者选个发简报的时间", "Choose at least one, or a time for the digest", "一つ以上選ぶか、まとめの時刻を選んでください")}}, nil
		}
	}
	rooms, err := b.destinations(ctx, bind)
	if err != nil {
		return l.noticeError(err), nil
	}
	i := slices.IndexFunc(rooms, func(v plugin.ChatRoom) bool { return issue.Key(v.RoomRef) == wanted })
	if i < 0 {
		if key != "" {
			return l.noticeError(notice.ErrChanged), nil
		}
		return ui.Reply{Errors: map[string]string{"room": l.t("请选择机器人当前能访问的聊天", "Choose a chat the bot can access", "ボットがアクセスできるチャットを選んでください")}}, nil
	}
	now, version := b.Desk.Now(), rand.Text()
	change := b.Desk.Change
	if bind {
		change = b.Docs.Change
	}
	target := subscription.Key(issue.Notice{Room: rooms[i].RoomRef, Repo: repo})
	create, _ := r.Args["create"].(bool)
	already := errors.New("already subscribed")
	err = change(ctx, func(s *issue.Settings) error {
		v, found := subscription.Find(*s, target)
		if key != "" && (!found || stamp != subscription.Stamp(v)) {
			return notice.ErrChanged
		}
		if !bind && create && found {
			return already
		}
		return subscription.Save(s, rooms[i], repo, on, hour, bind, now, version)
	})
	switch {
	case errors.Is(err, already):
		return ui.Reply{To: detailPath(target), Toast: &ui.Toast{Text: l.t("已订阅，请在这里调整通知", "Already subscribed. Edit this subscription here.", "購読済みです。こちらで変更してください。")}}, nil
	case errors.Is(err, subscription.ErrRepository):
		return ui.Reply{Errors: map[string]string{"repo": l.gone()}}, nil
	case err != nil:
		return l.noticeError(err), nil
	}
	out := ui.Reply{Toast: &ui.Toast{Text: l.t("保存了", "Saved", "保存しました"), Tone: ui.Mint}, Reload: true}
	if bind {
		out.Toast.Text = l.t("已绑定群", "Chat linked", "グループを連携しました")
		return out, nil
	}
	if key == "" {
		out.To = detailPath(target)
	} else {
		out.Close = "edit-notice"
	}
	if b.Notice.Arrange(ctx) != nil {
		out.Toast = &ui.Toast{Tone: ui.Lemon, Text: l.t("已保存。", "Saved. ", "保存しました。") + l.inactive()}
	}
	return out, nil
}
