package raffle

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/VOD-Studio/mofubot-plugins/internal/activity"
	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

const maxEntrants = 500

type raffle struct {
	Title   string         `json:"title"`
	Creator string         `json:"creator"`
	Tickets map[string]int `json:"tickets"`
	// Names 按票号顺序排列；票号从 1 开始，展示不依赖账号标识。
	Names []string `json:"names"`
}

type raffleResult struct {
	Title      string `json:"title"`
	Entrants   int    `json:"entrants"`
	Ticket     int    `json:"ticket,omitempty"` // 0 表示已取消
	WinnerName string `json:"winner_name,omitempty"`
}

type raffleState struct {
	Active *raffle       `json:"active,omitempty"`
	Latest *raffleResult `json:"latest,omitempty"`
}

type rafflePlugin struct {
	store activity.Store[raffleState]
}

func New() *plugin.Plugin { return newPlugin() }

func newPlugin() *plugin.Plugin {
	p := &rafflePlugin{}
	return &plugin.Plugin{
		Init: func(_ context.Context, _ *plugin.Host, in plugin.InitializeParams) error {
			p.store.Dir = in.DataDir
			return nil
		},
		Commands: []plugin.Command{
			{CommandInfo: plugin.CommandInfo{Name: "raffle", Description: "Start a raffle: /raffle name. Without arguments, show the current one", Locales: map[string]string{"zh": "发起群抽奖：/raffle 名称；不带参数查看", "ja": "抽選を始める：/raffle 名前。何も書かなければ今の抽選を表示"}}, Run: p.openOrShow},
			{CommandInfo: plugin.CommandInfo{Name: "join", Description: "Join the raffle and get a ticket number", Locales: map[string]string{"zh": "加入当前群抽奖，领取一个票号", "ja": "抽選に参加して番号をもらう"}}, Run: p.join},
			{CommandInfo: plugin.CommandInfo{Name: "pickwinner", Description: "Draw one winner at random", Locales: map[string]string{"zh": "从当前群抽奖的参与者中随机抽出一位中奖者", "ja": "参加者から当選者を一人選ぶ"}}, Run: p.finish(false)},
			{CommandInfo: plugin.CommandInfo{Name: "cancelraffle", Description: "Cancel the current raffle", Locales: map[string]string{"zh": "取消当前群抽奖", "ja": "今の抽選を取り消す"}}, Run: p.finish(true)},
		},
		Tools: []plugin.Tool{{
			ToolInfo: plugin.ToolInfo{Name: "raffle_status", Title: "Check the raffle", Locales: map[string]string{"zh": "查看群抽奖", "ja": "抽選を確認"}, Description: "查看当前聊天室的抽奖人数和最近一次结果，不查看参加者名单。", ReadOnly: true},
			Run: func(_ context.Context, _ json.RawMessage, scope plugin.Scope) (plugin.Result, error) {
				return p.show(scope)
			},
		}},
	}
}

func (p *rafflePlugin) do(scope plugin.Scope, write bool, f func(*raffleState) (string, bool, error)) (plugin.Result, error) {
	if !scope.Room {
		return plugin.Result{}, errors.New("抽奖只能在聊天室里使用。")
	}
	if write && (len(scope.Speaker) > 512 || strings.TrimSpace(scope.Speaker) == "" || strings.IndexFunc(scope.Speaker, unicode.IsControl) >= 0) {
		return plugin.Result{}, errors.New("无法确认你的身份，不能操作抽奖。")
	}
	return p.store.Do(scope, f)
}

func (p *rafflePlugin) openOrShow(_ context.Context, args string, scope plugin.Scope) (plugin.Result, error) {
	if len(args) > 4096 {
		return plugin.Result{}, errors.New("抽奖名称太长。")
	}
	title := strings.TrimSpace(args)
	if title == "" {
		return p.show(scope)
	}
	if !validLabel(title, 120) {
		return plugin.Result{}, errors.New("抽奖名称不能超过 120 字，不能换行或包含控制字符。")
	}
	return p.do(scope, true, func(state *raffleState) (string, bool, error) {
		if state.Active != nil {
			return "本群已有进行中的抽奖，先用 /raffle 查看。", false, nil
		}
		state.Active = &raffle{Title: title, Creator: scope.Speaker, Tickets: make(map[string]int)}
		return fmt.Sprintf("抽奖已发起：「%s」\n用 /join 领取票号，每人一份。发起人或站点管理员可以 /pickwinner 或 /cancelraffle。", title), true, nil
	})
}

func (p *rafflePlugin) show(scope plugin.Scope) (plugin.Result, error) {
	return p.do(scope, false, func(state *raffleState) (string, bool, error) {
		text := "本群没有进行中的抽奖。"
		if a := state.Active; a != nil {
			text = fmt.Sprintf("抽奖进行中：「%s」，已有 %d 人参加。\n用 /join 领取票号。", a.Title, len(a.Names))
		}
		if state.Latest != nil {
			text += "\n\n" + state.Latest.describe("最近一次抽奖")
		}
		return text, false, nil
	})
}

func (p *rafflePlugin) join(_ context.Context, args string, scope plugin.Scope) (plugin.Result, error) {
	if strings.TrimSpace(args) != "" {
		return plugin.Result{}, errors.New("用法：/join，不需要参数。")
	}
	return p.do(scope, true, func(state *raffleState) (string, bool, error) {
		active := state.Active
		if active == nil {
			return "本群没有进行中的抽奖。", false, nil
		}
		if ticket, exists := active.Tickets[scope.Speaker]; exists {
			return fmt.Sprintf("你已参加本次抽奖，票号 #%d，每人只有一份。", ticket), false, nil
		}
		if len(active.Names) >= maxEntrants {
			return fmt.Sprintf("已达到每场 %d 人的抽奖上限。", maxEntrants), false, nil
		}
		active.Names = append(active.Names, displayName(scope))
		ticket := len(active.Names)
		active.Tickets[scope.Speaker] = ticket
		return fmt.Sprintf("参加成功，票号 #%d。", ticket), true, nil
	})
}

func (p *rafflePlugin) finish(cancel bool) func(context.Context, string, plugin.Scope) (plugin.Result, error) {
	return func(_ context.Context, args string, scope plugin.Scope) (plugin.Result, error) {
		if strings.TrimSpace(args) != "" {
			return plugin.Result{}, errors.New("开奖或取消抽奖的命令不需要参数。")
		}
		return p.do(scope, true, func(state *raffleState) (string, bool, error) {
			active := state.Active
			if active == nil {
				text := "本群没有进行中的抽奖。"
				if state.Latest != nil {
					text += "\n" + state.Latest.describe("最近一次抽奖")
				}
				return text, false, nil
			}
			if !scope.Admin && active.Creator != scope.Speaker {
				return "只有发起人或站点管理员可以开奖或取消本次抽奖。", false, nil
			}
			result := raffleResult{Title: active.Title, Entrants: len(active.Names)}
			if !cancel {
				if result.Entrants == 0 {
					return "还没有人参加，不能开奖。可以等人 /join 或用 /cancelraffle 取消。", false, nil
				}
				index, err := rand.Int(rand.Reader, big.NewInt(int64(result.Entrants)))
				if err != nil {
					return "", false, errors.New("这次没有成功开奖，请稍后再试。")
				}
				winner := int(index.Int64())
				result.Ticket, result.WinnerName = winner+1, active.Names[winner]
			}
			state.Active, state.Latest = nil, &result
			return result.describe("抽奖结果"), true, nil
		})
	}
}

func (r raffleResult) describe(heading string) string {
	if r.Ticket == 0 {
		return fmt.Sprintf("%s：「%s」已取消（%d 人参加）。", heading, r.Title, r.Entrants)
	}
	text := fmt.Sprintf("%s：「%s」共 %d 人参加，中奖票号 #%d", heading, r.Title, r.Entrants, r.Ticket)
	if r.WinnerName != "" {
		text += "（" + r.WinnerName + "）"
	}
	return text + "。"
}

func validLabel(text string, limit int) bool {
	return text != "" && utf8.RuneCountInString(text) <= limit && strings.IndexFunc(text, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029'
	}) < 0
}

func displayName(scope plugin.Scope) string {
	name := strings.TrimSpace(scope.UserName)
	_, raw, _ := strings.Cut(scope.Speaker, ":")
	if !validLabel(name, 100) || name == scope.Speaker || name == raw || name == scope.Owner || name == scope.SiteID {
		return ""
	}
	return name
}
