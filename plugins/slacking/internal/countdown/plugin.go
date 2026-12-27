package countdown

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

func New() *plugin.Plugin {
	var closingTime time.Time
	return &plugin.Plugin{
		Init: func(_ context.Context, _ *plugin.Host, p plugin.InitializeParams) error {
			var err error
			closingTime, err = parseClosingTime(p.Config["off_time"])
			return err
		},
		Commands: []plugin.Command{{
			CommandInfo: plugin.CommandInfo{Name: "slacking", Description: "查看下班、周末和节假日倒计时。"},
			Run: func(_ context.Context, args string, _ plugin.Scope) (plugin.Result, error) {
				if strings.TrimSpace(args) != "" {
					return plugin.Result{}, errors.New("用法：/slacking，不需要参数。")
				}
				return describeCountdowns(time.Now(), closingTime), nil
			},
		}},
		Tools: []plugin.Tool{{
			ToolInfo: plugin.ToolInfo{
				Name: "slacking_countdown", Title: "查询摸鱼倒计时", ReadOnly: true,
				Description: "按北京时间查询今天是否上班、距离设定下班时刻多久、什么时候到不用补班的周末及下一段已收录的中国大陆假期。",
			},
			Run: func(_ context.Context, _ json.RawMessage, _ plugin.Scope) (plugin.Result, error) {
				return describeCountdowns(time.Now(), closingTime), nil
			},
		}},
	}
}
