package notice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
)

func TestNoticeHistoryKeepsRecentDeliveryResultsAndLastRelease(t *testing.T) {
	var h historyRecord
	at := time.Date(2026, time.December, 28, 0, 0, 0, 0, time.UTC)
	h.add(Delivery{At: at, Source: "resend", Kind: issue.OnPrerelease, Tag: "v1-rc.1", Sent: 2, Total: 2})
	for i := range 24 {
		h.add(Delivery{At: at.Add(time.Duration(i+1) * time.Minute), Source: "auto", Kind: issue.OnRelease, Tag: "v2", Failure: "refused", Sent: 1, Total: 2})
	}
	if h.LastRelease != "v1-rc.1" || len(h.Deliveries) != 20 || !h.Deliveries[0].At.Equal(at.Add(24*time.Minute)) || !h.Deliveries[19].At.Equal(at.Add(5*time.Minute)) {
		t.Fatalf("应只保留最近二十次结果，不应拿失败版本覆盖最后成功版本：%+v", h)
	}
}

func TestNoticeHistoryDoesNotGuessTagFromLegacyOutboxText(t *testing.T) {
	var b batch
	if err := json.Unmarshal([]byte(`{"title":"o/app","parts":[{"kind":"release","text":"正式版更新日志：token=private-value"}]}`), &b); err != nil {
		t.Fatal(err)
	}
	var h historyRecord
	h.sent(time.Unix(1, 0), b.Parts, nil, nil)
	if len(h.Deliveries) != 1 || h.Deliveries[0].Kind != issue.OnRelease || h.Deliveries[0].Tag != "" || h.LastRelease != "" {
		t.Fatalf("旧出站队列没有可信 Tag，不应从正文推测：%+v", h)
	}
}

func TestNoticeFailureClassifiesWithoutRetainingErrorText(t *testing.T) {
	for _, tc := range []struct {
		cause error
		want  string
	}{
		{gh.ErrToken, "token"}, {gh.ErrAccess, "access"}, {gh.ErrLimit, "limit"}, {gh.ErrOffline, "offline"},
		{context.DeadlineExceeded, "timeout"}, {plugin.ErrRefused, "refused"}, {plugin.ErrUnsupported, "unsupported"}, {plugin.ErrTooLarge, "too_large"},
		{ErrChanged, "changed"}, {ErrNoRelease, "no_release"}, {errors.New("内部错误"), "failed"},
	} {
		if got := Failure(fmt.Errorf("token=private-value：%w", tc.cause)); got != tc.want {
			t.Errorf("类别应是 %q，得到 %q", tc.want, got)
		}
	}
}
