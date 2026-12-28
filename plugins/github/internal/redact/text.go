// Package redact 去掉不能公开的内容。规则移植自同组织的 huginn（MIT），宁可多遮一点，由管理员再看一遍。
package redact

import (
	"encoding/base64"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

var (
	node   = regexp.MustCompile(`(?i)\b(?:vmess|vless|ssr?|trojan|hysteria2?|hy2|tuic|anytls|socks5?|wireguard|wg|snell|naive\+https)://[^\s"'<>）」]+`)
	link   = regexp.MustCompile(`(?i)(?:https?|clash|sing-box|surge|shadowrocket|stash|quantumult-x)://[^\s"'<>）」]+`)
	secret = regexp.MustCompile(`(?i)sub|token=|key=|passw|secret|uuid=|/api/v1/client|/link/|clash=|flag=|url=http`)
	keys   = regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}|\b\d{8,10}:[A-Za-z0-9_-]{35}\b|\b(?:gh[pousr]|github_pat)_[A-Za-z0-9_]{20,}|\bAKIA[0-9A-Z]{16}\b|\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]+`)
	uuid   = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	pair   = regexp.MustCompile(`(?i)\b(secret|token|password|passwd|psk|private[-_]?key|public[-_]?key|short[-_]?id|api[-_]?key|uuid|authorization|cookie)(["']?\s*[:=]\s*["']?)(?:Bearer\s+)?[^\s"',}]+`)
	server = regexp.MustCompile(`(?i)\b(server|servername|server[-_]name|sni|peer|ws-host)(["']?\s*[:=]\s*["']?)([A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+)`)
	mail   = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
	phone  = regexp.MustCompile(`(?:\+?86[- ]?)?1[3-9]\d{9}`)
	ipv4   = regexp.MustCompile(`(?:\d{1,3}\.){3}\d{1,3}`)
	ipv6   = regexp.MustCompile(`(?i)(?:[0-9a-f]{0,4}:){2,7}[0-9a-f]{0,4}`)
	at     = regexp.MustCompile(`@([A-Za-z][A-Za-z0-9_]{4,31})\b`)
	invite = regexp.MustCompile(`(?i)\b(?:https?://)?t(?:elegram)?\.me/[^\s"'<>）」]+`)
	packed = regexp.MustCompile(`[A-Za-z0-9+/_-]{80,}={0,2}`)
	public = regexp.MustCompile(`(?i)^https?://(?:www\.)?github\.com/`)

	// ArkTS 的装饰器长得像 @ 某人，别动它。
	decorators = strings.Fields("component componentv2 entry state prop link provide consume objectlink observed observedv2 watch builder builderparam styles extend reusable concurrent sendable track trace local param once event monitor computed provider consumer require type localstorageprop localstoragelink storageprop storagelink animatableextend override deprecated")

	carrier = netip.MustParsePrefix("100.64.0.0/10")
	bench   = netip.MustParsePrefix("198.18.0.0/15")
)

// Text 遮住订阅链接、节点、密钥、公网地址、邮箱、手机号和用户名。遮过的再遮一次不会变。
func Text(s string) string {
	s = node.ReplaceAllString(s, "[节点链接]")
	s = invite.ReplaceAllString(s, "[Telegram 链接]")
	s = link.ReplaceAllStringFunc(s, func(v string) string {
		if public.MatchString(v) || (strings.HasPrefix(strings.ToLower(v), "http") && !secret.MatchString(v)) {
			return v
		}
		return "[订阅链接]"
	})
	s = packed.ReplaceAllStringFunc(s, func(v string) string {
		for _, e := range []*base64.Encoding{base64.RawStdEncoding, base64.RawURLEncoding} {
			if raw, err := e.DecodeString(strings.TrimRight(v, "=")); err == nil && strings.Contains(string(raw), "://") {
				return "[订阅内容]"
			}
		}
		return v
	})
	s = keys.ReplaceAllString(s, "[已打码]")
	s = uuid.ReplaceAllString(s, "[UUID]")
	s = pair.ReplaceAllString(s, "${1}${2}[已打码]")
	s = server.ReplaceAllStringFunc(s, func(v string) string {
		m := server.FindStringSubmatch(v)
		if a, err := netip.ParseAddr(m[3]); err == nil && !exposed(a) {
			return v
		}
		return m[1] + m[2] + "[节点地址]"
	})
	s = mail.ReplaceAllString(s, "[邮箱]")
	s = alone(phone, s, digit, func(string) string { return "[手机号]" })
	s = alone(ipv4, s, func(r rune) bool { return digit(r) || r == '.' }, address)
	s = alone(ipv6, s, func(r rune) bool { return digit(r) || r == ':' || r == '.' || (r|0x20 >= 'a' && r|0x20 <= 'z') }, address)
	return alone(at, s, func(r rune) bool {
		return digit(r) || strings.ContainsRune("@._", r) || (r|0x20 >= 'a' && r|0x20 <= 'z')
	}, func(v string) string {
		if slices.Contains(decorators, strings.ToLower(v[1:])) {
			return v
		}
		return "[用户名]"
	})
}

func digit(r rune) bool { return r >= '0' && r <= '9' }

// alone 只替换前后都不是 part 的匹配，标准库的正则没有环视。
func alone(re *regexp.Regexp, s string, part func(rune) bool, change func(string) string) string {
	var b strings.Builder
	last := 0
	for _, m := range re.FindAllStringIndex(s, -1) {
		before, _ := utf8.DecodeLastRuneInString(s[:m[0]])
		after, _ := utf8.DecodeRuneInString(s[m[1]:])
		b.WriteString(s[last:m[0]])
		last = m[1]
		// 句末的点号不算地址的一部分。
		if after == '.' {
			next, _ := utf8.DecodeRuneInString(s[m[1]+1:])
			if !digit(next) {
				after = ' '
			}
		}
		if m[0] > 0 && part(before) || m[1] < len(s) && part(after) {
			b.WriteString(s[m[0]:m[1]])
			continue
		}
		b.WriteString(change(s[m[0]:m[1]]))
	}
	return b.String() + s[last:]
}

// address 留下内网、回环和 fake-ip，它们对排查有用，也不泄露什么。
func address(v string) string {
	a, err := netip.ParseAddr(v)
	if err != nil || !exposed(a) {
		return v
	}
	return "[IP]"
}

func exposed(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsGlobalUnicast() && !a.IsPrivate() && !carrier.Contains(a) && !bench.Contains(a)
}

// Names 把说话的人的名字换成代号。太短的名字容易误伤普通的字，不换。
func Names(s string, alias map[string]string) string {
	names := make([]string, 0, len(alias))
	for n := range alias {
		if utf8.RuneCountInString(n) >= 3 || (utf8.RuneCountInString(n) == 2 && len(n) == 6) {
			names = append(names, n)
		}
	}
	// 长的先换，免得“小明”先换掉“小明明”的一半。
	slices.SortFunc(names, func(a, b string) int { return len(b) - len(a) })
	for _, n := range names {
		s = strings.ReplaceAll(s, n, alias[n])
	}
	return s
}
