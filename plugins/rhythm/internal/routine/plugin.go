package routine

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"
	_ "time/tzdata" // 精简镜像也需要完整时区表。

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

func New() *plugin.Plugin {
	return newWithClock(time.Now)
}

func newWithClock(now func() time.Time) *plugin.Plugin {
	var (
		day      schedule
		hasState bool
	)
	return &plugin.Plugin{
		Init: func(_ context.Context, _ *plugin.Host, p plugin.InitializeParams) error {
			var err error
			day, err = configure(p.Config)
			hasState = p.HasFeature(plugin.FeatureState)
			return err
		},
		State: func(_ context.Context, in plugin.StateParams) (plugin.StateSnapshot, error) {
			return day.snapshot(now(), in.Scope.SiteID, in.Scope.PersonaID, in.Scope.Persona), nil
		},
		Context: func(_ context.Context, s plugin.Scope) (string, error) {
			if hasState {
				// 新宿主已从 StateSnapshot.Behavior.ContextNote 获取近况，避免重复注入。
				return "", nil
			}
			return day.note(now(), s.SiteID, cmp.Or(s.PersonaID, s.Persona)), nil
		},
	}
}

func configure(config map[string]any) (schedule, error) {
	option := func(key string) string {
		s, _ := config[key].(string)
		return strings.TrimSpace(s)
	}
	loc, err := time.LoadLocation(cmp.Or(option("timezone"), "Asia/Shanghai"))
	if err != nil {
		return schedule{}, fmt.Errorf("角色所在时区无效：%w", err)
	}
	s := schedule{zone: loc}
	switch option("routine") {
	case "early":
		s.shift = -1
	case "", "standard":
	case "late":
		s.shift = 2
	default:
		return schedule{}, fmt.Errorf("作息请填 early、standard 或 late")
	}
	switch cold := option("cold"); cold {
	case "auto", "":
		s.occasional = true
	case "off":
	default:
		start, err := time.Parse(time.DateOnly, cold)
		if err != nil {
			return schedule{}, fmt.Errorf("模拟感冒请填 auto、off 或有效日期（年-月-日）")
		}
		s.onset = start
	}
	return s, nil
}
