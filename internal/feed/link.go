package feed

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

const maxURLBytes = 768

var (
	domainName  = regexp.MustCompile(`(?i)^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+(?:[a-z]{2,63}|xn--[a-z0-9-]{1,59})$`)
	linkEscaper = strings.NewReplacer("(", "%28", ")", "%29", "<", "%3C", ">", "%3E", `"`, "%22", "'", "%27")
)

// ParseHTTPS checks the shape of a public HTTPS URL without making DNS or network calls.
// Fetches must still go through public.Get, which validates actual connection addresses.
func ParseHTTPS(raw string) *url.URL {
	return resolveHTTPS(raw, nil)
}

func resolveHTTPS(raw string, base *url.URL) *url.URL {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxURLBytes || strings.Contains(raw, `\`) || strings.ContainsFunc(raw, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)
	}) {
		return nil
	}
	address, err := url.Parse(raw)
	if err != nil || strings.HasPrefix(raw, "//") && address.Host == "" {
		return nil
	}
	if base != nil && !address.IsAbs() {
		address = base.ResolveReference(address)
	}
	if address.Scheme != "https" || address.User != nil || address.Opaque != "" {
		return nil
	}
	host := address.Hostname()
	if len(host) > 253 || !domainName.MatchString(host) || address.Host != host && address.Host != host+":443" {
		return nil
	}
	lower := strings.ToLower(host)
	for _, suffix := range [...]string{".localhost", ".local", ".internal", ".home.arpa", ".onion"} {
		if strings.HasSuffix(lower, suffix) || lower == suffix[1:] {
			return nil
		}
	}
	return address
}

func itemLink(raw string, base *url.URL) string {
	u := resolveHTTPS(raw, base)
	if u == nil {
		return ""
	}
	link := linkEscaper.Replace(u.String())
	if len(link) > maxURLBytes {
		return ""
	}
	return link
}

func withBase(base *url.URL, override string) *url.URL {
	if override == "" {
		return base
	}
	return resolveHTTPS(override, base)
}
