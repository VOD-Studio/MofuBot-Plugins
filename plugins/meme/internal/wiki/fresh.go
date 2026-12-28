package wiki

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	meme "github.com/VOD-Studio/mofubot-plugins/plugins/meme/internal/library"
)

const (
	// freshPages 是一次取多少页最近更新的词条，每页 freshPage 条，这是接口允许的上限。
	freshPages = 4
	freshPage  = 30
	freshEvery = 12 * time.Hour
	// freshAgain 是没取到时隔多久再试，freshGap 是两页之间停多久。
	freshAgain = 10 * time.Minute
	freshGap   = time.Second
	// shortest 是在聊天里比对的最短长度。再短的多半也是平常用的词，例如“猫税”。
	shortest  = 3
	freshSeen = 3
)

// recent 是最近更新的词条。聊天内容只在本地和它比对，不会发出去。
type recent struct {
	mu   sync.Mutex
	list []entry
	next time.Time
}

// refresh 到时间后在后台更新一次，不等结果。
func (r *recent) refresh(w *wiki, gap time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if time.Now().Before(r.next) {
		return
	}
	r.next = time.Now().Add(freshAgain)
	go r.load(w, gap)
}

func (r *recent) load(w *wiki, gap time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var list []entry
	for i := range freshPages {
		if i > 0 {
			time.Sleep(gap)
		}
		found, err := w.page(ctx, "", freshPage, i*freshPage)
		if err != nil {
			slog.Warn("没有取到最近的梗", "error", err)
			break
		}
		list = append(list, found...)
		if len(found) < freshPage {
			break
		}
	}
	if len(list) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.list, r.next = list, time.Now().Add(freshEvery)
}

// in 找出一段话里用到的新梗。
func (r *recent) in(text string) (out []entry) {
	r.mu.Lock()
	defer r.mu.Unlock()
	text = meme.Squash(text)
	for _, e := range r.list {
		for _, name := range append([]string{bare(e.Title)}, e.Aliases...) {
			name = meme.Squash(name)
			if utf8.RuneCountInString(name) >= shortest && strings.ContainsFunc(name, func(r rune) bool { return unicode.Is(unicode.Han, r) }) && strings.Contains(text, name) {
				out = append(out, e)
				break
			}
		}
		if len(out) == freshSeen {
			break
		}
	}
	return out
}
