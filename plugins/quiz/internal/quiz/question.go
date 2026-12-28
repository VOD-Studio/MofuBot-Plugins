package quiz

import (
	"crypto/sha256"
	"fmt"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

type entry struct {
	id, title, source, clue string
}

func (e entry) fingerprint() [32]byte {
	return sha256.Sum256([]byte(e.id + "\x00" + e.title + "\x00" + e.clue))
}

func candidates(hits []plugin.Hit) []entry {
	entries := make([]entry, 0, len(hits))
	for _, hit := range hits {
		candidate := readEntry(hit)
		if candidate.id == "" {
			continue
		}
		duplicate := false
		for _, e := range entries {
			if e.id == candidate.id || e.source == candidate.source || strings.EqualFold(e.title, candidate.title) {
				duplicate = true
				break
			}
		}
		if !duplicate {
			entries = append(entries, candidate)
		}
	}
	return entries
}

func readEntry(hit plugin.Hit) entry {
	const titleLimit = 72
	title, source := displayLine(hit.Title, titleLimit), sourceURL(hit.URL)
	if hit.ID == "" || title == "" || source == "" {
		return entry{}
	}
	body := strings.TrimSpace(hit.Excerpt)
	if head, rest, ok := strings.Cut(body, "\n"); ok && strings.EqualFold(title, displayLine(strings.TrimLeft(head, "# \t"), titleLimit)) {
		body = rest
	}
	return entry{id: hit.ID, title: title, source: source, clue: displayLine(body, 160)}
}

func makeQuestion(entries []entry, number uint64, token string) (pendingRound, string, bool) {
	if len(entries) < 2 {
		return pendingRound{}, "", false
	}
	start := int((number - 1) % uint64(len(entries)))
	for offset := range entries {
		source := entries[(start+offset)%len(entries)]
		if utf8.RuneCountInString(source.clue) < 12 {
			continue
		}
		clue := strings.ToLower(source.clue)
		if strings.Contains(clue, strings.ToLower(source.title)) {
			continue
		}
		var choices [3]string
		count := 1
		ambiguous := false
		for _, distractor := range entries {
			if distractor.id == source.id {
				continue
			}
			if strings.EqualFold(distractor.clue, source.clue) {
				ambiguous = true
				break
			}
			if count < len(choices) && !strings.Contains(clue, strings.ToLower(distractor.title)) {
				choices[count] = distractor.title
				count++
			}
		}
		if ambiguous || count < 2 {
			continue
		}

		fingerprint := source.fingerprint()
		correct := (int(number%uint64(count)) + int(fingerprint[0])) % count
		choices[0], choices[correct] = choices[correct], source.title
		var reply strings.Builder
		fmt.Fprintf(&reply, "这段本站公开摘要出自哪个标题？\n\n`%s`\n\n", source.clue)
		for i, title := range choices[:count] {
			fmt.Fprintf(&reply, "- %c-%s：`%s`\n", 'A'+i, token, title)
		}
		fmt.Fprintf(&reply, "\n用 /answer 提交完整的选项编号，例如 /answer A-%s。题目 10 分钟有效，每题只能答一次。", token)
		return pendingRound{Token: token, Fingerprint: fingerprint, Options: count, Correct: correct}, reply.String(), true
	}
	return pendingRound{}, "", false
}

// 索引里的文字用行内代码展示，避免它被解释成链接或其他 Markdown。
func displayLine(text string, limit int) string {
	var out strings.Builder
	count, space := 0, false
	for _, r := range text {
		if unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			space = count > 0
			continue
		}
		if count == limit || space && count+1 == limit {
			out.WriteRune('…')
			break
		}
		if space {
			out.WriteByte(' ')
			count++
			space = false
		}
		if r == '`' {
			r = 'ˋ'
		}
		out.WriteRune(r)
		count++
	}
	return out.String()
}

var linkEscaper = strings.NewReplacer("(", "%28", ")", "%29")

func sourceURL(raw string) string {
	const limit = 512
	if len(raw) > limit || strings.ContainsAny(raw, "\\<>\"'`") || strings.ContainsFunc(raw, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)
	}) {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil {
		return ""
	}
	switch u.Scheme {
	case "http", "https":
		if u.Hostname() == "" {
			return ""
		}
	case "":
		if u.Host != "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
			return ""
		}
	default:
		return ""
	}
	if address := linkEscaper.Replace(u.String()); len(address) <= limit {
		return address
	}
	return ""
}
