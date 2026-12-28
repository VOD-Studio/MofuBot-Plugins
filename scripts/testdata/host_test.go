package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/VOD-Studio/mofubot/internal/plugin"
	sdk "github.com/VOD-Studio/mofubot/sdk/plugin"
)

// 通过宿主实际的管理接口安装。全部启动后再验页面，覆盖同一后台同时装多个应用。
func TestOfficialArchives(t *testing.T) {
	dir := os.Getenv("MOFU_PACKAGES")
	sums, err := os.ReadFile(filepath.Join(dir, "SHA256SUMS"))
	if err != nil || len(sums) == 0 {
		t.Fatalf("没有待验收的安装包：%v", err)
	}
	h := newHarness(t)
	var manifests []sdk.Manifest
	for line := range strings.Lines(string(sums)) {
		_, file, ok := strings.Cut(strings.TrimSpace(line), "  ")
		if !ok || filepath.Base(file) != file || !strings.HasSuffix(file, ".zip") {
			t.Fatalf("安装包名称无效：%q", file)
		}
		archive, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		var v plugin.View
		if code := h.admin("POST", "plugins", archive, &v); code != 200 || v.Settings.Enabled || v.State != plugin.StateStopped {
			t.Fatalf("%s 安装失败或默认启用：%d %s", file, code, v.State)
		}
		m := v.Manifest
		if m.ID+"-"+m.Version+".zip" != file {
			t.Fatalf("%s 的清单与文件名不符", file)
		}
		t.Log("启用", file)
		if code := h.admin("PUT", "plugins/"+m.ID, []byte(`{"enabled":true,"access":"all"}`), nil); code != 200 {
			t.Fatalf("%s 启用失败：%d", file, code)
		}
		h.eventually(m.ID+" 启动", func() bool {
			v, err := h.app.Plugins.Get(m.ID)
			if err != nil || v.State == plugin.StateFailed {
				t.Fatalf("%s 启动失败：%v %s", m.ID, err, v.Error)
			}
			return v.State == plugin.StateRunning
		})
		manifests = append(manifests, m)
	}
	for _, m := range manifests {
		for _, screen := range m.UI {
			if screen.Audience != sdk.ForAdmin || screen.At != sdk.AtApp || screen.View == sdk.ViewApp {
				continue
			}
			for _, lang := range []string{"zh", "en", "ja"} {
				request := plugin.Screen{Lang: lang}
				paths := []string{"/"}
				for i := 0; i < len(paths); i++ {
					request.Route.Path = paths[i]
					viewer := sdk.Viewer{Audience: sdk.ForAdmin, Admin: true}
					page, err := h.app.Plugins.OpenScreen(t.Context(), m.ID, screen.ID, viewer, request)
					if err != nil || page.View == nil || len(page.View.Children) == 0 {
						t.Fatalf("%s %s %s 打开失败：%v", m.ID, lang, paths[i], err)
					}
					// 后台对列表和时间线直接调用 items.map 或 items.length。宿主校验允许 nil，但浏览器无法显示。
					raw, err := json.Marshal(page.View)
					if err != nil || bytes.Contains(raw, []byte(`"items":null`)) || bytes.Contains(raw, []byte(`"type":"failed"`)) {
						t.Fatalf("%s %s %s 返回了无法显示的界面：%v %s", m.ID, lang, paths[i], err, raw)
					}
					request.Instance = page.Instance
					if i == 0 {
						for _, nav := range page.View.Nav {
							if nav.To != "/" {
								paths = append(paths, nav.To)
							}
						}
					}
				}
			}
		}
		var off plugin.View
		if code := h.admin("PUT", "plugins/"+m.ID, []byte(`{"enabled":false,"access":"all"}`), &off); code != 200 || off.State != plugin.StateStopped || off.Settings.Enabled {
			t.Fatalf("%s 停用失败：%d %s", m.ID, code, off.State)
		}
	}
}
