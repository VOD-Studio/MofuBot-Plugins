package reader

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/internal/feed"
)

func (s *subscriptions) init(_ context.Context, _ *plugin.Host, params plugin.InitializeParams) error {
	var config string
	if value, found := params.Config["sources"]; found {
		var ok bool
		config, ok = value.(string)
		if !ok {
			return errors.New("订阅白名单需填写 JSON 数组文本")
		}
	}
	sources, err := parseSources(config)
	if err != nil {
		return err
	}
	s.sources.Store(&sources)
	return nil
}

func parseSources(raw string) ([]source, error) {
	if len(raw) > 12<<10 {
		return nil, errors.New("订阅白名单配置过长")
	}
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var configured []struct {
		Name string `json:"name"`
		URL  string `json:"url"`
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&configured); err != nil || configured == nil || dec.Decode(new(json.RawMessage)) != io.EOF {
		return nil, errors.New(`订阅白名单需为 JSON 数组，如 [{"name":"Go 博客","url":"https://go.dev/blog/feed.atom"}]`)
	}
	if len(configured) > maxSources {
		return nil, fmt.Errorf("订阅白名单最多包含 %d 个来源", maxSources)
	}
	sources := make([]source, 0, len(configured))
	for i, row := range configured {
		name := strings.TrimSpace(row.Name)
		if !validName(name) {
			return nil, fmt.Errorf("第 %d 个订阅源的名称无效：请使用 1～32 个文字、数字、空格、下划线、点或连字符", i+1)
		}
		for _, existing := range sources {
			if strings.EqualFold(existing.name, name) {
				return nil, fmt.Errorf("第 %d 个订阅源的名称重复", i+1)
			}
		}
		base := feed.ParseHTTPS(row.URL)
		if base == nil || base.Fragment != "" {
			return nil, fmt.Errorf("第 %d 个订阅源需要公开的 HTTPS 地址，不可带登录信息或网址片段", i+1)
		}
		sources = append(sources, source{name: name, address: base.String(), base: base})
	}
	return sources, nil
}

func validName(name string) bool {
	return name != "" && len(name) <= maxNameRunes*utf8.UTFMax && utf8.RuneCountInString(name) <= maxNameRunes && !strings.ContainsFunc(name, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !strings.ContainsRune(" _.-", r)
	})
}
