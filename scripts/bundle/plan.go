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

var validID = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`)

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
		data, err := os.ReadFile(filepath.Join("plugins", dir.Name(), "plugin.json"))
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

// 同一版本只认已发布的包。比较本插件和它实际用到的仓库内公共包，测试、文档不触发发版。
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
	paths, err := exec.Command("go", "list", "-deps", "-f", `{{if .Module}}{{if .Module.Main}}{{.Dir}}{{end}}{{end}}`, "./plugins/"+id).Output()
	if err != nil {
		return false, err
	}
	args := []string{"diff", "--quiet", "refs/tags/" + tag, "--", "plugins/" + id + "/plugin.json", ":(exclude)**/*_test.go"}
	for dir := range strings.SplitSeq(strings.TrimSpace(string(paths)), "\n") {
		args = append(args, filepath.Join(dir, "*.go"))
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
