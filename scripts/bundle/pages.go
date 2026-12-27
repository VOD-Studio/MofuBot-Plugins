package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

// 与宿主的页面限制一致，避免上传后才发现无法安装或被截断。
func checkPages(m plugin.Manifest) error {
	if len(m.Pages) > 8 {
		return errors.New("每个插件最多提供 8 个后台页面")
	}
	if m.MinMofuBot != "" || len(m.Pages) != 0 {
		v, err := version(m.MinMofuBot)
		if err != nil || len(m.Pages) != 0 && slices.Compare(v[:], []int{0, 2, 16}) < 0 {
			return errors.New("min_mofubot 请用三段版本号，带页面时至少为 0.2.16")
		}
	}
	seen := make(map[string]bool)
	for _, page := range m.Pages {
		if !validID.MatchString(page.ID) || seen[page.ID] || strings.TrimSpace(page.Title) == "" {
			return fmt.Errorf("页面 %q 缺少标题、标识无效或重复", page.ID)
		}
		seen[page.ID] = true
		for _, lang := range languages {
			if strings.TrimSpace(page.Locales[lang]) == "" {
				return fmt.Errorf("页面 %s 缺少 %s 的标题", page.ID, lang)
			}
		}
	}
	return nil
}

type probe struct {
	send    *json.Encoder
	receive *json.Decoder
	id      int
}

func (p *probe) call(method string, params, result any) error {
	p.id++
	if err := p.send.Encode(map[string]any{"jsonrpc": "2.0", "id": p.id, "method": method, "params": params}); err != nil {
		return err
	}
	var reply struct {
		ID     int
		Result json.RawMessage
		Error  *struct{ Message string }
	}
	if err := p.receive.Decode(&reply); err != nil {
		return err
	}
	if reply.ID != p.id {
		return fmt.Errorf("%s 返回的请求编号不符：%d", method, reply.ID)
	}
	if reply.Error != nil {
		return fmt.Errorf("%s：%s", method, reply.Error.Message)
	}
	return json.Unmarshal(reply.Result, result)
}

func (p *probe) openPages(pages []plugin.PageInfo) error {
	for _, page := range pages {
		for _, lang := range append([]string{"en"}, languages...) {
			var content plugin.Page
			params := plugin.PageParams{Page: page.ID, Lang: lang}
			if err := p.call(plugin.MethodPage, params, &content); err != nil {
				return fmt.Errorf("页面 %s (%s)：%w", page.ID, lang, err)
			}
			if len(content.Sections) == 0 || len(content.Sections) > 24 {
				return fmt.Errorf("页面 %s (%s) 需要 1 至 24 个区块", page.ID, lang)
			}
			for _, s := range content.Sections {
				if len(s.Items) > 500 {
					return fmt.Errorf("页面 %s (%s) 单区块超过 500 行，请分页", page.ID, lang)
				}
			}
		}
	}
	return nil
}
