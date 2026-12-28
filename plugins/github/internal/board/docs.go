package board

import (
	"context"
	"errors"
	"fmt"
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
	var rows []ui.ListItem
	for _, repo := range set.Repos {
		on, err := b.Docs.Open(ctx, set, repo)
		row := ui.ListItem{Key: repo, Title: repo}
		toggle := ui.MenuItem{Label: l.t("打开", "Turn on", "オンにする"), Action: ui.Action{Do: "answers", Args: map[string]any{"repo": repo, "on": true}}}
		if on {
			toggle = ui.MenuItem{Label: l.t("关掉", "Turn off", "オフにする"), Action: ui.Action{Do: "answers", Args: map[string]any{"repo": repo, "on": false}}}
			row.Menu = append(row.Menu, ui.MenuItem{Label: l.t("重新读一遍", "Read again", "読み直す"), Action: ui.Action{Do: "reread", Args: map[string]any{"repo": repo}}})
		}
		row.Menu = append(row.Menu, toggle)
		index, why := b.Docs.Index(repo)
		switch {
		case err != nil:
			row.Text = l.fail(err)
		case !on:
			row.Text = l.t("关着。私有仓库默认不用来回答", "Off. Private repositories are off by default", "オフ。非公開リポジトリは既定でオフです")
		case b.Docs.Reading(repo):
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
		ui.Text{Style: "note", Text: l.t("一小时后有人再问时会自动更新。Wiki 只能读公开仓库的，并且要从首页或侧栏点得到。", "It updates by itself when someone asks after an hour. Wikis are read for public repositories only, and pages must be reachable from the home page or sidebar.", "1 時間たって質問があると自動で更新します。Wiki は公開リポジトリだけで、ホームかサイドバーからたどれるページに限ります。")}), nil
}

func (b *Board) actDocs(ctx context.Context, l lang, r plugin.UIRequest) (out ui.Reply, ok bool, err error) {
	repo, _ := r.Args["repo"].(string)
	switch r.Action {
	case "answers":
		on, _ := r.Args["on"].(bool)
		err = b.Desk.Change(ctx, func(s *issue.Settings) error {
			if !slices.Contains(s.Repos, repo) {
				return errors.New(l.gone())
			}
			if s.Answers == nil {
				s.Answers = map[string]bool{}
			}
			s.Answers[repo] = on
			return nil
		})
		if err != nil {
			return out, true, err
		}
		if !on {
			b.Docs.Forget(repo)
			return ui.Reply{Toast: &ui.Toast{Text: l.t("关掉了，读过的文档也删了", "Off, and the stored docs are deleted", "オフにして、保存した文書を削除しました"), Tone: ui.Mint}, Reload: true}, true, nil
		}
	case "reread":
		set, err := b.Desk.Settings(ctx)
		if err != nil {
			return out, true, err
		}
		if !slices.Contains(set.Repos, repo) {
			return out, true, errors.New(l.gone())
		}
	default:
		return out, false, nil
	}
	b.Docs.Read(ctx, repo)
	return ui.Reply{Toast: &ui.Toast{Text: l.t("开始读了", "Reading", "読み込みを始めました"), Tone: ui.Mint}, Reload: true}, true, nil
}
