// Package meme 是内置的梗库。在本地比对消息，只把认出来的几条交给模型，不联网。
package library

import (
	"cmp"
	_ "embed"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

//go:embed library.txt
var library string

// Meme 是一个梗。
type Meme struct {
	Name    string
	Aliases []string
	Meaning string
	// Fixed 为真时 Reply 是可直接发出的下句，否则只是接话建议。
	Reply string
	Fixed bool
}

type entry struct {
	Meme
	names []name
}

type name struct {
	text string
	// whole 表示整句话就是它时才算，latin 表示要按单词比对。
	whole, latin bool
}

// maxFound 是一次最多认出的个数。
const maxFound = 4

var entries = sync.OnceValue(func() (out []entry) {
	for line := range strings.Lines(library) {
		parts := strings.Split(strings.TrimSpace(line), " :: ")
		if strings.HasPrefix(line, "#") || len(parts) != 3 {
			continue
		}
		reply, fixed := strings.CutPrefix(parts[2], "=")
		e := entry{Meme: Meme{Meaning: parts[1], Reply: reply, Fixed: fixed}}
		for v := range strings.SplitSeq(parts[0], "|") {
			v, whole := strings.CutPrefix(v, "=")
			latin := !strings.ContainsFunc(v, func(r rune) bool { return r >= utf8.RuneSelf })
			n := name{Squash(v), whole, latin}
			if latin {
				n.text = strings.ToLower(v)
			}
			e.names = append(e.names, n)
			if e.Name == "" {
				e.Name = v
			} else {
				e.Aliases = append(e.Aliases, v)
			}
		}
		out = append(out, e)
	}
	return out
})

// Squash 去掉空白和标点，“你说得对，但是”和“你说得对但是”算同一句。
func Squash(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsPunct(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
}

// Find 找出一段话里用到的梗，说法越长越靠前。
func Find(text string) []Meme {
	words := strings.Fields(text)
	words = slices.DeleteFunc(words, func(s string) bool { return strings.HasPrefix(s, "@") || strings.HasPrefix(s, "<@") })
	text = strings.ToLower(strings.Join(words, " "))
	plain := Squash(text)
	type hit struct {
		Meme
		size int
	}
	var hits []hit
	for _, e := range entries() {
		size := 0
		for _, n := range e.names {
			if n.in(text, plain) {
				size = max(size, utf8.RuneCountInString(n.text))
			}
		}
		if size > 0 {
			hits = append(hits, hit{e.Meme, size})
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return b.size - a.size })
	out := make([]Meme, min(len(hits), maxFound))
	for i := range out {
		out[i] = hits[i].Meme
	}
	return out
}

func (n name) in(text, plain string) bool {
	switch {
	case n.whole:
		return plain == Squash(n.text)
	case !n.latin:
		return strings.Contains(plain, n.text)
	}
	for from := 0; ; {
		i := strings.Index(text[from:], n.text)
		if i < 0 {
			return false
		}
		start := from + i
		from = start + len(n.text)
		if (start == 0 || !wordy(text[start-1])) && (from == len(text) || !wordy(text[from])) {
			return true
		}
	}
}

func wordy(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c == '_'
}

// 整句接话在每次有人叫机器人时都会用到，名字只规整一次。
var byName = sync.OnceValue(func() map[string]*Meme {
	index := make(map[string]*Meme)
	list := entries()
	for i := range list {
		for _, n := range list[i].names {
			if key := Squash(n.text); key != "" {
				index[key] = &list[i].Meme
			}
		}
	}
	return index
})

// Named 返回叫这个名字的梗。
func Named(word string) (Meme, bool) {
	if m := byName()[Squash(word)]; m != nil {
		return *m, true
	}
	return Meme{}, false
}

// Note 向模型说明这段话里的梗，没有时为空。
func Note(text string) string {
	found := Find(text)
	if len(found) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("<用到的梗>\n对方在玩梗时按梗接话：照着它的格式往下接、反着来或者加码，用你自己的说法，不要解释，也别只说哈哈；问是什么意思时再讲。只是正常说话就不用管。")
	for _, m := range found {
		b.WriteString("\n- " + m.Name + "：" + m.Meaning + "。可以这样接：" + m.Reply)
	}
	b.WriteString("\n</用到的梗>")
	return b.String()
}

// offered 是一次给出的个数。给得少一些，不贴切时也不会硬凑。
const offered = 5

// pairs 列出一段话里相邻的两个字，跨过标点和英文的不算。
func pairs(s string) map[string]bool {
	out := map[string]bool{}
	var last rune
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			if last != 0 {
				out[string([]rune{last, r})] = true
			}
			last = r
		} else {
			last = 0
		}
	}
	return out
}

// topics 是每个梗涉及的字对，common 是一个字对出现在多少个梗里。到处都有的“什么”“一个”说明不了话题。
var topics, common = func() (func() []map[string]bool, func() map[string]int) {
	list := sync.OnceValue(func() (out []map[string]bool) {
		for _, e := range entries() {
			out = append(out, pairs(e.Name+"，"+strings.Join(e.Aliases, "，")+"，"+e.Meaning))
		}
		return out
	})
	return list, sync.OnceValue(func() map[string]int {
		n := map[string]int{}
		for _, t := range list() {
			for p := range t {
				n[p]++
			}
		}
		return n
	})
}()

// Offer 给出几个现在可以用的梗，和 topic 沾边的优先，其余随机。seen 里出现过的不再给，免得来回说同一个。
func Offer(topic, seen string, roll func() float64) string {
	type scored struct {
		Meme
		score float64
	}
	said, used := pairs(topic), map[string]bool{}
	seen = strings.ToLower(seen)
	plain := Squash(seen)
	for _, e := range entries() {
		if slices.ContainsFunc(e.names, func(n name) bool { return n.in(seen, plain) }) {
			used[e.Name] = true
		}
	}
	var list []scored
	for i, e := range entries() {
		if used[e.Name] {
			continue
		}
		score := roll() * 0.25
		for p := range topics()[i] {
			if said[p] {
				score += 1 / float64(common()[p])
			}
		}
		list = append(list, scored{e.Meme, score})
	}
	slices.SortStableFunc(list, func(a, b scored) int { return cmp.Compare(b.score, a.score) })
	var b strings.Builder
	b.WriteString("<可以抛的梗>\n气氛轻松、放在这里正好贴切、也符合你的说话方式时，可以把其中一个或你自己知道的梗揉进话里，像随口说的，不加引号，不解释。没有贴切的就都不用。有人难过、吵架或认真求助时不用，也不要拿来讽刺人。")
	for _, m := range list[:min(len(list), offered)] {
		b.WriteString("\n- " + m.Name + "：" + m.Meaning)
	}
	b.WriteString("\n</可以抛的梗>")
	return b.String()
}
