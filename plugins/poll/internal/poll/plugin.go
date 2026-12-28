package poll

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/VOD-Studio/mofubot-plugins/internal/activity"
	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

const (
	maxOptions = 10
	maxVoters  = 500
	pollUsage  = "用法：/poll 问题 选项1 选项2；文字中有空格时用 | 分隔，如 /poll 周末去哪 | 去爬山 | 看电影。"
)

type poll struct {
	Question string         `json:"question"`
	Creator  string         `json:"creator"`
	Options  []string       `json:"options"`
	Ballots  map[string]int `json:"ballots"`
}

type pollResult struct {
	Question  string   `json:"question"`
	Options   []string `json:"options"`
	Counts    []int    `json:"counts"`
	Cancelled bool     `json:"cancelled,omitempty"`
}

type pollState struct {
	Active *poll       `json:"active,omitempty"`
	Latest *pollResult `json:"latest,omitempty"`
}

type pollPlugin struct {
	store activity.Store[pollState]
}

func New() *plugin.Plugin { return newPlugin() }

func newPlugin() *plugin.Plugin {
	p := &pollPlugin{}
	return &plugin.Plugin{
		Init: func(_ context.Context, _ *plugin.Host, in plugin.InitializeParams) error {
			p.store.Dir = in.DataDir
			return nil
		},
		Commands: []plugin.Command{
			{CommandInfo: plugin.CommandInfo{Name: "poll", Description: "Start a poll: /poll question option1 option2. Without arguments, show the current one", Locales: map[string]string{"zh": "发起群投票：/poll 问题 选项1 选项2；不带参数查看", "ja": "投票を始める：/poll 質問 選択肢1 選択肢2。何も書かなければ今の投票を表示"}}, Run: p.openOrShow},
			{CommandInfo: plugin.CommandInfo{Name: "vote", Description: "Vote in the current poll: /vote number", Locales: map[string]string{"zh": "给当前群投票投一票：/vote 序号", "ja": "今の投票に一票：/vote 番号"}}, Run: p.vote},
			{CommandInfo: plugin.CommandInfo{Name: "endpoll", Description: "End the poll and announce the result", Locales: map[string]string{"zh": "结束当前群投票并公布计票结果", "ja": "投票を締め切って結果を発表"}}, Run: p.finish(false)},
			{CommandInfo: plugin.CommandInfo{Name: "cancelpoll", Description: "Cancel the current poll", Locales: map[string]string{"zh": "取消当前群投票", "ja": "今の投票を取り消す"}}, Run: p.finish(true)},
		},
		Tools: []plugin.Tool{{
			ToolInfo: plugin.ToolInfo{Name: "poll_status", Title: "Check the poll", Locales: map[string]string{"zh": "查看群投票", "ja": "投票を確認"}, Description: "查看当前聊天室的投票进度和最近一次结果，不查看个人选票。", ReadOnly: true},
			Run: func(_ context.Context, _ json.RawMessage, scope plugin.Scope) (plugin.Result, error) {
				return p.show(scope)
			},
		}},
	}
}

func (p *pollPlugin) do(scope plugin.Scope, write bool, f func(*pollState) (string, bool, error)) (plugin.Result, error) {
	if !scope.Room {
		return plugin.Result{}, errors.New("投票只能在聊天室里使用。")
	}
	if write && (len(scope.Speaker) > 512 || strings.TrimSpace(scope.Speaker) == "" || strings.IndexFunc(scope.Speaker, unicode.IsControl) >= 0) {
		return plugin.Result{}, errors.New("无法确认你的身份，不能操作投票。")
	}
	return p.store.Do(scope, f)
}

func (p *pollPlugin) openOrShow(_ context.Context, args string, scope plugin.Scope) (plugin.Result, error) {
	if len(args) > 4096 {
		return plugin.Result{}, errors.New("投票内容太长。")
	}
	if strings.TrimSpace(args) == "" {
		return p.show(scope)
	}
	question, options, err := parsePoll(args)
	if err != nil {
		return plugin.Result{}, err
	}
	return p.do(scope, true, func(state *pollState) (string, bool, error) {
		if state.Active != nil {
			return "本群已有进行中的投票，先用 /poll 查看。", false, nil
		}
		state.Active = &poll{Question: question, Creator: scope.Speaker, Options: options, Ballots: make(map[string]int)}
		return state.Active.tally(false).describe("投票已发起") + "\n用 /vote 序号 投票，每人一票。发起人或站点管理员可以 /endpoll 或 /cancelpoll。", true, nil
	})
}

func (p *pollPlugin) show(scope plugin.Scope) (plugin.Result, error) {
	return p.do(scope, false, func(state *pollState) (string, bool, error) {
		text := "本群没有进行中的投票。"
		if state.Active != nil {
			text = state.Active.tally(false).describe("投票进行中") + "\n用 /vote 序号 投票。"
		}
		if state.Latest != nil {
			text += "\n\n" + state.Latest.describe("最近一次投票")
		}
		return text, false, nil
	})
}

func (p *pollPlugin) vote(_ context.Context, args string, scope plugin.Scope) (plugin.Result, error) {
	args = strings.TrimSpace(args)
	if len(args) > 2 {
		return plugin.Result{}, errors.New("用法：/vote 序号；用 /poll 查看选项。")
	}
	number, err := strconv.ParseUint(args, 10, 8)
	if err != nil || number == 0 || number > maxOptions {
		return plugin.Result{}, errors.New("用法：/vote 序号；用 /poll 查看选项。")
	}
	return p.do(scope, true, func(state *pollState) (string, bool, error) {
		active := state.Active
		switch {
		case active == nil:
			return "本群没有进行中的投票。", false, nil
		case int(number) > len(active.Options):
			return fmt.Sprintf("请选择 1 到 %d 之间的序号。", len(active.Options)), false, nil
		}
		if _, exists := active.Ballots[scope.Speaker]; exists {
			return "你已经投过票，每人只能投一次。", false, nil
		}
		if len(active.Ballots) >= maxVoters {
			return fmt.Sprintf("已达到每场 %d 人的投票上限。", maxVoters), false, nil
		}
		active.Ballots[scope.Speaker] = int(number) - 1
		return "投票已记录。", true, nil
	})
}

func (p *pollPlugin) finish(cancel bool) func(context.Context, string, plugin.Scope) (plugin.Result, error) {
	return func(_ context.Context, args string, scope plugin.Scope) (plugin.Result, error) {
		if strings.TrimSpace(args) != "" {
			return plugin.Result{}, errors.New("结束或取消投票的命令不需要参数。")
		}
		return p.do(scope, true, func(state *pollState) (string, bool, error) {
			active := state.Active
			if active == nil {
				return "本群没有进行中的投票。用 /poll 查看最近结果。", false, nil
			}
			if !scope.Admin && active.Creator != scope.Speaker {
				return "只有发起人或站点管理员可以结束或取消本次投票。", false, nil
			}
			result := active.tally(cancel)
			state.Active, state.Latest = nil, &result
			return result.describe("投票结果"), true, nil
		})
	}
}

func parsePoll(args string) (string, []string, error) {
	parts := strings.FieldsSeq(args)
	if strings.Contains(args, "|") {
		parts = strings.SplitSeq(args, "|")
	}
	var question string
	var options []string
	for part := range parts {
		part = strings.TrimSpace(part)
		if question == "" {
			if !validLabel(part, 120) {
				return "", nil, errors.New("投票问题必须为 1 到 120 字，且不能换行或包含控制字符。")
			}
			question = part
			continue
		}
		if len(options) == maxOptions || !validLabel(part, 60) {
			return "", nil, fmt.Errorf("最多设置 %d 个选项，每项须为 1 到 60 字，且不能换行或包含控制字符。", maxOptions)
		}
		for _, option := range options {
			if option == part {
				return "", nil, errors.New("投票选项不能重复。")
			}
		}
		options = append(options, part)
	}
	if len(options) < 2 {
		return "", nil, errors.New(pollUsage)
	}
	return question, options, nil
}

func validLabel(text string, limit int) bool {
	return text != "" && utf8.RuneCountInString(text) <= limit && strings.IndexFunc(text, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029'
	}) < 0
}

func (p *poll) tally(cancelled bool) pollResult {
	if cancelled {
		return pollResult{Question: p.Question, Cancelled: true}
	}
	result := pollResult{Question: p.Question, Options: p.Options, Counts: make([]int, len(p.Options))}
	for _, i := range p.Ballots {
		result.Counts[i]++
	}
	return result
}

func (r pollResult) describe(heading string) string {
	if r.Cancelled {
		return fmt.Sprintf("%s：「%s」已取消，未公布计票结果。", heading, r.Question)
	}
	var out strings.Builder
	fmt.Fprintf(&out, "%s：「%s」", heading, r.Question)
	total := 0
	for i, option := range r.Options {
		fmt.Fprintf(&out, "\n%d. %s：%d 票", i+1, option, r.Counts[i])
		total += r.Counts[i]
	}
	fmt.Fprintf(&out, "\n共 %d 票。", total)
	return out.String()
}
