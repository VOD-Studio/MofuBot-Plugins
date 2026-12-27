package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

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
