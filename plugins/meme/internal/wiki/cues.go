package wiki

import (
	"cmp"
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	meme "github.com/VOD-Studio/mofubot-plugins/plugins/meme/internal/library"
	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

// 不从旁听、模型输出或历史记录里学习。群内归属由宿主按本次调用确定。
var roomCues = plugin.Collection[string]{Name: "cues", Scope: plugin.PerRoom}

var (
	addressed = regexp.MustCompile(`^(?:@\S+\s+|<@[^>]+>\s*)`)
	teach     = regexp.MustCompile(`^记住暗号\s*[「『“"]([^」』”"]+)[」』”"]\s*接\s*[「『“"]([^」』”"]+)[」』”"]$`)
	forget    = regexp.MustCompile(`^忘记暗号\s*[「『“"]([^」』”"]+)[」』”"]$`)
	// 不把多句、指令、链接或提及存作可由机器人复述的回复。
	plainLine  = regexp.MustCompile(`^[\pL\pN ，。！？、…~～!,?]+$`)
	ending     = regexp.MustCompile(`(?:下一句(?:是(?:什么|啥)|呢|怎么接)?|下句(?:是(?:什么|啥)|呢)?|怎么接|接下去|接一句)$`)
	explaining = regexp.MustCompile(`(?:是|算)?(?:什么|啥)(?:梗|意思)[啊呀呢嘛吗]*$`)
)

func cueKey(text string) string {
	if !plainLine.MatchString(text) {
		return ""
	}
	key := meme.Squash(text)
	if n := utf8.RuneCountInString(key); n < 2 || n > 24 {
		return ""
	}
	return key
}

func (b *memes) roomLine(ctx context.Context, s plugin.Scope, word string) (string, error) {
	if !s.Room {
		return "", nil
	}
	key := cueKey(strings.Trim(word, " \t「」『』“”\""))
	if key == "" {
		return "", nil
	}
	line, _, err := roomCues.Get(ctx, b.host, key)
	if err != nil {
		return "", errors.New("暂时读不到本群暗号")
	}
	return line, nil
}

func roomMeaning(line string) string {
	return "这是本群约好的暗号，接「" + line + "」。"
}

func (b *memes) editCue(ctx context.Context, s plugin.Scope, text string) string {
	if !s.Room || !s.Admin {
		return "只有网站管理员能在聊天室里设置本群暗号。"
	}
	if match := forget.FindStringSubmatch(text); match != nil {
		if key := cueKey(match[1]); key != "" {
			if err := roomCues.Delete(ctx, b.host, key); err != nil {
				return "本群暗号没有删掉，请稍后再试。"
			}
			return "已忘记这句暗号，不再用本群的接法了。"
		}
	}
	if match := teach.FindStringSubmatch(text); match != nil {
		key, line := cueKey(match[1]), strings.TrimSpace(match[2])
		if key == "" || !plainLine.MatchString(line) || utf8.RuneCountInString(line) > 60 || meme.Squash(line) == "" {
			return "只写短句，上句 2～24 字，下句最多 60 字，别带链接或提及。"
		}
		if err := roomCues.Put(ctx, b.host, key, line); err != nil {
			return "没能保存本群暗号，请稍后再试。"
		}
		return "记住了，在这个群里我接「" + line + "」。"
	}
	return "这样说：记住暗号「今晚开团」接「先点奶茶」，或忘记暗号「今晚开团」。"
}

// before 只处理单条、整句的暗号。宿主只在被叫到时调用，不接管正常聊天。
func (b *memes) before(ctx context.Context, s plugin.Scope) (plugin.BeforeResult, error) {
	var out plugin.BeforeResult
	text := strings.TrimSpace(s.Text)
	if len(text) > 512 || strings.ContainsAny(text, "\r\n") {
		return out, nil
	}
	text = strings.TrimRight(strings.TrimPrefix(text, addressed.FindString(text)), " ，,。！？!?~～…")
	if strings.HasPrefix(text, "记住暗号") || strings.HasPrefix(text, "忘记暗号") {
		out.Reply = b.editCue(ctx, s, text)
		return out, nil
	}
	if !b.quick || text == "" || strings.HasPrefix(text, "/") {
		return out, nil
	}
	question := explaining.FindString(text)
	suffix := question
	if suffix == "" {
		suffix = ending.FindString(text)
	}
	word := strings.Trim(strings.TrimSuffix(text, suffix), " ，,。！？!?~～…「」『』“”\"")
	if cueKey(word) == "" {
		return out, nil
	}
	line, err := b.roomLine(ctx, s, word)
	if err != nil {
		return out, err
	}
	if line != "" {
		out.Reply = line
		if question != "" {
			out.Reply = roomMeaning(line)
		}
		return out, nil
	}
	if m, ok := meme.Named(word); ok && m.Fixed && (suffix != "" || meme.Squash(m.Name) == meme.Squash(word)) {
		out.Reply = m.Reply
		if question != "" {
			out.Reply = strings.TrimRight(m.Meaning, "。") + "，常接「" + m.Reply + "」。"
		}
	}
	return out, nil
}

// decide 在普通群聊旁听阶段感知整句本群暗号，温和提高插话意愿并提示模型接法，绝不截走正常问答。
func (b *memes) decide(ctx context.Context, in plugin.DecideParams) (plugin.BehaviorAdvice, error) {
	if !b.quick || b.host == nil || !in.Scope.Room || in.Scope.Scene != plugin.SceneOverheard {
		return plugin.BehaviorAdvice{}, nil
	}
	text := strings.TrimSpace(cmp.Or(in.Scope.CleanText, in.Scope.Text))
	if text == "" || len(text) > 128 || strings.HasPrefix(text, "/") || strings.ContainsAny(text, "\r\n") || explaining.MatchString(text) {
		return plugin.BehaviorAdvice{}, nil
	}
	word := strings.Trim(text, " ，,。！？!?~～…「」『』“”\"")
	if cueKey(word) == "" {
		return plugin.BehaviorAdvice{}, nil
	}
	line, err := b.roomLine(ctx, in.Scope, word)
	if err != nil || line == "" {
		return plugin.BehaviorAdvice{}, nil
	}
	factor := 2.0
	return plugin.BehaviorAdvice{
		FrequencyFactor: &factor,
		ContextNote:     "群里刚有人提到了本群暗号，如果气氛合适可以自然接一句「" + line + "」。",
		Reason:          "命中本群暗号",
	}, nil
}
