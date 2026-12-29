package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

// 与宿主的页面限制一致，避免上传后才发现无法安装或被截断。
func checkPages(m plugin.Manifest) error {
	if len(m.Pages) > 8 {
		return errors.New("每个插件最多提供 8 个后台页面")
	}
	if m.MinMofuBot != "" || len(m.Pages) != 0 || len(m.UI) != 0 {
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

var uiPlaces = map[string][]string{
	plugin.AtSettings: {plugin.ForAdmin},
	plugin.AtOverview: {plugin.ForAdmin},
	plugin.AtRobot:    {plugin.ForAdmin},
	plugin.AtApp:      {plugin.ForAdmin, plugin.ForUser, plugin.ForSite, plugin.ForRoom},
	plugin.AtToolbar:  {plugin.ForUser},
	plugin.AtMessage:  {plugin.ForUser},
}

// checkUI 校验插件声明的 ui（组件树 ui.tree/1 与独立前端 ui.app/1）。
func checkUI(root string, m plugin.Manifest) error {
	if len(m.UI) > 16 {
		return errors.New("每个插件最多声明 16 个界面")
	}
	seen := make(map[string]bool, len(m.UI))
	seenApp := make(map[string]bool, 4)
	for _, u := range m.UI {
		if !validID.MatchString(u.ID) || seen[u.ID] || strings.TrimSpace(u.Title) == "" {
			return fmt.Errorf("界面 %q 缺少标题、标识无效或重复", u.ID)
		}
		seen[u.ID] = true
		if !slices.Contains(uiPlaces[u.At], u.Audience) {
			return fmt.Errorf("界面 %s 不能放在 %q 给 %q 看", u.ID, u.At, u.Audience)
		}
		if u.At == plugin.AtApp {
			if seenApp[u.Audience] {
				return fmt.Errorf("每种观众最多声明一个独立应用：%s", u.Audience)
			}
			seenApp[u.Audience] = true
		}
		for _, lang := range languages {
			if strings.TrimSpace(u.Locales[lang]) == "" {
				return fmt.Errorf("界面 %s 缺少 %s 的标题", u.ID, lang)
			}
		}
		switch u.View {
		case "", plugin.ViewTree:
			if u.Entry != "" {
				return fmt.Errorf("界面 %s 声明了 entry，view 应写为 app", u.ID)
			}
		case plugin.ViewApp:
			if u.At == plugin.AtToolbar || u.At == plugin.AtMessage {
				return fmt.Errorf("界面 %s 只是按钮位置，不能使用独立前端 view=app", u.ID)
			}
			if !slices.Contains(m.Requires, plugin.FeatureApp) {
				return fmt.Errorf("界面 %s 使用了独立前端，requires 需声明 %s", u.ID, plugin.FeatureApp)
			}
			entry := cmp.Or(u.Entry, "index.html")
			if !filepath.IsLocal(entry) || path.Clean(entry) != entry || path.Ext(entry) != ".html" {
				return fmt.Errorf("界面 %s 的 entry 必须是 web/ 目录下的 .html 文件：%q", u.ID, entry)
			}
			full := filepath.Join(root, "web", filepath.FromSlash(entry))
			info, err := os.Stat(full)
			if err != nil || !info.Mode().IsRegular() {
				return fmt.Errorf("界面 %s 缺少独立前端入口文件 %s", u.ID, filepath.ToSlash(full))
			}
		default:
			return fmt.Errorf("界面 %s 使用了不支持的视图类型 %q", u.ID, u.View)
		}
		if (u.Audience == plugin.ForSite || u.Audience == plugin.ForRoom) && !slices.Contains(m.Requires, plugin.FeatureApp) {
			return fmt.Errorf("界面 %s 面向 %s 观众，requires 需声明 %s", u.ID, u.Audience, plugin.FeatureApp)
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
