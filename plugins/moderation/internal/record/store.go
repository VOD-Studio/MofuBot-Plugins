package record

import (
	"context"
	"fmt"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/storage"
)

var Cases = plugin.Collection[Case]{Name: "cases", Scope: plugin.PerPlugin}

// CheckLift verifies that the record is not superseded by a later restriction.
func CheckLift(ctx context.Context, host *plugin.Host, id string, c Case, op string, now func() time.Time) error {
	newer := false
	var banID string
	var lastBan Case
	err := storage.Each(ctx, host, Cases, "", func(e plugin.Entry[Case]) bool {
		v := e.Value
		if e.Key == id || v.Group != c.Group || v.Person.ID != c.Person.ID {
			return true
		}
		same := func(action string) bool {
			if op == plugin.ModerateUnmute {
				return action == Mute || action == Hold || action == plugin.ModerateUnmute
			}
			return action == Ban || action == plugin.ModerateUnban
		}
		applied := v.State == Done || v.State == Undone || v.State == Expired
		if same(v.Mutation) || same(v.Action) && applied && NewerDecision(v, e.Key, c, id) {
			newer = true
			return false
		}
		if op == plugin.ModerateUnmute {
			if v.Mutation == Ban {
				newer = true
				return false
			}
			if applied && (v.Action == Ban || v.Action == plugin.ModerateUnban) &&
				(banID == "" || NewerDecision(v, e.Key, lastBan, banID)) {
				banID, lastBan = e.Key, v
			}
		}
		return true
	})
	if err != nil {
		return fmt.Errorf("%w: %w", plugin.ErrRefused, err)
	}
	// Telegram 的成员权限接口不是只改一项；已有封禁时不从禁言记录改权限。
	if newer || lastBan.Action == Ban && lastBan.State == Done && (lastBan.Until == 0 || lastBan.Until > now().Unix()) {
		return fmt.Errorf("%w: %w", plugin.ErrRefused, ErrNewer)
	}
	return nil
}

const longMute = int64(24 * time.Hour / time.Second)

func HighRisk(action string, seconds int64) bool {
	return action == Ban || action == Kick || action == Hold || action == Mute && (seconds == 0 || seconds >= longMute)
}
