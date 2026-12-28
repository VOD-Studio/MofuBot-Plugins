package issue

import (
	"regexp"
	"strings"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/redact"
)

var (
	hidden  = regexp.MustCompile(`(?s)<!--.*?-->`)
	picture = regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)|(?m)^https://github\.com/user-attachments/\S+$`)
	blank   = regexp.MustCompile(`\n{3,}`)
)

// Plain 把 Markdown 正文写成适合群里看的几行，别人写的内容也遮一遍。
func Plain(s string, n int) string {
	s = hidden.ReplaceAllString(strings.ReplaceAll(s, "\r\n", "\n"), "")
	s = picture.ReplaceAllString(s, "［图片］")
	s = strings.ReplaceAll(strings.ReplaceAll(s, "_No response_", "没有填"), "### ", "")
	return Clip(redact.Text(strings.TrimSpace(blank.ReplaceAllString(s, "\n\n"))), n)
}
