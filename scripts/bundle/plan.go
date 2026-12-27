package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

var (
	validID     = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`)
	commandName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)
)

func checkLayout(root string) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	var main, internal bool
	for _, entry := range entries {
		name := entry.Name()
		switch {
		case name == "internal" && entry.IsDir():
			internal = true
		case name == "main.go" && !entry.IsDir():
			main = true
		case name == "go.mod":
			return fmt.Errorf("%s 请复用仓库根目录的 go.mod", root)
		case strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go"):
			return fmt.Errorf("%s 请移入插件的 internal/ 业务包", filepath.Join(root, name))
		}
	}
	if !main || !internal {
		return fmt.Errorf("%s 需要 main.go 入口和 internal/ 业务包", root)
	}
	return nil
}

func checkCommands(commands []plugin.CommandInfo) error {
	if len(commands) == 0 {
		return errors.New("插件未提供命令")
	}
	seen := make(map[string]bool, len(commands))
	for _, cmd := range commands {
		for _, name := range append([]string{cmd.Name}, cmd.Aliases...) {
			if !commandName.MatchString(name) || seen[name] {
				return fmt.Errorf("命令或别名 %q 不符合英文命名规范或已重复", name)
			}
			seen[name] = true
		}
	}
	return nil
}

func version(text string) ([3]int, error) {
	var parts [3]int
	values := strings.Split(text, ".")
	if len(values) != len(parts) {
		return parts, fmt.Errorf("需要数字三段版本号：%q", text)
	}
	for i, value := range values {
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || strconv.Itoa(n) != value {
			return parts, fmt.Errorf("无效版本号：%q", text)
		}
		parts[i] = n
	}
	return parts, nil
}

func manifests(newOnly bool) ([]plugin.Manifest, error) {
	dirs, err := os.ReadDir("plugins")
	if err != nil {
		return nil, err
	}
	var list []plugin.Manifest
	for _, dir := range dirs {
		if !dir.IsDir() {
			continue
		}
		root := filepath.Join("plugins", dir.Name())
		if err := checkLayout(root); err != nil {
			return nil, err
		}
		data, err := os.ReadFile(filepath.Join(root, "plugin.json"))
		if err != nil {
			return nil, err
		}
		var m plugin.Manifest
		if err := json.Unmarshal(data, &m); err != nil {
			return nil, fmt.Errorf("%s: %w", dir.Name(), err)
		}
		if !validID.MatchString(m.ID) || m.ID != dir.Name() || m.Protocol != plugin.ProtocolVersion || m.Name == "" || m.Description == "" || m.Author == "" {
			return nil, fmt.Errorf("%s 的插件清单无效", dir.Name())
		}
		v, err := version(m.Version)
		if err != nil {
			return nil, err
		}
		if newOnly {
			already, err := published(m.ID, v)
			if err != nil {
				return nil, err
			}
			if already {
				continue
			}
		}
		list = append(list, m)
	}
	return list, nil
}

// 只比较插件实际引用的代码、嵌入文件和外部模块，其他插件的依赖升级不影响这个版本。
func published(id string, next [3]int) (bool, error) {
	prefix := id + "/v"
	tags, err := exec.Command("git", "tag", "--list", prefix+"*").Output()
	if err != nil {
		return false, err
	}
	var tag string
	for _, name := range strings.Fields(string(tags)) {
		v, err := version(strings.TrimPrefix(name, prefix))
		if err != nil {
			return false, err
		}
		switch slices.Compare(next[:], v[:]) {
		case -1:
			return false, fmt.Errorf("%s 不能回退到已发布版本之前", name)
		case 0:
			tag = name
		}
	}
	if tag == "" {
		return false, nil
	}
	const inputs = `{{with .Module}}{{if .Main}}dir {{$.Dir}}
{{range $.EmbedFiles}}file {{$.Dir}}/{{.}}
{{end}}{{else}}sum {{.Path}} {{.Version}} {{.Sum}}
{{end}}{{end}}`
	list := exec.Command("go", "list", "-deps", "-f", inputs, "./plugins/"+id)
	list.Env = append(os.Environ(), "CGO_ENABLED=0")
	list.Stderr = os.Stderr
	paths, err := list.Output()
	if err != nil {
		return false, err
	}
	ref := "refs/tags/" + tag
	old, err := exec.Command("git", "show", ref+":go.sum").Output()
	if err != nil {
		return false, err
	}
	sums := make(map[string]bool)
	for line := range strings.SplitSeq(string(old), "\n") {
		sums[line] = true
	}
	args := []string{"diff", "--quiet", ref, "--", "plugins/" + id + "/plugin.json", ":(exclude)**/*_test.go"}
	for line := range strings.SplitSeq(string(paths), "\n") {
		kind, value, _ := strings.Cut(line, " ")
		switch kind {
		case "dir":
			args = append(args, filepath.Join(value, "*.go"))
		case "file":
			args = append(args, value)
		case "sum":
			if !sums[value] {
				return false, fmt.Errorf("%s 的依赖已变化，请提高 plugin.json 的版本号：%s", id, value)
			}
		}
	}
	if err := exec.Command("git", args...).Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return false, fmt.Errorf("%s 的内容有变化，请提高 plugin.json 的版本号", id)
		}
		return false, err
	}
	return true, nil
}
