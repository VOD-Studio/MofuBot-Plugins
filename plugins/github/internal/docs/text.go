package docs

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// size 是一段最多多少字。
const size = 1200

// Passage 是文档里的一段，Title 是所在的页面和小标题。
type Passage struct {
	Title, URL, Text string
	// Inner 表示是设计记录这类写给开发者的，排在后面。
	Inner bool `json:",omitempty"`
}

var (
	comment = regexp.MustCompile(`(?s)<!--.*?-->`)
	image   = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	badge   = regexp.MustCompile(`\[\s*\]\([^)]*\)`)
	tag     = regexp.MustCompile(`</?[a-zA-Z][^<>\n]*>`)
	front   = regexp.MustCompile(`(?s)\A---\n(.*?)\n---\n`)
	named   = regexp.MustCompile(`(?m)^title:\s*["']?(.+?)["']?\s*$`)
	module  = regexp.MustCompile(`^(import|export) .*(from |=)`)
	inner   = regexp.MustCompile(`(?i)(^|/)(adrs?|rfcs?|decisions|design)/`)
	heading = regexp.MustCompile(`^ {0,3}(#{1,6})\s+(.+?)\s*#*$`)
	fence   = regexp.MustCompile("^ {0,3}(```|~~~)")
	inline  = regexp.MustCompile("[`*_]|\\[([^\\]]*)\\]\\([^)]*\\)")
	gaps    = regexp.MustCompile(`\n{3,}`)
)

// split 按小标题把一页拆成几段，太长的再按空行拆。
func split(p Page) []Passage {
	text := strings.ReplaceAll(p.Text, "\r\n", "\n")
	first := p.Title
	if m := front.FindStringSubmatch(text); m != nil {
		text = text[len(m[0]):]
		if t := named.FindStringSubmatch(m[1]); t != nil {
			first += " › " + t[1]
		}
	}
	text = comment.ReplaceAllString(text, "")
	text = badge.ReplaceAllString(image.ReplaceAllString(text, "$1"), "")
	var out []Passage
	var body strings.Builder
	trail := []string{} // 各级小标题
	address := p.URL
	seen := map[string]int{}
	flush := func() {
		title := first
		for _, t := range trail {
			if t != "" && t != p.Title {
				title += " › " + t
			}
		}
		for _, part := range pieces(strings.TrimSpace(gaps.ReplaceAllString(body.String(), "\n\n"))) {
			out = append(out, Passage{Title: title, URL: address, Text: part, Inner: p.Kind == File && inner.MatchString(p.Title)})
		}
		body.Reset()
	}
	code := ""
	for line := range strings.SplitSeq(text, "\n") {
		if m := fence.FindStringSubmatch(line); m != nil {
			switch code {
			case "":
				code = m[1]
			case m[1]:
				code = ""
			}
		} else if code == "" {
			if m := heading.FindStringSubmatch(line); m != nil {
				flush()
				level, name := len(m[1]), strings.TrimSpace(inline.ReplaceAllString(tag.ReplaceAllString(m[2], ""), "$1"))
				trail = slices.Grow(trail, level)[:min(len(trail), level-1)]
				for len(trail) < level-1 {
					trail = append(trail, "")
				}
				trail = append(trail, name)
				if p.Kind != Release {
					address = p.URL + "#" + anchor(name, seen)
				}
				continue
			}
			if line = tag.ReplaceAllString(line, ""); strings.HasSuffix(p.URL, ".mdx") && module.MatchString(line) {
				continue
			}
		}
		body.WriteString(line + "\n")
	}
	flush()
	return out
}

// anchor 按 GitHub 的写法生成小标题的锚点，重名的加上序号。
func anchor(name string, seen map[string]int) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		switch {
		case r == ' ':
			b.WriteByte('-')
		case r == '-', r == '_', unicode.IsLetter(r), unicode.IsNumber(r), unicode.IsMark(r):
			b.WriteRune(r)
		}
	}
	s := b.String()
	n := seen[s]
	seen[s]++
	if n > 0 {
		s += "-" + strconv.Itoa(n)
	}
	return s
}

func pieces(text string) (out []string) {
	if text == "" {
		return nil
	}
	var now []rune
	for part := range strings.SplitSeq(text, "\n\n") {
		more := []rune(part)
		if len(now) > 0 && len(now)+len(more) > size {
			out = append(out, string(now))
			now = nil
		}
		if len(now) > 0 {
			now = append(now, '\n', '\n')
		}
		now = append(now, more...)
		for len(now) > size {
			out = append(out, string(now[:size]))
			now = now[size:]
		}
	}
	return append(out, string(now))
}

// common 是没有区分度的英文词。
var common = map[string]bool{}

func init() {
	for w := range strings.FieldsSeq("the is are was be to of in on at it an and or for how do does can what why when with my me you your this that not no if from by as use using") {
		common[w] = true
	}
}

// words 把文字拆成能检索的词：字母和数字按词，中日韩按相邻的两个字。
func words(text string) (out []string) {
	var latin, wide []rune
	flush := func() {
		if w := strings.Trim(string(latin), ".-_"); w != "" && !common[w] {
			parts := strings.FieldsFunc(w, func(r rune) bool { return r == '.' || r == '-' || r == '_' })
			if out = append(out, w); len(parts) > 1 {
				out = append(out, parts...)
			}
		}
		latin = latin[:0]
		if len(wide) == 1 {
			out = append(out, string(wide))
		}
		for i := 1; i < len(wide); i++ {
			out = append(out, string(wide[i-1:i+1]))
		}
		wide = wide[:0]
	}
	for _, r := range strings.ToLower(text) {
		switch {
		case unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul):
			if len(latin) > 0 {
				flush()
			}
			wide = append(wide, r)
		case unicode.IsLetter(r), unicode.IsDigit(r), len(latin) > 0 && (r == '.' || r == '-' || r == '_'):
			if len(wide) > 0 {
				flush()
			}
			latin = append(latin, r)
		default:
			flush()
		}
	}
	flush()
	return out
}

// shelf 是能检索的文档。
type shelf struct {
	list  []Passage
	count []map[string]int
	long  []float64
	holds map[string]int
	mean  float64
}

func arrange(pages []Page) *shelf {
	s := &shelf{holds: map[string]int{}}
	for _, p := range pages {
		s.list = append(s.list, split(p)...)
	}
	var total float64
	for _, p := range s.list {
		n := map[string]int{}
		for _, w := range words(p.Text) {
			n[w]++
		}
		long := 0
		for _, k := range n {
			long += k
		}
		for _, w := range words(p.Title) {
			n[w] += 3 // 标题里的更要紧
		}
		for w := range n {
			s.holds[w]++
		}
		s.count, s.long = append(s.count, n), append(s.long, float64(long))
		total += float64(long)
	}
	s.mean = max(total/float64(max(len(s.list), 1)), 1)
	return s
}

type hit struct {
	Passage
	score float64
}

// find 用 BM25 排出最相关的几段。
func (s *shelf) find(query string, n int) []hit {
	ask := words(query)
	slices.Sort(ask)
	ask = slices.Compact(ask)
	var out []hit
	for i, p := range s.list {
		var score float64
		for _, w := range ask {
			tf := float64(s.count[i][w])
			if tf == 0 {
				continue
			}
			rare := math.Log(1 + (float64(len(s.list)-s.holds[w])+0.5)/(float64(s.holds[w])+0.5))
			score += rare * tf * 2.2 / (tf + 1.2*(0.25+0.75*s.long[i]/s.mean))
		}
		if p.Inner {
			score *= 0.6
		}
		if score > 0 {
			out = append(out, hit{p, score})
		}
	}
	return best(out, n)
}

// best 留下最高的几段，远不如第一段的不要。
func best(list []hit, n int) []hit {
	slices.SortStableFunc(list, func(a, b hit) int { return cmp.Compare(b.score, a.score) })
	list = list[:min(len(list), n)]
	for i, h := range list {
		if h.score < list[0].score*0.3 {
			return list[:i]
		}
	}
	return list
}
