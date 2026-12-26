package feed

import (
	"html"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Treat text from publishers as text even when the host renders Markdown.
var inertText = strings.NewReplacer(
	"<", "＜", ">", "＞", "[", "［", "]", "］", "`", "｀",
	"http://", "http：//", "https://", "https：//",
)

// PlainText removes markup and collapses whitespace, then bounds the result by runes.
func PlainText(raw string, limit int) string {
	if limit <= 0 {
		return ""
	}
	var text strings.Builder
	gap, n := false, 0
	for _, r := range html.UnescapeString(stripMarkup(raw)) {
		switch {
		case unicode.IsSpace(r):
			gap = n > 0
		case unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r):
			continue
		default:
			if n == limit {
				value := text.String()
				_, size := utf8.DecodeLastRuneInString(value)
				return inertText.Replace(strings.TrimRight(value[:len(value)-size], " ")) + "…"
			}
			if gap {
				if n == limit-1 {
					return inertText.Replace(text.String()) + "…"
				}
				text.WriteByte(' ')
				n++
				gap = false
			}
			text.WriteRune(r)
			n++
		}
	}
	return inertText.Replace(text.String())
}

func stripMarkup(raw string) string {
	if !strings.Contains(raw, "<") {
		return raw
	}
	var text strings.Builder
	for raw != "" {
		before, tail, ok := strings.Cut(raw, "<")
		text.WriteString(before)
		if !ok {
			break
		}
		if strings.HasPrefix(tail, "!--") {
			_, raw, _ = strings.Cut(tail[3:], "-->")
			continue
		}
		name, rest, closing := tag(tail)
		if name == "" {
			text.WriteByte('<')
			raw = tail
			continue
		}
		raw = rest
		local := name
		if _, suffix, qualified := strings.Cut(name, ":"); qualified {
			local = suffix
		}
		switch local {
		case "script", "style", "template", "iframe", "object", "svg":
			if !closing {
				raw = afterClosingTag(raw, name)
			}
			text.WriteByte(' ')
		case "br", "p", "div", "li", "ul", "ol", "blockquote", "tr", "td", "hr", "pre", "section", "article", "h1", "h2", "h3", "h4", "h5", "h6":
			text.WriteByte(' ')
		}
	}
	return text.String()
}

// tag takes input after '<' and recognizes quote-delimited attributes without treating them as text.
func tag(input string) (name, rest string, closing bool) {
	input, closing = strings.CutPrefix(input, "/")
	if input == "" || !(asciiLetter(input[0]) || input[0] == '!' || input[0] == '?') {
		return "", "", false
	}
	i := 1
	for i < len(input) && (asciiLetter(input[i]) || input[i] >= '0' && input[i] <= '9' || input[i] == '-' || input[i] == ':') {
		i++
	}
	name = strings.ToLower(input[:i])
	var quote byte
	for j := i; j < len(input); j++ {
		c := input[j]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '>':
			return name, input[j+1:], closing || input[j-1] == '/'
		}
	}
	return name, "", closing
}

func afterClosingTag(input, name string) string {
	for {
		_, rest, ok := strings.Cut(input, "</")
		if !ok {
			return ""
		}
		if len(rest) > len(name) && strings.EqualFold(rest[:len(name)], name) && strings.ContainsRune("\t\n\r\f />", rune(rest[len(name)])) {
			_, after, _ := tag(rest)
			return after
		}
		input = rest
	}
}

func asciiLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
