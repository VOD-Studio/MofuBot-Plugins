package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

func TestCapabilitiesWithoutChatCommands(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("plugins/optional", 0o700); err != nil {
		t.Fatal(err)
	}
	m := plugin.Manifest{ID: "optional"}
	check := func(c plugin.Capabilities) error {
		t.Helper()
		raw, err := formatCapabilities(c)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile("plugins/optional/capabilities.json", raw, 0o600); err != nil {
			t.Fatal(err)
		}
		return checkCapabilities(m, c)
	}
	if err := check(plugin.Capabilities{}); err == nil {
		t.Error("接受了什么能力都没有的插件")
	}
	if err := check(plugin.Capabilities{Hooks: []string{"context"}}); err != nil {
		t.Errorf("只补充聊天背景不需要命令：%v", err)
	}
	if err := check(plugin.Capabilities{Events: []string{"message.created"}}); err != nil {
		t.Errorf("只订阅事件不需要命令：%v", err)
	}
	if err := check(plugin.Capabilities{Health: true}); err != nil {
		t.Errorf("只提供诊断检查不需要命令：%v", err)
	}
	m.Pages = []plugin.PageInfo{{ID: "queue", Title: "Queue"}}
	if err := check(plugin.Capabilities{}); err != nil {
		t.Errorf("独立后台页面不需要命令：%v", err)
	}
}

func TestCommandNamespace(t *testing.T) {
	if err := checkCommands([]plugin.CommandInfo{{Name: "bili_updates", Aliases: []string{"updates2"}}}); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []plugin.CommandInfo{
		{Name: "中文"},
		{Name: "bili", Aliases: []string{"动态"}},
		{Name: "bili", Aliases: []string{"bili"}},
		{Name: "other", Aliases: []string{"bili_list"}},
		{Name: "/watchlist"},
		{Name: "watch list"},
		{Name: "1watch"},
	} {
		if err := checkCommands([]plugin.CommandInfo{{Name: "bili_list"}, cmd}); err == nil {
			t.Errorf("接受了无效或冲突的命令：%v", cmd)
		}
	}
}

func TestPluginLayoutRejectsFlatBusinessFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "internal", "quote"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"main.go", "main_test.go", "internal/quote/quote.go"} {
		if err := os.WriteFile(filepath.Join(root, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := checkLayout(root); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "quote.go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := checkLayout(root); err == nil {
		t.Fatal("业务文件不应直接放在插件根目录")
	}
}

// 每个插件都能启动，提交的 capabilities.json 与它真正提供的一致，各语言写全。
//
// 改了命令或工具之后运行 make capabilities 重新生成。
func TestPlugins(t *testing.T) {
	t.Chdir("../..")
	list, err := manifests(false)
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	if out, err := exec.Command("go", "build", "-o", bin+string(os.PathSeparator), "./plugins/...").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, m := range list {
		t.Run(m.ID, func(t *testing.T) {
			c, err := initialize(filepath.Join(bin, m.ID), m)
			if err != nil {
				t.Fatal(err)
			}
			if os.Getenv("UPDATE") != "" {
				raw, err := formatCapabilities(c)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join("plugins", m.ID, "capabilities.json"), raw, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := checkCapabilities(m, c); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestPageCompatibility(t *testing.T) {
	page := plugin.PageInfo{ID: "board", Title: "Schedule", Locales: map[string]string{"zh": "放送表", "ja": "放送予定"}}
	m := plugin.Manifest{MinMofuBot: "0.2.16", Pages: []plugin.PageInfo{page}}
	if err := checkPages(m); err != nil {
		t.Fatal(err)
	}
	for _, minVersion := range []string{"", "0.2.9", "0.2.15", "bad"} {
		m.MinMofuBot = minVersion
		if err := checkPages(m); err == nil {
			t.Errorf("带页面的插件不应推荐给 %q", minVersion)
		}
	}
	m.MinMofuBot = "0.2.19"
	m.Pages = append(m.Pages, page)
	if err := checkPages(m); err == nil {
		t.Error("同一地址不能指向两个页面")
	}
}

func TestVersionOrder(t *testing.T) {
	old, err := version("1.9.99")
	if err != nil {
		t.Fatal(err)
	}
	next, err := version("1.10.0")
	if err != nil || slices.Compare(next[:], old[:]) <= 0 {
		t.Fatalf("1.10.0 不是新版：%v", err)
	}
	for _, invalid := range []string{"v1.2.3", "1.0", "01.0.1", "1.-2.3", "1.2.3/other"} {
		if _, err := version(invalid); err == nil {
			t.Errorf("接受了 %q", invalid)
		}
	}
}

func TestPackSelectsCorrectExecutable(t *testing.T) {
	work := t.TempDir()
	t.Chdir(work)
	if err := os.MkdirAll("plugins/weather", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("plugins/weather/capabilities.json", []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("LICENSE", []byte("license"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, target := range targets {
		if err := os.MkdirAll(target, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(target, "weather"), []byte(target), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(target, "weather.cdx.json"), []byte("SBOM "+target), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	if err := pack(&buf, work, plugin.Manifest{ID: "weather", Command: []string{"./plugin"}, Channels: []string{"telegram"}}); err != nil {
		t.Fatal(err)
	}
	r, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	read := func(name string) []byte {
		t.Helper()
		f, err := r.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		data, err := io.ReadAll(f)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	var manifest plugin.Manifest
	if err := json.Unmarshal(read("plugin.json"), &manifest); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(manifest.Channels, []string{"telegram"}) {
		t.Errorf("安装包没有保留 channels：%v", manifest.Channels)
	}
	if string(read("capabilities.json")) != "{}" {
		t.Error("安装包没有带上命令和工具的清单")
	}
	if len(manifest.Command) != 0 {
		t.Fatal("未知平台不应误用默认架构")
	}
	for _, platform := range targets {
		cmd := manifest.Platforms[platform]
		if len(cmd) != 1 || string(read(filepath.Clean(cmd[0]))) != platform {
			t.Fatalf("%s 没有正确的程序：%v", platform, cmd)
		}
		if string(read(filepath.Clean(cmd[0])+".cdx.json")) != "SBOM "+platform {
			t.Errorf("%s 的依赖清单和程序不匹配", platform)
		}
	}
}

func TestCheckChannels(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "notes.json"), []byte(`{"1.0.0":{"en":"ok","zh":"好","ja":"ok"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	base := plugin.Manifest{
		ID:      "demo",
		Version: "1.0.0",
		Icon:    "eye",
		Network: []string{},
		Locales: map[string]plugin.ManifestText{
			"zh": {Name: "示例", Description: "说明"},
			"ja": {Name: "デモ", Description: "説明"},
		},
	}
	for _, valid := range [][]string{nil, {"*"}, {"telegram"}, {"site", "telegram"}} {
		m := base
		m.Channels = valid
		if err := checkText(root, m, false); err != nil {
			t.Errorf("合法渠道 %v 被拒绝：%v", valid, err)
		}
	}
	for _, invalid := range [][]string{{""}, {"Telegram"}, {"site/1"}} {
		m := base
		m.Channels = invalid
		if err := checkText(root, m, false); err == nil {
			t.Errorf("非法渠道 %v 应被拒绝", invalid)
		}
	}
}

func TestCheckNotes(t *testing.T) {
	root := t.TempDir()
	m := plugin.Manifest{ID: "demo", Version: "1.1.0", MinMofuBot: "0.2.35"}
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, "notes.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	legacy := `{"1.1.0":{"min_mofubot":"0.2.35","en":"Adds feature","zh":"新增功能","ja":"機能を追加"}}`
	write(legacy)
	if err := checkNotes(root, m, false); err != nil {
		t.Fatalf("已发布旧版不应强制要求 details：%v", err)
	}
	if err := checkNotes(root, m, true); err == nil {
		t.Error("未发布新版缺少 details 时应报错")
	}

	write(`{"1.1.0":{"min_mofubot":"0.2.35","en":"Adds feature","zh":"新增功能","ja":"機能を追加","details":["新增某项能力"]}}`)
	if err := checkNotes(root, m, true); err != nil {
		t.Fatalf("带 details 的新版应通过：%v", err)
	}

	write(`{"1.1.0":{"min_mofubot":"0.2.35","en":"Adds feature","zh":"新增功能","ja":"機能を追加","details":["  "]}}`)
	if err := checkNotes(root, m, true); err == nil {
		t.Error("空白的 details 条目应被拒绝")
	}

	write(`{"1.1.0":{"min_mofubot":"0.2.35","en":"Adds feature","zh":"新增功能","ja":"機能を追加","detail":["拼写错误"]}}`)
	if err := checkNotes(root, m, true); err == nil {
		t.Error("未知字段应被拒绝")
	}
}

func TestPublishedIgnoresExternalModChanges(t *testing.T) {
	work := t.TempDir()
	t.Chdir(work)
	run := func(name string, args ...string) {
		t.Helper()
		cmd := exec.Command(name, args...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s %v: %v\n%s", name, args, err, out)
		}
	}
	write := func(rel, content string) {
		t.Helper()
		path := filepath.Join(work, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/testplugins\n\ngo 1.24\n")
	write("go.sum", "example.com/sdk v1.0.0 h1:aaa=\n")
	write("internal/shared/shared.go", "package shared\n\nfunc Value() string { return \"v1\" }\n")
	write("plugins/demo/plugin.json", `{"id":"demo","version":"1.0.0"}`)
	write("plugins/demo/capabilities.json", `{}`)
	write("plugins/demo/main.go", "package main\n\nimport \"example.com/testplugins/internal/shared\"\n\nfunc main() { _ = shared.Value() }\n")

	run("git", "init", "-q")
	run("git", "config", "user.name", "tester")
	run("git", "config", "user.email", "test@example.org")
	run("git", "add", ".")
	run("git", "commit", "-q", "-m", "initial")
	run("git", "tag", "demo/v1.0.0")

	// 外部模块摘要、测试文件与插件文档变化不应迫使未改动插件升版。
	write("go.sum", "example.com/sdk v1.1.0 h1:bbb=\n")
	write("plugins/demo/main_test.go", "package main\n")
	write("plugins/demo/README.md", "# Demo\n")
	already, err := published("demo", [3]int{1, 0, 0})
	if err != nil || !already {
		t.Fatalf("仅外部依赖、测试或文档变化应视为已发布：already=%v err=%v", already, err)
	}

	// 插件依赖的共享内部包变化时，仍需提高版本号。
	write("internal/shared/shared.go", "package shared\n\nfunc Value() string { return \"v2\" }\n")
	if _, err := published("demo", [3]int{1, 0, 0}); err == nil {
		t.Error("共享内部包变化后应要求提高版本号")
	}

	// 恢复共享包、修改插件自身代码时，也应要求提高版本号。
	write("internal/shared/shared.go", "package shared\n\nfunc Value() string { return \"v1\" }\n")
	write("plugins/demo/main.go", "package main\n\nimport \"example.com/testplugins/internal/shared\"\n\nfunc main() { println(shared.Value()) }\n")
	if _, err := published("demo", [3]int{1, 0, 0}); err == nil {
		t.Error("插件源码变化后应要求提高版本号")
	}

	// 恢复插件源码，新增未暂存或已提交的独立前端 web/ 文件时，也应要求提高版本号。
	write("plugins/demo/main.go", "package main\n\nimport \"example.com/testplugins/internal/shared\"\n\nfunc main() { _ = shared.Value() }\n")
	write("plugins/demo/web/index.html", "<!doctype html><html></html>\n")
	if _, err := published("demo", [3]int{1, 0, 0}); err == nil {
		t.Error("新增未追踪的独立前端 web/ 资源后应要求提高版本号")
	}
	run("git", "add", "plugins/demo/web/index.html")
	run("git", "commit", "-q", "-m", "add web frontend")
	if _, err := published("demo", [3]int{1, 0, 0}); err == nil {
		t.Error("提交独立前端 web/ 资源后应要求提高版本号")
	}
}

func TestCheckUIAndPackWebAssets(t *testing.T) {
	work := t.TempDir()
	t.Chdir(work)
	if err := os.MkdirAll("plugins/mini/web/assets", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("plugins/mini/capabilities.json", []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("plugins/mini/web/index.html", []byte("<h1>Hi</h1>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("plugins/mini/web/assets/app.js", []byte("console.log('ok')"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("LICENSE", []byte("MIT"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, target := range targets {
		if err := os.MkdirAll(target, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(target, "mini"), []byte(target), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(target, "mini.cdx.json"), []byte("SBOM "+target), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	m := plugin.Manifest{
		ID:         "mini",
		Version:    "1.0.0",
		MinMofuBot: "0.2.36",
		Requires:   []string{plugin.FeatureApp},
		UI: []plugin.UIInfo{{
			ID:       "game",
			At:       plugin.AtApp,
			Audience: plugin.ForRoom,
			View:     plugin.ViewApp,
			Entry:    "index.html",
			Title:    "Mini Game",
			Locales:  map[string]string{"zh": "小游戏", "ja": "ミニゲーム"},
		}},
	}
	if err := checkUI("plugins/mini", m); err != nil {
		t.Fatalf("合法的 ui.app/1 清单应通过校验：%v", err)
	}

	noReq := m
	noReq.Requires = nil
	if err := checkUI("plugins/mini", noReq); err == nil {
		t.Error("未声明 ui.app/1 能力时应校验失败")
	}

	badPlace := m
	badPlace.UI = []plugin.UIInfo{{
		ID:       "game",
		At:       plugin.AtSettings,
		Audience: plugin.ForRoom,
		View:     plugin.ViewApp,
		Entry:    "index.html",
		Title:    "Mini Game",
		Locales:  map[string]string{"zh": "小游戏", "ja": "ミニゲーム"},
	}}
	if err := checkUI("plugins/mini", badPlace); err == nil {
		t.Error("不允许的位置与观众组合应校验失败")
	}

	bad := m
	bad.UI = []plugin.UIInfo{{
		ID:       "game",
		At:       plugin.AtApp,
		Audience: plugin.ForRoom,
		View:     plugin.ViewApp,
		Entry:    "missing.html",
		Title:    "Mini Game",
		Locales:  map[string]string{"zh": "小游戏", "ja": "ミニゲーム"},
	}}
	if err := checkUI("plugins/mini", bad); err == nil {
		t.Error("缺少 web/ 入口文件时应校验失败")
	}

	var buf bytes.Buffer
	if err := pack(&buf, work, m); err != nil {
		t.Fatalf("打包带 web/ 的插件失败：%v", err)
	}
	r, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	wantFiles := map[string]string{
		"web/index.html":    "<h1>Hi</h1>",
		"web/assets/app.js": "console.log('ok')",
	}
	for name, want := range wantFiles {
		f, err := r.Open(name)
		if err != nil {
			t.Fatalf("安装包缺少 %s：%v", name, err)
		}
		data, err := io.ReadAll(f)
		f.Close()
		if err != nil || string(data) != want {
			t.Fatalf("%s 内容不符：got=%q err=%v", name, data, err)
		}
	}
}
