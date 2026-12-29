package present

import (
	"fmt"
	"strconv"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
)

// Language 按后台的语言选一种写法。
type Language string

func (l Language) Say(zh, en, ja string) string {
	switch l {
	case "", "zh": // 聊天平台不一定提供语言，沿用群管其他命令的中文。
		return zh
	case "ja":
		return ja
	}
	return en
}

func (l Language) Action(c record.Case, would bool) string {
	hours := strconv.Itoa(c.Hours)
	pick := func(zh, en, ja string) string {
		if !would && l == "zh" {
			return "已" + zh
		}
		return l.Say(zh, en, ja)
	}
	switch c.Action {
	case record.Mute:
		if c.Kind == record.KindExternal {
			return l.Say("Telegram 权限受限", "Restricted on Telegram", "Telegram での権限制限")
		}
		if c.Until > 0 && c.AppliedAt > 0 {
			seconds := c.Until - time.Unix(0, c.AppliedAt).Unix()
			if seconds > 0 && seconds%3600 != 0 {
				minutes := strconv.FormatInt(seconds/60, 10)
				return pick("禁言 "+minutes+" 分钟", "mute "+minutes+"m", minutes+" 分ミュート")
			}
		}
		if c.Hours == 0 {
			return pick("禁言", "mute", "ミュート")
		}
		return pick("禁言 "+Hours(c.Hours), "mute "+hours+"h", hours+" 時間ミュート")
	case record.Hold:
		return pick("禁言，等管理员决定", "mute until an admin decides", "管理者が決めるまでミュート")
	case record.Kick:
		return pick("移出群", "remove", "退出")
	case record.Ban:
		return pick("封禁", "ban", "BAN")
	case record.Warn:
		return pick("警告", "warn", "警告")
	case plugin.ModerateUnmute:
		return l.Say("Telegram 限制解除", "Telegram restrictions lifted", "Telegram での制限を解除")
	case plugin.ModerateUnban:
		return pick("解除封禁", "unbanned", "BAN 解除")
	case "changed":
		return pick("记录身份变更", "membership changed", "メンバー権限変更")
	case record.Delete:
		return pick("删消息", "delete", "削除")
	}
	return l.Say("已记录", "Recorded", "記録済み")
}

func (l Language) Kind(kind string) string {
	switch kind {
	case record.KindSuspect:
		return l.Say("可能是广告", "Maybe an ad", "広告かも")
	case record.KindReport:
		return l.Say("有人举报", "Reported", "通報")
	case record.KindManual:
		return l.Say("管理员处罚", "By an admin", "管理者の操作")
	case record.KindName:
		return l.Say("进群的名字", "Name on joining", "参加時の名前")
	case record.KindCheck:
		return l.Say("没有通过入群验证", "Didn't pass the join check", "参加確認を通過せず")
	case record.KindExternal:
		return l.Say("Telegram 群内操作（机器人没有执行）", "External Telegram action (not by this bot)", "Telegram 側の操作（ボットは実行していません）")
	}
	return l.Say("广告", "Ad", "広告")
}

func (l Language) AppealStatus(state string) string {
	switch state {
	case record.AppealPending:
		return l.Say("等待复核", "Awaiting review", "審査待ち")
	case record.AppealAccepted:
		return l.Say("申诉通过", "Appeal accepted", "申立てを承認")
	case record.AppealRejected:
		return l.Say("申诉驳回", "Appeal denied", "申立てを却下")
	default:
		return l.Say("可申诉", "Can appeal", "申立て可能")
	}
}

func (l Language) AppealLine(id string, c record.Case) string {
	return fmt.Sprintf("%s · %s UTC · %s · %s · %s", id, time.Unix(c.At, 0).UTC().Format("2006-01-02 15:04"), record.Clip(c.RoomName, 60), l.Action(c, false), l.AppealStatus(c.AppealState))
}

func (l Language) PanelDenied() string {
	return l.Say("无法打开面板。请让本群管理员重新使用 /moderation。", "Panel unavailable. A current group admin can reopen it with /moderation.", "パネルを開けません。現在のグループ管理者が /moderation で開き直してください。")
}
