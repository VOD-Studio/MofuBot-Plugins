package policy

import (
	"context"
	"slices"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/rules"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

// 其他的设置。
const (
	NoticeAds  = "ads"
	NoticeAll  = "all"
	NoticeKeep = "keep"

	TellAdmins = "admins"
	TellRoom   = "room"
	TellNone   = "none"
)

// Settings 是一个群的规则，零值不能直接用，从 Defaults 开始改。
type Settings struct {
	// Off 表示不看这个群。
	Off bool `json:"off,omitempty"`
	// GlobalPause 暂停所有群的自动管理，包括使用独立设置的群；仅全局设置保存此项。
	GlobalPause bool `json:"global_pause,omitempty"`
	// Enforce 为假时是试运行：只记录，不动手。
	Enforce  bool     `json:"enforce,omitempty"`
	Level    string   `json:"level"`
	Words    []string `json:"words,omitempty"`
	Allow    []string `json:"allow"`
	NewLinks bool     `json:"new_links,omitempty"`
	// NewHours 是进群多久以内算新人。来了 OldDays 天、说过 OldMessages 句的是老成员，不检查，OldDays 为 0 时没有老成员。
	NewHours    int `json:"new_hours"`
	OldDays     int `json:"old_days"`
	OldMessages int `json:"old_messages"`
	// Steps 是第一次、第二次和第三次以后怎么罚，超过 ForgetDays 天的不算。
	Steps      [3]string `json:"steps"`
	MuteHours  int       `json:"mute_hours"`
	ForgetDays int       `json:"forget_days"`
	// Check 让新人先点一下才能发言。超时会结束临时禁言，建议移出；CheckKeep 改为建议禁言。
	Check        bool `json:"check,omitempty"`
	CheckMinutes int  `json:"check_minutes"`
	CheckKeep    bool `json:"check_keep,omitempty"`
	// Notices 是怎么处理“某人加入了群组”，Tell 是处罚以后告诉谁。
	Notices   string `json:"notices"`
	Tell      string `json:"tell"`
	Daily     bool   `json:"daily,omitempty"`
	DailyLang string `json:"daily_lang,omitempty"`
	// Pictures 是每天最多让模型读几张图片，0 表示不读。二维码不用模型，一直会看。
	Pictures int `json:"pictures"`
}

// Defaults 是刚装上的规则，从宽：先试运行，封禁留给人决定。
func Defaults() Settings {
	return Settings{
		Level: rules.Normal, Allow: slices.Clone(rules.Allowed), NewHours: 24, OldDays: 7, OldMessages: 20,
		Steps: [3]string{record.Delete, record.Mute, record.Hold}, MuteHours: 24, ForgetDays: 30, CheckMinutes: 5, Notices: NoticeAds, Tell: TellAdmins, Pictures: 50,
	}
}

func (s Settings) Automatic() bool { return !s.Off && !s.GlobalPause }

func (s Settings) Verifies() bool { return s.Automatic() && s.Enforce && s.Check }

func (s Settings) Rules() rules.Config {
	return rules.Config{Level: s.Level, Words: s.Words, Allow: s.Allow, NewLinks: s.NewLinks}
}

// SharedKey 是没有自己规则的群用的那一份。
const SharedKey = "default"

var SettingsStore = plugin.Collection[Settings]{Name: "settings", Scope: plugin.PerPlugin}

// Read 返回一个群现在用的规则，own 表示有自己的一份。
func Read(ctx context.Context, host *plugin.Host, group telegram.Group) (s Settings, own bool, err error) {
	shared, found, err := SettingsStore.Get(ctx, host, SharedKey)
	if err != nil {
		return s, false, err
	}
	if group.GroupID != "" {
		if s, own, err = SettingsStore.Get(ctx, host, group.Key()); own || err != nil {
			s.GlobalPause = shared.GlobalPause
			return s, own, err
		}
	}
	if !found {
		return Defaults(), false, nil
	}
	return shared, false, nil
}

func Key(group telegram.Group) string {
	if group.GroupID == "" {
		return SharedKey
	}
	return group.Key()
}

// Change contains the requested settings operation. Edit validates and applies a
// submitted form against the current settings while the caller serializes policy changes.
type Change struct {
	Key, Action string
	On, HasOn   bool
	Edit        func(*Settings) bool
}
