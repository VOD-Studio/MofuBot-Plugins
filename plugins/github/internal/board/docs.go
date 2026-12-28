package board

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/ui"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/docs"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
)

func (b *Board) docs(ctx context.Context, l lang) (ui.Nodes, error) {
	set, err := b.Desk.Settings(ctx)
	if err != nil {
		return nil, err
	}
	out := ui.Nodes{ui.Text{Style: "note", Text: l.t("群里发 /docs 和问题，或直接问机器人，就从仓库的 README、文档、Wiki 和发布说明里找答案，并注明出处。文档里没有写的不会编。", "Send /docs with a question in a chat, or just ask the bot. It answers from the README, docs, wiki and release notes and names its sources. If the docs don't say, neither does it.", "グループで /docs と質問を送るか、ボットに直接聞くと、README、文書、Wiki、リリースノートから出典付きで答えます。書かれていないことは答えません。")}}
	rows := make([]ui.ListItem, 0, len(set.Repos))
	roomKeys := slices.Sorted(maps.Keys(set.Rooms))
	roomNames := map[string]string{}
	if len(roomKeys) > 0 {
		rooms, _ := b.Desk.Rooms(ctx)
		for _, r := range rooms {
			roomNames[issue.Key(r.RoomRef)] = r.Name
		}
	}
	for _, repo := range set.Repos {
		on, explicit := set.Answers[repo]
		on = !explicit || on
		row := ui.ListItem{Key: repo, Title: repo}
		toggle := ui.MenuItem{Label: l.t("打开", "Turn on", "オンにする"), Action: ui.Action{Do: "answers", Args: map[string]any{"repo": repo, "on": true}}}
		if on {
			toggle = ui.MenuItem{Label: l.t("关掉", "Turn off", "オフにする"), Action: ui.Action{Do: "answers", Args: map[string]any{"repo": repo, "on": false}}}
			row.Menu = append(row.Menu, ui.MenuItem{Label: l.t("重新读一遍", "Read again", "読み直す"), Action: ui.Action{Do: "reread", Args: map[string]any{"repo": repo}}})
		}
		row.Menu = append(row.Menu, toggle)
		if on {
			for _, room := range roomKeys {
				if slices.Contains(set.Rooms[room], repo) {
					row.Menu = append(row.Menu, privateDocsMenu(l, repo, room, roomNames[room], set.PrivateAnswers[repo][room] != 0))
				}
			}
		}
		index, reading, why := b.Docs.Status(ctx, repo)
		switch {
		case !on:
			row.Text = l.t("关着。打开后，私有仓库仍需按群授权", "Off. Private repositories still need chat-by-chat approval after enabling", "オフ。オンにしても、非公開リポジトリはグループごとの許可が必要です")
		case reading:
			row.Text = l.t("正在读…", "Reading…", "読み込み中…")
		case index == nil && why != nil:
			row.Text = l.fail(why)
		case index == nil:
			row.Text = l.t("还没有读，第一次有人问时会读", "Not read yet. It will be when someone asks", "まだ読んでいません。最初の質問のときに読みます")
		default:
			row.Text = fmt.Sprintf(l.t("%d 篇文档，%d 页 Wiki，%d 个版本，%s 读的", "%d documents, %d wiki pages, %d releases, read %s", "文書 %d 件、Wiki %d ページ、リリース %d 件、%s に読み込み"),
				index.Count(docs.File), index.Count(docs.Wiki), index.Count(docs.Release), index.At.In(b.Zone).Format("01-02 15:04"))
			if why != nil {
				row.Text += l.t("。上次更新没有成功：", ". The last update failed: ", "。前回の更新に失敗：") + l.fail(why)
			}
		}
		rows = append(rows, row)
	}
	return append(out, ui.List{ID: "docs", Items: rows, Empty: ui.Nodes{ui.Text{Tone: ui.Muted, Text: l.t("先到“仓库和群”里加一个仓库。", "Add a repository first.", "先にリポジトリを追加してください。")}}},
		ui.Text{Style: "note", Text: l.t("公开仓库可供绑定的群查询。私有仓库默认不可查，需对每个群单独授权。", "Linked chats can search public repositories. Private repositories require an explicit grant for each chat.", "紐付けたグループは公開リポジトリを検索できます。非公開リポジトリにはグループごとに明示的な許可が必要です。")},
		ui.Text{Style: "note", Text: l.t("一小时后有人再问时会自动更新。Wiki 只能读公开仓库的，并且要从首页或侧栏点得到。", "It updates by itself when someone asks after an hour. Wikis are read for public repositories only, and pages must be reachable from the home page or sidebar.", "1 時間たって質問があると自動で更新します。Wiki は公開リポジトリだけで、ホームかサイドバーからたどれるページに限ります。")}), nil
}

func privateDocsMenu(l lang, repo, room, name string, granted bool) ui.MenuItem {
	if name != "" {
		name += " · " + room
	} else {
		name = room
	}
	action := ui.Action{Do: "private_docs", Args: map[string]any{"repo": repo, "room": room, "on": !granted}}
	if granted {
		return ui.MenuItem{Label: fmt.Sprintf(l.t("撤销 %s 的私有文档授权", "Revoke private docs access for %s", "%s の非公開文書への許可を取り消す"), name), Action: action, Danger: true}
	}
	label := l.t("授权读取", "Grant access", "アクセスを許可")
	action.Confirm = &ui.Confirm{
		Title: fmt.Sprintf(l.t("允许 %s 查 %s 的私有文档？", "Allow %s to search private docs from %s?", "%s に %s の非公開文書の検索を許可しますか？"), name, repo),
		Text:  l.t("该群所有成员都能提问。相关的私有文档片段可能发送给模型，也可能出现在群回复里。", "Everyone in this chat can ask questions. Private excerpts may be sent to the model and appear in chat replies.", "このグループの全員が質問でき、該当する非公開文書の抜粋がモデルに送信されたり、グループへの回答に表示されたりすることがあります。"),
		Label: label,
	}
	return ui.MenuItem{Label: fmt.Sprintf(l.t("授权 %s 读取私有文档", "Grant private docs access to %s", "%s に非公開文書へのアクセスを許可"), name), Action: action}
}

func (b *Board) actDocs(ctx context.Context, l lang, r plugin.UIRequest) (out ui.Reply, ok bool, err error) {
	repo, _ := r.Args["repo"].(string)
	switch r.Action {
	case "answers":
		on, valid := r.Args["on"].(bool)
		if !valid {
			return out, true, errors.New(l.gone())
		}
		err = b.Docs.Change(ctx, func(s *issue.Settings) error {
			if !slices.Contains(s.Repos, repo) {
				return errors.New(l.gone())
			}
			if on {
				delete(s.Answers, repo)
			} else {
				if s.Answers == nil {
					s.Answers = map[string]bool{}
				}
				s.Answers[repo] = false
			}
			return nil
		})
		if err != nil {
			return out, true, err
		}
		if !on {
			return ui.Reply{Toast: &ui.Toast{Text: l.t("关掉了，读过的文档也删了", "Off, and the stored docs are deleted", "オフにして、保存した文書を削除しました"), Tone: ui.Mint}, Reload: true}, true, nil
		}
		return ui.Reply{Toast: &ui.Toast{Text: l.t("打开了", "Enabled", "オンにしました"), Tone: ui.Mint}, Reload: true}, true, nil
	case "private_docs":
		room, _ := r.Args["room"].(string)
		on, valid := r.Args["on"].(bool)
		if !valid {
			return out, true, errors.New(l.gone())
		}
		if err := b.Docs.Grant(ctx, repo, room, on); err != nil {
			return out, true, errors.New(l.fail(err))
		}
		return ui.Reply{Toast: &ui.Toast{Text: l.t("已更新私有文档授权", "Private docs access updated", "非公開文書への許可を更新しました"), Tone: ui.Mint}, Reload: true}, true, nil
	case "reread":
		if err := b.Docs.Read(ctx, repo); err != nil {
			return out, true, errors.New(l.fail(err))
		}
		return ui.Reply{Toast: &ui.Toast{Text: l.t("开始读了", "Reading", "読み込みを始めました"), Tone: ui.Mint}, Reload: true}, true, nil
	default:
		return out, false, nil
	}
}
