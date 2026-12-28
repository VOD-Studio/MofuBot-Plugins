package activity

import (
	"errors"
	"os"
	"sync"
	"testing"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

func TestActivityCommit(t *testing.T) {
	s := &Store[int]{Dir: t.TempDir()}
	room := plugin.Scope{SiteID: "a/b", Owner: "c"}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			_, err := s.Do(room, func(i *int) (string, bool, error) {
				*i++
				return "", true, nil
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	_, err := s.Do(room, func(i *int) (string, bool, error) {
		*i = 0
		return "", true, errors.New("取消")
	})
	if err == nil {
		t.Fatal("不应报告成功")
	}
	reopened := &Store[int]{Dir: s.Dir}
	for scope, want := range map[plugin.Scope]int{room: 8, {SiteID: "a", Owner: "b/c"}: 0} {
		_, err := reopened.Do(scope, func(i *int) (string, bool, error) {
			if *i != want {
				t.Errorf("%v: got %d, want %d", scope, *i, want)
			}
			return "", false, nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestFailedSaveDoesNotReportSuccess(t *testing.T) {
	s := &Store[int]{Dir: t.TempDir()}
	if err := os.Remove(s.Dir); err != nil {
		t.Fatal(err)
	}
	out, err := s.Do(plugin.Scope{SiteID: "a", Owner: "b"}, func(*int) (string, bool, error) {
		return "已签到", true, nil
	})
	if err == nil || out.Text != "" {
		t.Fatalf("误报成功：%+v, %v", out, err)
	}
}
