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
			if err := checkCapabilities(m.ID, c); err != nil {
				t.Error(err)
			}
		})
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
	if err := pack(&buf, work, plugin.Manifest{ID: "weather", Command: []string{"./plugin"}}); err != nil {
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
