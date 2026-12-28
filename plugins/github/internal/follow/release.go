package follow

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
)

var (
	snapshotTag    = regexp.MustCompile(`(?i)(?:^|/)v?\d+\.\d+\.\d+-[a-z0-9.-]+(?:\+[a-z0-9.-]+)?$`)
	releaseComment = regexp.MustCompile(`(?s)<!--.*?(?:-->|$)`)
	fixVerb        = regexp.MustCompile(`(?i)^(?:(?:this\s+)?(?:fix(?:es|ed)?|resolv(?:e|es|ed))\b|修[复復正](?:了)?|解[决決](?:了)?)[\s:：]*`)
	fixRef         = regexp.MustCompile(`(?i)(?:(https://[^/\s]+)/([\w.-]+/[\w.-]+)/issues/|([\w.-]+/[\w.-]+)#|#)([1-9]\d*)\b`)
	uncertainFix   = regexp.MustCompile(`(?i)\b(?:not|no longer|never|revert\w*|unfix\w*|still|pending|partial(?:ly)?|planned|todo|will|might|should|won't|doesn't|attempt\w*|excluded)\b|尚未|还未|没有修|不修|未修|未解决|未完成|未包含|不包含|并未|待修|部分修|尝试|回滚|撤销|取り消|しない|していない|予定|[?？]`)
)

// shipped 只采用稳定发行说明里明确写的修复，不按发布时间或提到的问题编号猜测。
func shipped(list []gh.Release, repo string, number int, closed, now time.Time) string {
	var first *gh.Release
	ref := strconv.Itoa(number)
	for i := range list {
		r := &list[i]
		if r.Draft || r.Prerelease || snapshotTag.MatchString(r.Tag) || !r.Published.After(closed) || r.Published.After(now) {
			continue
		}
		if (first == nil || r.Published.Before(first.Published)) && notesFix(r.Body, repo, ref) {
			first = r
		}
	}
	if first == nil {
		return ""
	}
	tag, link := first.ForChat(repo)
	return fmt.Sprintf("%s 的发行说明明确提到修复这个问题：%s", tag, link)
}

func notesFix(body, repo, number string) bool {
	var fence string
	confirmed := false
	for raw := range strings.SplitSeq(releaseComment.ReplaceAllString(body, ""), "\n") {
		line := strings.TrimSpace(raw)
		if fence != "" {
			if strings.HasPrefix(line, fence) {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			fence = line[:3]
			continue
		}
		line = strings.TrimLeft(line, "-+* \t")
		if strings.HasPrefix(line, "#") {
			heading := strings.TrimLeft(line, "#")
			if strings.HasPrefix(heading, " ") {
				line = strings.TrimSpace(heading)
			}
		}
		ref := fixRef.FindStringSubmatchIndex(line)
		if ref == nil || line[ref[8]:ref[9]] != number ||
			ref[2] >= 0 && !strings.EqualFold(line[ref[2]:ref[3]], "https://github.com") ||
			ref[4] >= 0 && !strings.EqualFold(line[ref[4]:ref[5]], repo) ||
			ref[6] >= 0 && !strings.EqualFold(line[ref[6]:ref[7]], repo) {
			continue
		}
		if uncertainFix.MatchString(line) {
			return false
		}
		verb := fixVerb.FindStringIndex(line)
		if verb == nil || verb[1] > ref[0] {
			continue
		}
		// 只接受直接跟在修复动词后的编号，或修复描述末尾的括号出处。
		before, after := strings.TrimSpace(line[verb[1]:ref[0]]), strings.TrimSpace(line[ref[1]:])
		switch {
		case before == "" || strings.EqualFold(before, "issue") || strings.EqualFold(before, "for"):
		case (strings.HasSuffix(before, "(") && strings.HasPrefix(after, ")")) || (strings.HasSuffix(before, "（") && strings.HasPrefix(after, "）")):
			if strings.Trim(strings.TrimPrefix(strings.TrimPrefix(after, ")"), "）"), " .。!*、\t") != "" {
				continue
			}
		default:
			continue
		}
		confirmed = true
	}
	return confirmed
}
