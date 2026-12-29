// 构建每个插件的多平台安装包。只把通过原生进程初始化检查的程序放进包里。
package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

var targets = []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64"}

func main() {
	newOnly := flag.Bool("new", false, "只构建尚未发布的版本")
	flag.Parse()
	if err := build(*newOnly); err != nil {
		log.Fatal(err)
	}
}

func build(newOnly bool) error {
	list, err := manifests(newOnly)
	if err != nil {
		return err
	}
	work, err := os.MkdirTemp("", "mofubot-plugins-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	if err := os.MkdirAll("dist", 0o755); err != nil {
		return err
	}
	var sums strings.Builder
	if len(list) != 0 {
		// 仅在真正打包时准备工具，按最终二进制生成各平台清单，不包含测试和开发依赖。
		install := exec.Command("go", "install", "github.com/CycloneDX/cyclonedx-gomod/cmd/cyclonedx-gomod@v1.12.0")
		install.Env = append(os.Environ(), "GOBIN="+work)
		install.Stderr = os.Stderr
		if err := install.Run(); err != nil {
			return fmt.Errorf("准备 SBOM 工具：%w", err)
		}
		for _, platform := range targets {
			goos, arch, _ := strings.Cut(platform, "/")
			out := filepath.Join(work, platform)
			args := []string{"build", "-trimpath", "-buildvcs=false", "-ldflags=-s -w", "-o", out + string(os.PathSeparator)}
			for _, m := range list {
				args = append(args, "./plugins/"+m.ID)
			}
			cmd := exec.Command("go", args...)
			cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+goos, "GOARCH="+arch)
			cmd.Stderr = os.Stderr
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("%s: %w", platform, err)
			}
			for _, m := range list {
				binary := filepath.Join(out, m.ID)
				bom := exec.Command(filepath.Join(work, "cyclonedx-gomod"), "bin", "-json", "-noserial", "-notimestamp",
					"-std", "-version", m.Version, "-output", binary+".bom", binary)
				// bin 从环境取 PURL 的平台，不会从交叉编译的程序推断。
				bom.Env, bom.Stderr = cmd.Env, os.Stderr
				if err := bom.Run(); err != nil {
					return fmt.Errorf("%s %s SBOM：%w", m.ID, platform, err)
				}
				// 保留工具名和版本，不把构建机上的工具二进制摘要写进分发包。
				filter := exec.Command("jq", "-ceS", "del(.metadata.tools[].hashes)", binary+".bom")
				filter.Stderr = os.Stderr
				data, err := filter.Output()
				if err != nil {
					return fmt.Errorf("%s %s 整理 SBOM：%w", m.ID, platform, err)
				}
				if err := os.WriteFile(binary+".cdx.json", data, 0o644); err != nil {
					return err
				}
			}
		}
	}
	native := runtime.GOOS + "/" + runtime.GOARCH
	if !slices.Contains(targets, native) {
		return fmt.Errorf("需要在支持的平台验证插件，当前为 %s", native)
	}
	for _, m := range list {
		c, err := initialize(filepath.Join(work, native, m.ID), m)
		if err != nil {
			return fmt.Errorf("%s 初始化：%w", m.ID, err)
		}
		if err := checkCapabilities(m, c); err != nil {
			return fmt.Errorf("%s：%w", m.ID, err)
		}
		name := m.ID + "-" + m.Version + ".zip"
		file, err := os.Create(filepath.Join("dist", name))
		if err != nil {
			return err
		}
		hash := sha256.New()
		err = pack(io.MultiWriter(file, hash), work, m)
		closeErr := file.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		fmt.Fprintf(&sums, "%x  %s\n", hash.Sum(nil), name)
	}
	fmt.Print(sums.String())
	return os.WriteFile("dist/SHA256SUMS", []byte(sums.String()), 0o644)
}

func pack(dst io.Writer, work string, m plugin.Manifest) error {
	archive := zip.NewWriter(dst)
	add := func(name, source string, mode os.FileMode) error {
		f, err := os.Open(source)
		if err != nil {
			return err
		}
		defer f.Close()
		h := zip.FileHeader{Name: name, Method: zip.Deflate}
		h.SetMode(mode)
		w, err := archive.CreateHeader(&h)
		if err != nil {
			return err
		}
		_, err = io.Copy(w, f)
		return err
	}
	m.Command = nil
	m.Platforms = make(map[string][]string, len(targets))
	for _, target := range targets {
		name := "plugin-" + strings.ReplaceAll(target, "/", "-")
		m.Platforms[target] = []string{"./" + name}
		binary := filepath.Join(work, target, m.ID)
		if err := add(name, binary, 0o755); err != nil {
			return err
		}
		if err := add(name+".cdx.json", binary+".cdx.json", 0o644); err != nil {
			return err
		}
	}
	if err := add("LICENSE", "LICENSE", 0o644); err != nil {
		return err
	}
	if m.ID == "calendar" || m.ID == "slacking" {
		if err := add("LICENSE.lunar-go", "internal/dates/LICENSE.lunar-go", 0o644); err != nil {
			return err
		}
	}
	if m.ID == "moderation" {
		if err := add("LICENSE.gozxing", "plugins/moderation/internal/look/LICENSE.gozxing", 0o644); err != nil {
			return err
		}
	}
	// 停用时后台靠它列出命令和工具。
	if err := add("capabilities.json", filepath.Join("plugins", m.ID, "capabilities.json"), 0o644); err != nil {
		return err
	}
	// 独立前端（ui.app/1，如交互应用和小游戏）的静态资源目录，按路径排序保证校验和可复现。
	if err := addDir(archive, filepath.Join("plugins", m.ID, "web"), "web"); err != nil {
		return err
	}
	manifest, err := archive.Create("plugin.json")
	if err != nil {
		return err
	}
	if err := json.NewEncoder(manifest).Encode(m); err != nil {
		return err
	}
	return archive.Close()
}

func addDir(archive *zip.Writer, srcDir, dstPrefix string) error {
	info, err := os.Stat(srcDir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s 必须是目录", srcDir)
	}
	var files []string
	if err := filepath.WalkDir(srcDir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s 不能包含符号链接", path)
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s 不是普通文件", path)
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	}); err != nil {
		return err
	}
	slices.Sort(files)
	for _, rel := range files {
		f, err := os.Open(filepath.Join(srcDir, filepath.FromSlash(rel)))
		if err != nil {
			return err
		}
		h := zip.FileHeader{Name: dstPrefix + "/" + rel, Method: zip.Deflate}
		h.SetMode(0o644)
		w, err := archive.CreateHeader(&h)
		if err != nil {
			f.Close()
			return err
		}
		_, copyErr := io.Copy(w, f)
		closeErr := f.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

func initialize(program string, m plugin.Manifest) (c plugin.Capabilities, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dataDir, err := os.MkdirTemp("", "plugin-data-*")
	if err != nil {
		return c, err
	}
	defer os.RemoveAll(dataDir)
	cmd := exec.CommandContext(ctx, program)
	cmd.Dir, cmd.Stderr = dataDir, os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return c, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return c, err
	}
	if err := cmd.Start(); err != nil {
		return c, err
	}
	config := map[string]any{}
	for _, f := range m.Config {
		if f.Default != nil {
			config[f.Key] = f.Default
		}
	}
	var granted []string
	for _, perm := range m.Permissions {
		if !perm.Optional {
			granted = append(granted, perm.ID)
		}
	}
	params := plugin.InitializeParams{
		DataDir:  dataDir,
		Protocol: m.Protocol,
		Config:   config,
		Features: []string{
			plugin.FeatureStorage, plugin.FeatureTree, plugin.FeatureApp,
			plugin.FeatureState, plugin.FeatureBehavior, plugin.FeatureVoice,
			plugin.FeatureEvents, plugin.FeatureSchedule, plugin.FeatureNotify, plugin.FeatureServices,
			plugin.FeatureBackground, plugin.FeatureHealth,
			plugin.FeatureChat, plugin.FeatureModeration,
		},
		Granted: granted,
	}
	session := probe{send: json.NewEncoder(in), receive: json.NewDecoder(out)}
	if err = session.call(plugin.MethodInitialize, params, &c); err == nil {
		err = session.openPages(m.Pages)
	}
	in.Close()
	if err != nil {
		cancel()
	}
	waitErr := cmd.Wait()
	if err != nil {
		return c, err
	}
	return c, waitErr
}
