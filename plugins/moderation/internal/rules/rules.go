package rules

import (
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// 松紧，数字是到几分才算广告。
const (
	Loose  = "loose"
	Normal = "normal"
	Strict = "strict"
)

// Allowed 是默认放行的网址，写域名就包括它的子域名，也可以带上路径的开头。
var Allowed = []string{"github.com", "githubusercontent.com", "github.io", "gitlab.com", "gitee.com", "stackoverflow.com", "wikipedia.org", "telegra.ph", "youtube.com", "youtu.be", "bilibili.com", "zhihu.com", "google.com", "apple.com", "microsoft.com", "npmjs.com", "pypi.org", "docs.rs", "go.dev", "developer.mozilla.org"}

// Message 是要判断的内容。
type Message struct {
	Text string
	// Name 是对方的名字，Quote 是从别的聊天里引用过来的话，Seen 是从图片里读出来的字。
	Name, Quote, Seen string
	Links             []string
	// QR 是图片里二维码的内容。
	QR []string
	// Forward 表示是转发来的，Via 表示借机器人发的。
	Forward, Via bool
	// Card 是名片，Story 是动态，Poll 是投票。
	Card, Story, Poll bool
	// New 表示刚来不久，看得更严。
	New bool
	// Repeats 是十分钟里同样的话出现了几次，算上这一次。
	Repeats int
}

// Config 是一个群的规则。
type Config struct {
	Level string
	// Words 是管理员写的关键词，一行一个，用斜线包住的是正则表达式。
	Words []string
	Allow []string
	// NewLinks 表示新人不能发没有放行的网址，也不能转发。
	NewLinks bool
}

// Hit 是一处可疑的地方。Detail 是原文里的几个字。
type Hit struct {
	Rule   string `json:"rule"`
	Detail string `json:"detail,omitempty"`
	Score  int    `json:"score"`
}

// Verdict 是判断的结果。Ad 是够得上处罚的，Suspect 是差一点、要人看一眼的。
type Verdict struct {
	Hits    []Hit
	Score   int
	Need    int
	Ad      bool
	Suspect bool
}

// sure 是管理员明确不要的内容，不看松紧。
const sure = 100

func need(level string) int {
	switch level {
	case Strict:
		return 3
	case Loose:
		return 6
	}
	return 4
}

// Check 判断一条消息。几处都可疑才算广告，只提到一个词的不算。
func Check(c Config, m Message) Verdict {
	v := Verdict{Need: need(c.Level)}
	add := func(rule, detail string, score int) {
		if score > 0 {
			v.Hits = append(v.Hits, Hit{rule, clip(detail), score})
			v.Score += score
		}
	}
	text := Fold(strings.Join(slices.DeleteFunc([]string{m.Text, m.Quote, m.Seen}, func(s string) bool { return strings.TrimSpace(s) == "" }), "\n"))
	joined := Join(text)
	for _, w := range c.Words {
		if found := match(w, text, joined); found != "" {
			add(Custom, found, sure)
			break
		}
	}

	content, split := 0, false
	for _, h := range speech(text) {
		content += h.Score
		add(h.Rule, h.Detail, h.Score)
	}
	for _, h := range speech(joined) {
		if slices.ContainsFunc(v.Hits, func(old Hit) bool { return old.Rule == h.Rule }) {
			continue
		}
		content += h.Score
		add(h.Rule, h.Detail, h.Score)
		// 联系方式和“私聊”太短，正常的话拼起来也会撞上。
		if h.Rule != Reach && h.Rule != Contact && !split {
			split = true
			add(Split, h.Detail, 2)
		}
	}
	// 名字里的词已经在话里算过的不再算。
	if name := Fold(m.Name); name != "" {
		list := speech(name)
		if j := Join(name); len(list) == 0 {
			list = speech(j)
		}
		total := 0
		for _, h := range list {
			total += h.Score
		}
		if total >= 2 {
			add(Name, m.Name, 2)
		}
	}

	links(c, m, joined, add)
	codes(c, m, add)
	more := func(on bool, rule string, score int) {
		if on {
			add(rule, "", score)
		}
	}
	if m.New {
		more(content > 0, Newcomer, 1)
		if m.Forward && c.NewLinks {
			add(Forbidden, "", sure)
		} else {
			more(m.Forward, Forward, 2)
		}
		more(strings.TrimSpace(m.Quote) != "", Quote, 2)
		more(m.Card, Card, 3)
		more(m.Story, Story, 3)
		more(m.Via, Via, 1)
		more(m.Poll, Poll, 1)
	}
	if m.Repeats >= 3 && utf8.RuneCountInString(strings.TrimSpace(m.Text)) >= 10 {
		add(Repeat, "", 2)
	}
	v.Ad = v.Score >= v.Need
	v.Suspect = !v.Ad && v.Score >= max(v.Need-1, 3)
	return v
}

// AdName 判断名字本身是不是广告，用来决定要不要删掉“某人加入了群组”。
func AdName(c Config, name string) bool {
	folded := Fold(name)
	joined := Join(folded)
	for _, w := range c.Words {
		if match(w, folded, joined) != "" {
			return true
		}
	}
	total := 0
	for _, h := range speech(joined) {
		if h.Rule != Reach {
			total += h.Score
		}
	}
	return total >= 2 || strings.Contains(joined, "t.me/") || strings.Contains(joined, "http")
}

// speech 找出话里的几类说法。
func speech(text string) (out []Hit) {
	text = ordinary.ReplaceAllString(text, "\n")
	for _, g := range groups {
		seen := map[string]bool{}
		first := ""
		for _, found := range g.pattern.FindAllString(text, 8) {
			found = strings.TrimSpace(found)
			if first == "" {
				first = found
			}
			seen[found] = true
		}
		if len(seen) == 0 {
			continue
		}
		score := g.score
		if g.distinct {
			score += min(len(seen)-1, 2)
		}
		out = append(out, Hit{g.rule, first, score})
	}
	return out
}

func links(c Config, m Message, joined string, add func(rule, detail string, score int)) {
	rule, detail, best := "", "", 0
	see := func(address string, hidden bool) {
		r, score := place(c, address, m.New)
		if hidden && r != "" {
			score += 2
		}
		if score > best {
			rule, detail, best = r, address, score
		}
	}
	for _, address := range m.Links {
		see(address, false)
	}
	for _, address := range dotted.FindAllString(joined, 5) {
		// 平台没有认出来的网址，是故意拆开写的。
		if !strings.Contains(Fold(m.Text+"\n"+m.Quote+"\n"+m.Seen), address) {
			see(address, true)
		} else if m.Seen != "" && len(m.Links) == 0 {
			see(address, false)
		}
	}
	add(rule, detail, best)
	if best > 0 && m.New && c.NewLinks {
		add(Forbidden, detail, sure)
	}
}

var dotted = regexp.MustCompile(`(?:t\.me|telegram\.me|wa\.me)/[a-z0-9_+/]{4,}`)

// place 看一个网址去哪里，放行的得 0 分。
func place(c Config, address string, fresh bool) (rule string, score int) {
	pick := func(fresh bool, a, b int) int {
		if fresh {
			return a
		}
		return b
	}
	lower := strings.ToLower(strings.TrimSpace(address))
	if strings.HasPrefix(lower, "tg://") || strings.HasPrefix(lower, "weixin://") || strings.HasPrefix(lower, "wxp://") || strings.HasPrefix(lower, "alipays://") {
		return Invite, pick(fresh, 3, 2)
	}
	if strings.HasPrefix(lower, "mailto:") || strings.HasPrefix(lower, "tel:") {
		return "", 0
	}
	if !strings.Contains(lower, "://") {
		address = "https://" + address
	}
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" {
		return Link, pick(fresh, 2, 0)
	}
	host, path := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www."), u.Path
	if allowed(c.Allow, host, path) {
		return "", 0
	}
	telegram := host == "t.me" || host == "telegram.me" || host == "telegram.dog"
	switch {
	case telegram && invitePath.MatchString(path), inviteHosts[host]:
		return Invite, pick(fresh, 3, 2)
	case shortHosts[host]:
		return Short, pick(fresh, 3, 1)
	case telegram:
		return Link, pick(fresh, 2, 1)
	}
	return Link, pick(fresh, 2, 0)
}

func allowed(list []string, host, path string) bool {
	for _, v := range list {
		v = strings.ToLower(strings.TrimSpace(v))
		if _, rest, ok := strings.Cut(v, "://"); ok {
			v = rest
		}
		name, prefix, _ := strings.Cut(strings.TrimPrefix(v, "www."), "/")
		if name == "" || host != name && !strings.HasSuffix(host, "."+name) {
			continue
		}
		prefix = strings.Trim(prefix, "/")
		at := strings.ToLower(strings.Trim(path, "/"))
		if prefix == "" || at == prefix || strings.HasPrefix(at, prefix+"/") {
			return true
		}
	}
	return false
}

func codes(c Config, m Message, add func(rule, detail string, score int)) {
	detail, best := "", 0
	for _, code := range m.QR {
		rule, _ := place(c, code, true)
		score := 0
		switch {
		case rule == Invite && m.New:
			score = 4
		case rule == Invite, rule != "" && m.New:
			score = 2
		case rule != "":
			score = 1
		}
		if score > best {
			detail, best = code, score
		}
	}
	add(QR, detail, best)
	if m.New && c.NewLinks {
		// 二维码也可以是一句话或 WiFi 密码，只管里面的网址。
		for _, code := range m.QR {
			found := Find(code)
			if len(found) == 0 && strings.Contains(code, "://") {
				found = []string{code}
			}
			for _, link := range found {
				if rule, _ := place(c, link, true); rule != "" {
					add(Forbidden, link, sure)
					return
				}
			}
		}
	}
}

func match(word, text, joined string) string {
	word = strings.TrimSpace(word)
	if word == "" {
		return ""
	}
	if re, ok, err := expression(word); ok {
		if err != nil {
			return ""
		}
		if found := re.FindString(text); found != "" {
			return found
		}
		return re.FindString(joined)
	}
	folded := Fold(word)
	if strings.Contains(text, folded) || strings.Contains(joined, folded) {
		return word
	}
	return ""
}

func expression(word string) (*regexp.Regexp, bool, error) {
	if len(word) < 3 || word[0] != '/' || word[len(word)-1] != '/' {
		return nil, false, nil
	}
	re, err := regexp.Compile("(?i)" + word[1:len(word)-1])
	if err == nil && re.MatchString("") {
		err = errors.New("什么都能对上")
	}
	return re, true, err
}

// CheckWord 检查管理员写的一行能不能用。太短的会误伤。
func CheckWord(word string) error {
	word = strings.TrimSpace(word)
	if _, ok, err := expression(word); ok {
		return err
	}
	if utf8.RuneCountInString(Fold(word)) < 2 || utf8.RuneCountInString(word) > 100 {
		return errors.New("要 2 到 100 个字")
	}
	return nil
}

func clip(s string) string {
	if r := []rune(strings.TrimSpace(s)); len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return strings.TrimSpace(s)
}

var address = regexp.MustCompile(`(?i)https?://[^\s<>"，。、）]+|(?:t\.me|(?:[a-z0-9-]+\.)+(?:com|net|org|cn|cc|top|xyz|vip|io|me|app|dev))(?:/[^\s<>"，。、）]*)?`)

// Find 找出一段文字里的网址，平台没有帮忙找的时候用。
func Find(text string) []string { return address.FindAllString(text, 20) }
