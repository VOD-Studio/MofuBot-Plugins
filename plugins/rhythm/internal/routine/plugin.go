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
	var day schedule
	return &plugin.Plugin{
		Init: func(_ context.Context, _ *plugin.Host, p plugin.InitializeParams) error {
			var err error
			day, err = configure(p.Config)
			return err
		},
		Context: func(_ context.Context, s plugin.Scope) (string, error) {
			return day.note(time.Now(), s.SiteID, s.Persona), nil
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
