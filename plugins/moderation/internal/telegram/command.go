package telegram

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

const (
	AdminsOnly    = "只有群主和管理员能用这个命令。"
	GroupRequired = "这个命令要在支持群管理的 Telegram 群里用。"
)

// CommandDenial 现查发指令的人。SDK 只提供管理员身份，不提供他本人的删消息或封禁权限。
func CommandDenial(ctx context.Context, host *plugin.Host, s plugin.Scope) string {
	m := s.Message
	if m == nil || m.Direct || m.GroupID == "" {
		return GroupRequired
	}
	ok, err := ModerationRoom(ctx, host, m.Room, m.GroupID)
	if err != nil || !ok {
		return GroupRequired
	}
	// 匿名管理员以群的身份发言；不把关联频道当成能发指令的管理员。
	if IsChannel(m.Sender.ID) && !m.Sender.Manage || !Manages(ctx, host, m.Room, m.Sender.ID) {
		return AdminsOnly
	}
	return ""
}

var span = regexp.MustCompile(`^(\d{1,4})(m|h|d|分钟|小时|天)$`)

// Duration 认出“2h”“3 天”这样的时长。
func Duration(word string) (time.Duration, bool) {
	m := span.FindStringSubmatch(strings.ToLower(word))
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	unit := map[string]time.Duration{"m": time.Minute, "分钟": time.Minute, "h": time.Hour, "小时": time.Hour, "d": 24 * time.Hour, "天": 24 * time.Hour}[m[2]]
	return time.Duration(n) * unit, err == nil && n > 0
}

// Telegram 菜单会把机器人用户名附在命令后。只有纯命令免检，不能用它给广告打前缀。
var reportCommand = regexp.MustCompile(`(?i)^(?:/report(?:@[a-z0-9_]{1,29}bot)?|@[a-z0-9_]{1,29}bot\s+/?report)$`)

func IsReport(m plugin.ChatMessage) bool {
	return m.Forward == nil && m.Via == "" && m.Quote == "" && m.Album == "" && len(m.Links) == 0 && len(m.Attachments) == 0 &&
		reportCommand.MatchString(strings.TrimSpace(m.Text))
}

const ReplyToOriginal = "你回复的是举报命令。请直接回复被举报的原消息。"

const MaxSeconds = int64(365 * 24 * time.Hour / time.Second) // 与 Telegram 宿主的时长上限一致，不能被平台悄悄截短。

func ExternalChange(p plugin.MemberParams) (action, detail string) {
	if p.By.ID == "" || p.By.Self || p.By.ID == p.Person.ID {
		return "", ""
	}
	switch p.Change {
	case "restricted":
		return plugin.ModerateMute, "平台报告发言权限受限，具体期限未知"
	case "unrestricted":
		return plugin.ModerateUnmute, "平台报告解除发言限制"
	case plugin.MemberBanned:
		return plugin.ModerateBan, "平台报告成员状态为已封禁，具体期限未知"
	case "unbanned":
		return plugin.ModerateUnban, "平台报告解除封禁"
	case plugin.MemberChanged:
		return plugin.MemberChanged, "平台报告成员身份或权限变化"
	case plugin.MemberLeft:
		return plugin.MemberChanged, "平台报告由其他账户触发成员离群，未推断具体操作"
	}
	return "", ""
}
