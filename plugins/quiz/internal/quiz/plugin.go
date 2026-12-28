package quiz

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/VOD-Studio/mofubot-plugins/internal/activity"
	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

const (
	topicLimit   = 80
	searchLimit  = 20
	tokenSuffix  = 6
	questionLife = 10 * time.Minute
)

type challenge struct {
	search func(context.Context, plugin.HostSearchParams) ([]plugin.Hit, error)
	store  activity.Store[progress]
}

type progress struct {
	Round    uint64        `json:"round"`
	Answered uint64        `json:"answered"`
	Correct  uint64        `json:"correct"`
	Pending  *pendingRound `json:"pending,omitempty"`
}

type pendingRound struct {
	Token       string    `json:"token"`
	Topic       string    `json:"topic,omitempty"`
	Fingerprint [32]byte  `json:"fingerprint"`
	Options     int       `json:"options"`
	Correct     int       `json:"correct"`
	ExpiresAt   time.Time `json:"expires_at"`
}

func New() *plugin.Plugin {
	var q challenge
	return &plugin.Plugin{
		Init: func(_ context.Context, host *plugin.Host, params plugin.InitializeParams) error {
			q.search, q.store.Dir = host.Search, params.DataDir
			return nil
		},
		Commands: []plugin.Command{
			{CommandInfo: plugin.CommandInfo{Name: "quiz", Description: "Guess the title from this site's public posts: /quiz [topic]", Locales: map[string]string{"zh": "从本站公开内容出一道猜标题题，用法：/quiz [主题]", "ja": "サイトの公開記事からタイトル当てクイズ：/quiz [テーマ]"}}, Run: q.start},
			{CommandInfo: plugin.CommandInfo{Name: "answer", Description: "Submit the full option number shown with the question", Locales: map[string]string{"zh": "提交题目里显示的完整选项编号", "ja": "問題に書かれた番号をそのまま送って答える"}}, Run: q.answer},
		},
	}
}

func (q *challenge) start(ctx context.Context, args string, scope plugin.Scope) (plugin.Result, error) {
	scope, err := playerScope(scope)
	if err != nil {
		return plugin.Result{}, err
	}
	topic := strings.TrimSpace(args)
	if len(args) > topicLimit*utf8.UTFMax || utf8.RuneCountInString(topic) > topicLimit || topic != "" && !strings.ContainsFunc(topic, func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsDigit(r)
	}) {
		return plugin.Result{Text: "用法：/quiz [主题]。主题需要包含文字或数字，最多 80 字；也可以不填。"}, nil
	}
	hits, err := q.searchHits(ctx, scope.SiteID, topic)
	if err != nil {
		return plugin.Result{}, err
	}
	entries := candidates(hits)
	return q.store.Do(scope, func(p *progress) (string, bool, error) {
		if err := ctx.Err(); err != nil {
			return "", false, err
		}
		if p.Round == math.MaxUint64 {
			return "题号已用完，不能再出新题。", false, nil
		}
		number := p.Round + 1
		token := strconv.FormatUint(number, 36) + strings.ToLower(rand.Text()[:tokenSuffix])
		round, reply, ok := makeQuestion(entries, number, token)
		if !ok {
			return "暂时找不到足够的本站公开摘要来出题。可以换个主题，或直接用 /quiz。", false, nil
		}
		round.Topic, round.ExpiresAt = topic, time.Now().Add(questionLife)
		p.Round, p.Pending = number, &round
		return reply, true, nil
	})
}

func (q *challenge) answer(ctx context.Context, args string, scope plugin.Scope) (plugin.Result, error) {
	scope, err := playerScope(scope)
	if err != nil {
		return plugin.Result{}, err
	}
	option, token, ok := parseAnswer(strings.TrimSpace(args))
	if !ok {
		return plugin.Result{Text: "请提交题目里的完整选项编号，不要只填字母。"}, nil
	}

	var round pendingRound
	result, err := q.store.Do(scope, func(p *progress) (string, bool, error) {
		if reply, changed := checkAnswer(p, token, option); reply != "" {
			return reply, changed, nil
		}
		round = *p.Pending
		return "", false, nil
	})
	if err != nil || result.Text != "" {
		return result, err
	}

	// 只保存指纹。撤下或修改过的摘要不再展示，也不计入成绩。
	hits, err := q.searchHits(ctx, scope.SiteID, round.Topic)
	if err != nil {
		return plugin.Result{}, err
	}
	var evidence entry
	for _, hit := range hits {
		if candidate := readEntry(hit); candidate.clue != "" && candidate.fingerprint() == round.Fingerprint {
			evidence = candidate
			break
		}
	}

	// 检索在锁外完成，提交时再检查题号，防止并发回答或换题后重复计分。
	return q.store.Do(scope, func(p *progress) (string, bool, error) {
		if err := ctx.Err(); err != nil {
			return "", false, err
		}
		if reply, changed := checkAnswer(p, token, option); reply != "" {
			return reply, changed, nil
		}
		p.Pending = nil
		if evidence.clue == "" {
			return "原题的资料已变化或不在当前公开检索结果中，本题不计分。请用 /quiz 出新题。", true, nil
		}
		p.Answered++
		verdict := "这题没答对。"
		if option == round.Correct {
			p.Correct++
			verdict = "答对了，+1 分！"
		}
		return fmt.Sprintf("%s\n\n正确选项：%c-%s，`%s`。\n\n依据：这段公开摘要出自该标题：`%s`\n\n来源：[查看原文](%s)\n\n你的累计得分：%d 分，已答 %d 题。", verdict, 'A'+round.Correct, round.Token, evidence.title, evidence.clue, evidence.source, p.Correct, p.Answered), true, nil
	})
}

func checkAnswer(p *progress, token string, option int) (reply string, changed bool) {
	switch {
	case p.Pending == nil:
		return "你没有待答的题目，或者这题已经答过。用 /quiz 开一题。", false
	case !time.Now().Before(p.Pending.ExpiresAt):
		p.Pending = nil
		return "你的题目已过期，请用 /quiz 出新题。", true
	case p.Pending.Token != token:
		return "这个编号不属于你当前的题目，请按当前题目里的编号回答。", false
	case option >= p.Pending.Options:
		return "这题没有这个选项，请使用题目里列出的编号。", false
	}
	return "", false
}

func parseAnswer(arg string) (int, string, bool) {
	// 一个字母、连字符、最多 13 位题号与固定长度的随机后缀。
	if len(arg) < 3+tokenSuffix || len(arg) > 15+tokenSuffix || arg[1] != '-' {
		return 0, "", false
	}
	letter := arg[0]
	if letter >= 'a' && letter <= 'c' {
		letter -= 'a' - 'A'
	}
	token := strings.ToLower(arg[2:])
	if letter < 'A' || letter > 'C' || strings.ContainsFunc(token, func(r rune) bool {
		return (r < '0' || r > '9') && (r < 'a' || r > 'z')
	}) {
		return 0, "", false
	}
	return int(letter - 'A'), token, true
}

func playerScope(scope plugin.Scope) (plugin.Scope, error) {
	if strings.TrimSpace(scope.SiteID) == "" || strings.TrimSpace(scope.Owner) == "" || strings.TrimSpace(scope.Speaker) == "" {
		return plugin.Scope{}, errors.New("无法确认当前网站、对话或答题人")
	}
	// 每位参与者一份小存档，聊天室无需保存不断增长的成员表。
	scope.Owner = fmt.Sprintf("%t:%d:%s%s", scope.Room, len(scope.Owner), scope.Owner, scope.Speaker)
	return scope, nil
}

func (q *challenge) searchHits(ctx context.Context, site, topic string) ([]plugin.Hit, error) {
	hits, err := q.search(ctx, plugin.HostSearchParams{SiteID: site, Query: topic, Limit: searchLimit})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		slog.Error("检索答题资料失败", "error", err)
		return nil, errors.New("暂时查不到本站的答题资料，请稍后再试")
	}
	return hits[:min(len(hits), searchLimit)], nil
}
