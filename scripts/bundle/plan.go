package main

import (
	"bytes"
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

// languages 是除英文外必须写全的语言。
var languages = []string{"zh", "ja"}

// releaseNote 描述插件单个版本的更新说明：en/zh/ja 给后台版本选择器看，details 给 GitHub Release 展示具体改动。
type releaseNote struct {
	En         string   `json:"en"`
	Zh         string   `json:"zh"`
	Ja         string   `json:"ja"`
	MinMofuBot string   `json:"min_mofubot,omitempty"`
	Details    []string `json:"details,omitempty"`
}

// checkText 检查名称、说明和配置项的写法，以及当前版本的更新说明。
func checkText(root string, m plugin.Manifest, requireDetails bool) error {
	if m.Icon == "" || m.Network == nil {
		return errors.New("请写明 icon 和 network，不联网时 network 写 []")
	}
	if err := checkPages(m); err != nil {
		return err
	}
	if err := checkUI(root, m); err != nil {
		return err
	}
	for _, ch := range m.Channels {
		ch = strings.TrimSpace(ch)
		if ch != "*" && !validID.MatchString(ch) {
			return fmt.Errorf("支持的渠道名称不合法：%q", ch)
		}
	}
	for _, lang := range languages {
		if text := m.Locales[lang]; text.Name == "" || text.Description == "" {
			return fmt.Errorf("缺少 %s 的名称或说明", lang)
		}
		for _, f := range m.Config {
			if text := f.Locales[lang]; text.Label == "" || (text.Help == "") != (f.Help == "") {
				return fmt.Errorf("配置项 %s 缺少 %s 的写法", f.Key, lang)
			}
		}
	}
	for _, perm := range m.Permissions {
		if perm.Reason == "" {
			continue
		}
		for _, lang := range languages {
			if strings.TrimSpace(perm.Locales[lang]) == "" {
				return fmt.Errorf("权限 %s 缺少 %s 的说明", perm.ID, lang)
			}
		}
	}
	return checkNotes(root, m, requireDetails)
}

func checkNotes(root string, m plugin.Manifest, requireDetails bool) error {
	data, err := os.ReadFile(filepath.Join(root, "notes.json"))
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var notes map[string]releaseNote
	if err := dec.Decode(&notes); err != nil {
		return fmt.Errorf("notes.json：%w", err)
	}
	for ver, note := range notes {
		if _, err := version(ver); err != nil {
			return fmt.Errorf("notes.json：%w", err)
		}
		for i, item := range note.Details {
			if strings.TrimSpace(item) == "" {
				return fmt.Errorf("notes.json 中 %s 的第 %d 条 details 不能为空", ver, i+1)
			}
		}
	}
	current, ok := notes[m.Version]
	if !ok {
		return fmt.Errorf("notes.json 缺少 %s 的更新说明", m.Version)
	}
	if current.MinMofuBot != m.MinMofuBot {
		return errors.New("notes.json 中当前版本的 min_mofubot 与 plugin.json 不一致")
	}
	for _, field := range []struct {
		lang string
		text string
	}{
		{"en", current.En},
		{"zh", current.Zh},
		{"ja", current.Ja},
	} {
		if strings.TrimSpace(field.text) == "" {
			return fmt.Errorf("notes.json 缺少 %s 的 %s 更新说明", m.Version, field.lang)
		}
	}
	if requireDetails && len(current.Details) == 0 {
		return fmt.Errorf("notes.json 缺少 %s 的 details 变更详情，请分条写清具体改动", m.Version)
	}
	return nil
}

// 页面由清单声明，其余能力由运行中的插件提供。聊天命令不是必选项。
func checkCapabilities(m plugin.Manifest, c plugin.Capabilities) error {
	if len(c.Commands)+len(c.Hooks)+len(c.Tools)+len(c.Models)+len(c.Events)+len(c.Services)+len(m.Pages)+len(m.UI) == 0 && !c.Health {
		return errors.New("插件没有提供任何能力")
	}
	if err := checkCommands(c.Commands); err != nil {
		return err
	}
	for _, lang := range languages {
		for _, cmd := range c.Commands {
			if cmd.Locales[lang] == "" {
				return fmt.Errorf("命令 %s 缺少 %s 的说明", cmd.Name, lang)
			}
		}
		for _, tool := range c.Tools {
			if tool.Locales[lang] == "" {
				return fmt.Errorf("工具 %s 缺少 %s 的标题", tool.Name, lang)
			}
		}
	}
	written, err := os.ReadFile(filepath.Join("plugins", m.ID, "capabilities.json"))
	if err != nil {
		return err
	}
	actual, err := formatCapabilities(c)
	if err != nil {
		return err
	}
	if !bytes.Equal(written, actual) {
		return errors.New("capabilities.json 过时了，用 make capabilities 重新生成")
	}
	return nil
}

func formatCapabilities(c plugin.Capabilities) ([]byte, error) {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	err := enc.Encode(c)
	return out.Bytes(), err
}

func checkCommands(commands []plugin.CommandInfo) error {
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

func hasReleaseTags() bool {
	out, err := exec.Command("git", "tag", "--list", "*/v*").Output()
	return err == nil && len(bytes.TrimSpace(out)) > 0
}

func hasTag(id, ver string) bool {
	return exec.Command("git", "show-ref", "--verify", "--quiet", "refs/tags/"+id+"/v"+ver).Run() == nil
}

func manifests(newOnly bool) ([]plugin.Manifest, error) {
	dirs, err := os.ReadDir("plugins")
	if err != nil {
		return nil, err
	}
	checkDetails := newOnly || hasReleaseTags()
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
		requireDetails := checkDetails && !hasTag(m.ID, m.Version)
		if err := checkText(root, m, requireDetails); err != nil {
			return nil, fmt.Errorf("%s：%w", dir.Name(), err)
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

// 只比较插件自身的代码、共享内部包、嵌入文件和清单。
// 外部模块（例如插件 SDK）升级时不强迫未改动的插件发版；确实需要随依赖修复重打包时，手动提高受影响插件的版本号。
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
{{end}}{{end}}{{end}}`
	list := exec.Command("go", "list", "-deps", "-f", inputs, "./plugins/"+id)
	list.Env = append(os.Environ(), "CGO_ENABLED=0")
	list.Stderr = os.Stderr
	paths, err := list.Output()
	if err != nil {
		return false, err
	}
	ref := "refs/tags/" + tag
	args := []string{"diff", "--quiet", ref, "--", "plugins/" + id + "/plugin.json", "plugins/" + id + "/capabilities.json", "plugins/" + id + "/web", ":(exclude)**/*_test.go"}
	for line := range strings.SplitSeq(string(paths), "\n") {
		kind, value, _ := strings.Cut(line, " ")
		switch kind {
		case "dir":
			args = append(args, filepath.Join(value, "*.go"))
		case "file":
			args = append(args, value)
		}
	}
	if err := exec.Command("git", args...).Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return false, fmt.Errorf("%s 的内容有变化，请提高 plugin.json 的版本号", id)
		}
		return false, err
	}
	untracked, err := exec.Command("git", "ls-files", "--others", "--exclude-standard", "--", "plugins/"+id+"/web").Output()
	if err != nil {
		return false, err
	}
	if len(bytes.TrimSpace(untracked)) != 0 {
		return false, fmt.Errorf("%s 的内容有变化，请提高 plugin.json 的版本号", id)
	}
	return true, nil
}
