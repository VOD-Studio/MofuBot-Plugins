package guard

import (
	"context"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/policy"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/storage"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

func (g *Guard) changePolicy(ctx context.Context, change policy.Change) (bool, error) {
	g.policy.Lock()
	reload, release, err := g.savePolicy(ctx, change)
	g.policy.Unlock()
	for _, key := range release {
		warn("没有解开验证禁言", g.settleCheck(ctx, key))
	}
	return reload, err
}

func (g *Guard) savePolicy(ctx context.Context, change policy.Change) (bool, []string, error) {
	key := change.Key
	group := telegram.ParseGroup(key)
	set, own, err := policy.Read(ctx, g.host, group)
	if err != nil {
		return false, nil, err
	}
	if key != "" && !own && change.Action != "own" {
		return true, nil, nil // 别人刚改回共用的规则
	}
	next := set
	switch change.Action {
	case "own":
		if key == "" || own {
			return true, nil, nil
		}
	case "share":
		if key == "" {
			return false, nil, nil
		}
		next, _, err = policy.Read(ctx, g.host, telegram.Group{})
		if err != nil {
			return false, nil, err
		}
	case "enforce":
		next.Enforce = change.On
	case "pause":
		if key != "" || !change.HasOn || change.On == set.GlobalPause {
			return true, nil, nil
		}
		next.GlobalPause = change.On
	default:
		if !change.Edit(&next) {
			return false, nil, nil
		}
	}

	var release []string
	pauseChanged := set.GlobalPause != next.GlobalPause
	pausing := pauseChanged && next.GlobalPause
	if !pausing && (pauseChanged || set.Verifies() != next.Verifies() || (set.Verifies() && set.CheckKeep != next.CheckKeep)) {
		release, err = g.stopChecks(ctx, group, pauseChanged)
		if err != nil {
			return false, release, err
		}
	}
	at := policy.Key(group)
	if change.Action == "share" {
		err = policy.SettingsStore.Delete(ctx, g.host, at)
	} else {
		if key != "" {
			next.GlobalPause = false // 群的独立规则不储存全局开关。
		}
		err = policy.SettingsStore.Put(ctx, g.host, at, next)
	}
	if err != nil {
		return false, release, err
	}
	g.policySeq++
	g.changes[at] = g.policySeq
	if pauseChanged {
		g.pauseVersion = g.policySeq
	}
	if pausing {
		// 先停掉新的自动操作；即使暂时不能遍历旧验证，后台仍会按已暂停状态补清。
		release, err = g.stopChecks(ctx, group, true)
	}
	return true, release, err
}

// stopChecks 先存下取消验证，再改设置；即使重新开启也不会恢复旧验证。
func (g *Guard) stopChecks(ctx context.Context, group telegram.Group, all bool) (release []string, err error) {
	prefix := ""
	if group.GroupID != "" {
		prefix = group.Key() + "|"
	}
	var stopped error
	owns := map[telegram.Group]bool{}
	err = storage.Each(ctx, g.host, pending, prefix, func(e plugin.Entry[Pending]) bool {
		p := e.Value
		if p.Resolution == checkDone {
			return true
		}
		if group.GroupID == "" && !all {
			own, known := owns[p.Group]
			if !known {
				_, own, stopped = policy.SettingsStore.Get(ctx, g.host, p.Key())
				if stopped != nil {
					return false
				}
				owns[p.Group] = own
			}
			if own {
				return true
			}
		}
		if p.Resolution != checkRelease {
			p.Resolution = checkRelease
			if stopped = pending.Put(ctx, g.host, e.Key, p); stopped != nil {
				return false
			}
		}
		release = append(release, e.Key)
		return true
	})
	if stopped != nil {
		return release, stopped
	}
	return release, err
}
