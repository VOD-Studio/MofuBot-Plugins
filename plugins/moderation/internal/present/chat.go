package present

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/rules"
)

const AppealTip = "如有异议，请私聊机器人输入 /appeal。"

var labels = map[string]string{record.Undo: "撤销", record.Ignore: "没问题", record.Trust: "以后都放行", record.Delete: "删消息", record.Mute: "禁言", record.Hold: "限制发言", record.Kick: "移出群", record.Ban: "封禁"}

// Buttons 是管理员卡片上的按钮，太多了不好点，信任只在后台里。
func Buttons(c record.Case, id string) (rows [][]plugin.ChatButton) {
	var row []plugin.ChatButton
	for _, action := range c.Choices() {
		if action == record.Trust {
			continue
		}
		row = append(row, plugin.ChatButton{Text: labels[action], Data: "c:" + action + ":" + id})
		if len(row) == 2 {
			rows, row = append(rows, row), nil
		}
	}
	if row != nil {
		rows = append(rows, row)
	}
	return rows
}

func ChatName(p plugin.ChatPerson) string {
	out := plugin.EscapeChat(record.Clip(strings.TrimSpace(p.Name), 60))
	if out == "" {
		out = "没有名字的人"
	}
	if p.Username != "" {
		out += "（" + plugin.EscapeChat(p.Username) + "）" // 不写 @，免得叫到对方
	}
	return out
}

func Hours(hours int) string {
	if hours > 0 && hours%24 == 0 {
		return fmt.Sprintf("%d 天", hours/24)
	}
	return fmt.Sprintf("%d 小时", hours)
}

// Status 用一句话说现在怎么样了。
func Status(c record.Case) string {
	switch c.State {
	case record.Waiting:
		return "等管理员处理"
	case record.Trial:
		return "试运行，没有动手"
	case record.Ignored:
		return "没问题"
	case record.Undone:
		return "已经撤销"
	case record.Failed:
		return "没有成功：" + c.Note
	case record.Expired:
		return "处罚期限已到"
	}
	switch c.Action {
	case record.Mute:
		if c.Until > 0 && c.AppliedAt > 0 {
			return "已禁言 " + Duration(time.Duration(c.Until-time.Unix(0, c.AppliedAt).Unix())*time.Second)
		}
		if c.Hours == 0 {
			return "已禁言（无到期时间）"
		}
		return "已禁言 " + Hours(c.Hours)
	case record.Hold:
		return "已禁言，等管理员决定"
	case record.Warn:
		return "已警告"
	case record.Kick:
		return "已移出群"
	case record.Ban:
		return "已封禁"
	}
	return "已删消息"
}

var reasons = map[string]string{
	rules.Contact: "留联系方式", rules.Reach: "让人私聊", rules.Lure: "赚钱和福利", rules.Trade: "灰产", rules.Adult: "色情", rules.Gamble: "博彩", rules.Split: "把词拆开写", rules.Name: "名字像广告",
	rules.Invite: "拉人的网址", rules.Link: "没放行的网址", rules.Short: "看不出去哪的短网址", rules.Forward: "转发", rules.Quote: "引用别处的话", rules.Card: "名片", rules.Story: "动态", rules.Via: "借机器人发的",
	rules.Poll: "投票", rules.QR: "图片里的二维码", rules.Repeat: "刷屏", rules.Newcomer: "新人", rules.Custom: "你设的关键词", rules.Forbidden: "新人不能发网址和转发",
}

func why(hits []rules.Hit) string {
	out := make([]string, 0, len(hits))
	for _, h := range hits {
		text := reasons[h.Rule]
		if h.Detail != "" && h.Rule != rules.Name {
			text += "“" + record.Clip(strings.ReplaceAll(h.Detail, "\n", " "), 30) + "”"
		}
		out = append(out, text)
	}
	return strings.Join(out, "、")
}

func Card(c record.Case) string {
	title := map[string]string{record.KindAd: "拦下一条广告", record.KindReport: "有人举报", record.KindSuspect: "可能是广告"}[c.Kind]
	if title == "" {
		title = "处罚"
	}
	who := "谁：" + ChatName(c.Person)
	if c.Kind == record.KindReport {
		who = "被举报人：" + ChatName(c.Person)
		if c.Text != "" {
			who += " · " + plugin.EscapeChat(c.Person.ID)
		}
	}
	lines := []string{"**" + title + " · " + plugin.EscapeChat(Status(c)) + "**", "群：" + plugin.EscapeChat(c.RoomName), who}
	if (c.Kind == record.KindAd || c.Kind == record.KindCheck) && c.State == record.Waiting {
		action := labels[c.Action]
		if c.Action == record.Mute {
			action += " " + Hours(c.Hours)
		}
		lines = append(lines, "建议："+action+"（尚未对成员执行）")
	}
	if c.Text != "" {
		lines = append(lines, "说了："+plugin.EscapeChat(record.Clip(c.Text, 200)))
	}
	if len(c.Hits) > 0 {
		lines = append(lines, "原因："+plugin.EscapeChat(why(c.Hits)))
	}
	if c.Last != "" {
		lines = append(lines, "处理的人："+plugin.EscapeChat(c.Last))
	}
	if c.State == record.Done && (c.Action == record.Mute || c.Action == record.Hold || c.Action == record.Kick || c.Action == record.Ban) {
		lines = append(lines, AppealTip)
	}
	return strings.Join(lines, "\n")
}

func Duration(d time.Duration) string {
	if d < time.Hour || d%time.Hour != 0 {
		return strconv.Itoa(int(d.Minutes())) + " 分钟"
	}
	return Hours(int(d.Hours()))
}

func Label(action string) string { return labels[action] }
