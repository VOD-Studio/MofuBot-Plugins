package board

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/ui"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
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
	}
	return l.t("主分支的检查失败和恢复", "Checks failing or recovering on the default branch", "既定ブランチの CI の失敗と復旧")
}

func (l lang) gone() string {
	return l.t("这个仓库已经去掉了", "This repository was removed", "このリポジトリは削除されています")
}

// noticeID 用在列表和操作里。
func noticeID(v issue.Notice) string { return issue.Key(v.Room) + "|" + v.Repo }

func (b *Board) notices(ctx context.Context, l lang) (ui.Nodes, error) {
	set, err := b.Desk.Settings(ctx)
	if err != nil {
		return nil, err
	}
	out := ui.Nodes{ui.Text{Style: "note", Text: l.t("每 5 分钟检查一次仓库。仅推送订阅后的动态，不补发历史版本。", "Repositories are checked every 5 minutes. Only events published after subscription are sent.", "5 分ごとに確認し、購読開始後の更新のみを通知します。")}}
	if b.Notice.Arrange(ctx) != nil {
		out = append(out, ui.Container{Surface: "card", Tone: ui.Lemon, Children: ui.Nodes{ui.Text{Text: l.unscheduled()}}})
	}
	rows := make([]ui.ListItem, 0, len(set.Notices))
	actions := map[string]bool{}
	for _, v := range set.Notices {
		var what []string
		for _, k := range v.On {
			what = append(what, l.event(k))
			if k == issue.OnFailure {
				denied, known := actions[v.Repo]
				if !known {
					denied, err = b.Notice.ActionsDenied(ctx, v.Repo)
					if err != nil {
						return nil, err
					}
					actions[v.Repo] = denied
				}
				if denied {
					what = append(what, l.t("无法读取 GitHub Actions，请检查令牌的 Actions 读取权限", "Cannot read GitHub Actions. Check the token's Actions read access.", "GitHub Actions を読み取れません。トークンの Actions 読み取り権限を確認してください。"))
				}
			}
		}
		if v.Digest >= 0 {
			what = append(what, fmt.Sprintf(l.t("每天 %d 点的简报", "Digest at %d:00", "毎日 %d 時のまとめ"), v.Digest))
		}
		rows = append(rows, ui.ListItem{Key: noticeID(v), Title: v.Name + " ← " + v.Repo, Text: strings.Join(what, l.t("、", ", ", "、")), Menu: []ui.MenuItem{
			{Label: l.t("不再发", "Stop", "やめる"), Danger: true, Action: ui.Action{Do: "unnotice", Args: map[string]any{"key": noticeID(v)}}},
		}})
	}
	out = append(out, ui.List{ID: "notices", Items: rows, Empty: ui.Nodes{ui.Text{Tone: ui.Muted, Text: l.t("还没有通知。", "No notices yet.", "まだ通知はありません。")}}},
		ui.Heading{Level: 3, Text: l.t("新增或更新订阅", "Add or update a subscription", "購読の追加・更新")})
	rooms, err := b.Desk.Rooms(ctx)
	switch {
	case err != nil:
		return append(out, ui.Failed{Title: l.t("没有取到群", "Couldn't list the chats", "グループを取得できませんでした"), Text: l.fail(err)}), nil
	case len(rooms) == 0 || len(set.Repos) == 0:
		return append(out, ui.Text{Tone: ui.Muted, Text: l.t("先接上仓库，并把机器人加进群。想发给自己，就先私聊机器人说句话。", "Connect a repository and add the bot to a chat first. To get notices yourself, send the bot a private message.", "先にリポジトリをつなぎ、ボットをグループに入れてください。自分に送るには、先にボットに個別メッセージを送ります。")}), nil
	}
	places, repos, events, hours := []ui.Option{}, []ui.Option{}, []ui.Option{}, []ui.Option{{Value: "-1", Label: l.t("不发", "Off", "送らない")}}
	for _, r := range rooms {
		name := r.Name
		if r.Direct {
			name += l.t("（私聊）", " (private)", "（個別）")
		}
		places = append(places, ui.Option{Value: issue.Key(r.RoomRef), Label: name})
	}
	for _, r := range set.Repos {
		repos = append(repos, ui.Option{Value: r, Label: r})
	}
	for _, k := range kinds {
		events = append(events, ui.Option{Value: k, Label: l.event(k)})
	}
	for h := range 24 {
		hours = append(hours, ui.Option{Value: strconv.Itoa(h), Label: fmt.Sprintf("%02d:00", h)})
	}
	return append(out, ui.Form{ID: "notice", Submit: &ui.Action{Do: "notice"}, Children: ui.Nodes{
		ui.Field{Key: "room", Kind: "select", Label: l.t("发到", "Send to", "送り先"), Options: places, Value: places[0].Value, Required: true},
		ui.Field{Key: "repo", Kind: "select", Label: l.t("仓库", "Repository", "リポジトリ"), Options: repos, Value: repos[0].Value, Required: true},
		ui.Field{
			Key: "on", Kind: "multi", Label: l.t("订阅内容", "Events", "通知内容"), Options: events, Value: []string{issue.OnRelease},
			Help: l.t("版本发布后推送版本号、更新日志和下载页面。正式版与测试版可分别订阅，草稿不推送。", "Published releases include the version, notes and download page. Subscribe to stable and pre-releases separately. Drafts are excluded.", "公開後にバージョン、更新内容、ダウンロードページを通知します。正式版とテスト版は個別に選択でき、下書きは通知しません。"),
		},
		ui.Field{
			Key: "digest", Kind: "select", Label: l.t("每天的简报", "Daily digest", "毎日のまとめ"), Options: hours, Value: "-1", Required: true,
			Help: l.t("说前一天新开、解决的 issue，新开、合并的 PR 和发布的版本。没有动静的那天不发。", "Issues opened and resolved, pull requests opened and merged, and releases of the day before. Quiet days are skipped.", "前日に作成、解決された issue、作成、マージされた PR、リリースをまとめます。動きのない日は送りません。"),
		},
		ui.Button{ID: "notice-save", Label: l.t("保存", "Save", "保存"), Look: "primary", Action: ui.Action{Do: "notice", Form: "notice"}},
	}}), nil
}

func (b *Board) actNotice(ctx context.Context, l lang, r plugin.UIRequest) (out ui.Reply, ok bool, err error) {
	done := ui.Reply{Toast: &ui.Toast{Text: l.t("保存了", "Saved", "保存しました"), Tone: ui.Mint}, Reload: true}
	switch r.Action {
	case "unnotice":
		key, _ := r.Args["key"].(string)
		return done, true, b.Desk.Change(ctx, func(s *issue.Settings) error {
			s.Notices = slices.DeleteFunc(s.Notices, func(v issue.Notice) bool { return noticeID(v) == key })
			return nil
		})
	case "notice":
		wanted, _ := r.Form["room"].(string)
		repo, _ := r.Form["repo"].(string)
		hour, _ := r.Form["digest"].(string)
		v := issue.Notice{Repo: repo, Digest: -1}
		if h, err := strconv.Atoi(hour); err == nil && h >= 0 && h < 24 {
			v.Digest = h
		}
		for _, k := range kinds {
			if slices.Contains(many(r.Form["on"]), k) {
				v.On = append(v.On, k)
			}
		}
		if len(v.On) == 0 && v.Digest < 0 {
			return ui.Reply{Errors: map[string]string{"on": l.t("至少选一样，或者选个发简报的时间", "Choose at least one, or a time for the digest", "一つ以上選ぶか、まとめの時刻を選んでください")}}, true, nil
		}
		rooms, err := b.Desk.Rooms(ctx)
		if err != nil {
			return out, true, err
		}
		i := slices.IndexFunc(rooms, func(x plugin.ChatRoom) bool { return issue.Key(x.RoomRef) == wanted })
		if i < 0 {
			return ui.Reply{Errors: map[string]string{"room": l.t("机器人已经不在这里了", "The bot is no longer there", "ボットはもうそこにいません")}}, true, nil
		}
		v.Room, v.Name, v.Direct = rooms[i].RoomRef, rooms[i].Name, rooms[i].Direct
		now, version := b.Desk.Now(), rand.Text()
		return done, true, b.Desk.Change(ctx, func(s *issue.Settings) error {
			if !slices.Contains(s.Repos, v.Repo) {
				return errors.New(l.gone())
			}
			i := slices.IndexFunc(s.Notices, func(x issue.Notice) bool { return noticeID(x) == noticeID(v) })
			v.Since, v.Versions = map[string]time.Time{}, map[string]string{}
			record := func(kind string, wasOn bool) {
				if wasOn {
					v.Since[kind] = s.Notices[i].Since[kind]
					v.Versions[kind] = s.Notices[i].Versions[kind]
				} else {
					v.Since[kind], v.Versions[kind] = now, version
				}
			}
			for _, k := range v.On {
				record(k, i >= 0 && slices.Contains(s.Notices[i].On, k))
			}
			if v.Digest >= 0 {
				record(issue.OnDigest, i >= 0 && s.Notices[i].Digest >= 0)
			}
			if i >= 0 {
				s.Notices[i] = v
			} else {
				s.Notices = append(s.Notices, v)
			}
			return nil
		})
	}
	return out, false, nil
}
