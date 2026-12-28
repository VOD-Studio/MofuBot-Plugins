package main

import (
	"context"
	"errors"
	"time"
	_ "time/tzdata" // 精简镜像也需要完整时区表

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/board"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
)

func main() { newPlugin(&issue.Desk{}).Serve() }

// newPlugin 装配插件。desk 里已经有 GitHub 时用它，测试用来换成假的。
func newPlugin(desk *issue.Desk) *plugin.Plugin {
	page := &board.Board{Desk: desk}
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
			return desk.Init(h, p.DataDir, zone)
		},
		Commands: []plugin.Command{{
			CommandInfo: plugin.CommandInfo{
				Name: "issue", Description: "Turn a chat message into a GitHub issue draft: reply to it with /issue",
				Locales: map[string]string{"zh": "把群里的反馈整理成 GitHub issue，回复那条消息发 /issue", "ja": "グループの報告を GitHub の issue にまとめます。メッセージに /issue と返信"},
			},
			Run: desk.Command,
		}},
		Message: desk.Message,
		Press:   desk.Press,
		UI:      []plugin.UIHandler{page.Handler()},
		Health:  desk.Health,
	}
}
