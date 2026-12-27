package personal

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

func TestSeparateSpeakersAndSitesAcrossRestarts(t *testing.T) {
	params := plugin.InitializeParams{DataDir: t.TempDir()}
	var first, restarted Store[int]
	if err := first.Init(t.Context(), nil, params); err != nil {
		t.Fatal(err)
	}
	user := plugin.Scope{SiteID: "a/b", Speaker: "c", Room: true, Owner: "room"}
	increment := func(n *int) error { (*n)++; return nil }
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if err := first.Update(user, increment); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if err := first.Update(user, func(n *int) error { *n = 0; return errors.New("取消") }); err == nil {
		t.Fatal("取消更新后仍报告成功")
	}
	if err := restarted.Init(t.Context(), nil, params); err != nil {
		t.Fatal(err)
	}
	user.Owner = "other-room"
	if n, err := restarted.Load(user); err != nil || n != 10 {
		t.Fatalf("重启后计数 = %d, %v", n, err)
	}
	for _, s := range []plugin.Scope{{SiteID: "a/b", Speaker: "d"}, {SiteID: "a", Speaker: "b/c"}, {SiteID: "a", Speaker: "c"}} {
		if n, err := restarted.Load(s); err != nil || n != 0 {
			t.Fatalf("跨身份读取到 %d, %v", n, err)
		}
	}
	if err := restarted.Update(plugin.Scope{SiteID: "a/b", Owner: "room"}, increment); err == nil {
		t.Fatal("不应以群身份写个人记录")
	}
}

func TestCorruptRecordIsNotOverwritten(t *testing.T) {
	params := plugin.InitializeParams{DataDir: t.TempDir()}
	var store Store[int]
	if err := store.Init(t.Context(), nil, params); err != nil {
		t.Fatal(err)
	}
	user := plugin.Scope{SiteID: "site", Speaker: "user"}
	set := func(n *int) error { *n = 1; return nil }
	if err := store.Update(user, set); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(params.DataDir)
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	path := filepath.Join(params.DataDir, files[0].Name())
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.Update(user, set); err == nil {
		t.Fatal("不应覆盖损坏的记录")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "{" {
		t.Fatal(string(data), err)
	}
}
