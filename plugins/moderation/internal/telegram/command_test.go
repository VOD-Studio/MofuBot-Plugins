package telegram

import (
	"testing"
	"time"
)

func TestDuration(t *testing.T) {
	for word, want := range map[string]time.Duration{"30m": 30 * time.Minute, "2h": 2 * time.Hour, "3天": 72 * time.Hour, "7D": 7 * 24 * time.Hour, "0h": 0, "h": 0, "2": 0, "12345d": 0} {
		if got, ok := Duration(word); ok != (want > 0) || ok && got != want {
			t.Errorf("%s：%v %v", word, got, ok)
		}
	}
}
