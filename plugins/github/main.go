package main

import (
	"context"
	"errors"
	"log/slog"
	"time"
	_ "time/tzdata" // 精简镜像也需要完整时区表

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/board"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/docs"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/follow"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/notice"
)

func main() { newPlugin(&issue.Desk{}, &follow.Follow{}, &docs.Library{}).Serve() }

// newPlugin 装配插件。desk 里已经有 GitHub 时用它，测试用来换成假的。
func newPlugin(desk *issue.Desk, track *follow.Follow, shelf *docs.Library) *plugin.Plugin {
	track.Desk, shelf.Desk = desk, desk
	news := &notice.Notice{Desk: desk}
	page := &board.Board{Desk: desk, Follow: track, Notice: news, Docs: shelf}
	return &plugin.Plugin{
		Init: func(_ context.Context, h *plugin.Host, p plugin.InitializeParams) error {
			if p.DataDir == "" {
				return errors.New("缺少插件数据目录")
			}
			name, _ := p.Config["timezone"].(string)
			if name == "" {
				name = "Asia/Shanghai"
			}
			zone, err := time.LoadLocation(name)
			if err != nil {
				return errors.New("时区不正确，请填写 Asia/Shanghai 这样的名称")
			}
			if token, _ := p.Config["token"].(string); desk.GitHub == nil {
				desk.GitHub = gh.New(token)
			}
			page.Zone = zone
			track.Init(h)
			news.Init(h, zone)
			if err := shelf.Init(h, p.DataDir); err != nil {
				return err
			}
			return desk.Init(h, p.DataDir, zone)
		},
		Commands: []plugin.Command{{
			CommandInfo: plugin.CommandInfo{
				Name: "issue", Description: "Turn a chat message into a GitHub issue draft: reply to it with /issue",
				Locales: map[string]string{"zh": "把群里的反馈整理成 GitHub issue，回复那条消息发 /issue", "ja": "グループの報告を GitHub の issue にまとめます。メッセージに /issue と返信"},
			},
			Run: func(ctx context.Context, args string, s plugin.Scope) (plugin.Result, error) {
				arrange(ctx, track)
				return desk.Command(ctx, args, s)
			},
		}, {
			CommandInfo: plugin.CommandInfo{
				Name: "issues", Description: "Browse and search GitHub issues, or open one by number",
				Locales: map[string]string{"zh": "查看和搜索 GitHub issue，/issues 12 看 #12", "ja": "GitHub の issue を一覧、検索します。/issues 12 で #12 を表示"},
			},
			Run: func(ctx context.Context, args string, s plugin.Scope) (plugin.Result, error) {
				arrange(ctx, track)
				return track.Command(ctx, args, s)
			},
		}, {
			CommandInfo: plugin.CommandInfo{
				Name: "docs", Description: "Answer a question from the repository's README, docs, wiki and release notes, with sources",
				Locales: map[string]string{"zh": "从仓库的说明、文档、Wiki 和发布说明里找答案，并注明出处", "ja": "リポジトリの README、文書、Wiki、リリースノートから出典付きで答えます"},
			},
			Run: shelf.Command,
		}, {
			CommandInfo: plugin.CommandInfo{
				Name: "download", Description: "Get the latest stable and pre-release download links from GitHub Releases",
				Locales: map[string]string{"zh": "查看最新正式版和测试版安装包下载，可加 stable 或 beta", "ja": "GitHub Releases から最新の正式版・テスト版のダウンロードリンクを取得します"},
			},
			Run: news.DownloadCommand,
		}},
		Tools: append(track.Tools(), shelf.Tool()),
		Message: func(ctx context.Context, p plugin.MessageParams) (plugin.MessageResult, error) {
			if out, err := desk.Message(ctx, p); err != nil || out.Handled {
				return out, err
			}
			return track.Message(ctx, p)
		},
		Press: func(ctx context.Context, p plugin.PressParams) (plugin.PressResult, error) {
			if out, ok, err := track.Press(ctx, p); ok {
				return out, err
			}
			return desk.Press(ctx, p)
		},
		OnSchedule: func(ctx context.Context, p plugin.ScheduleFireParams) error {
			switch p.ID {
			case follow.ScheduleID:
				return track.Check(ctx)
			case notice.ScheduleID:
				return news.Check(ctx)
			}
			return nil
		},
		UI:     []plugin.UIHandler{page.Handler()},
		Health: desk.Health,
	}
}

// arrange 登记定时任务。Init 里还不能请求 MofuBot，所以等到第一次用的时候。没有给权限时不影响别的。
func arrange(ctx context.Context, track *follow.Follow) {
	if err := track.Arrange(ctx); err != nil {
		slog.Info("没有登记定时任务，issue 有进展时不会告诉反馈的人", "error", err)
	}
}
