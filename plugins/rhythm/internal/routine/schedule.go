package routine

import (
	"hash/fnv"
	"time"
)

type schedule struct {
	zone       *time.Location
	shift      int
	occasional bool
	onset      time.Time
}

// 每件事都能从打算聊到结果。不要替角色设定职业、家人或所在地。
var plans = [...]struct{ before, during, after string }{
	{"想把积攒的照片挑几张出来", "正在给照片分类，挑得有点慢", "选出了几张喜欢的照片，剩下的下次再整理"},
	{"打算抽空试试画一张小头像", "刚勾完头像的轮廓，在试配色", "头像画完了，最后选了暖色"},
	{"准备把看到一半的故事读完", "又读了几页，快到结尾了", "读完了之前没看完的故事，还在回味结尾"},
	{"准备清理一下桌面", "桌子刚收拾了一半，翻出了旧便签", "桌面总算清爽了，把翻出来的便签留了下来"},
	{"想试一次自己调的热饮", "在试新口味的热饮，第一杯有点甜", "第二杯少放了些糖，味道正好"},
	{"想用零碎时间折点纸星星", "折了几颗纸星星，还不太圆", "折完一小把纸星星，最后几颗比开头的好看"},
}

func (s schedule) note(now time.Time, site, persona string) string {
	local := now.In(s.zone)
	y, m, d := local.Date()
	// 以当地日历而非经过的 24 小时推进，跨夏令时也只走一天。
	date := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	h := fnv.New32a()
	h.Write([]byte(site))
	h.Write([]byte{0})
	h.Write([]byte(persona))
	seed := int64(h.Sum32())
	hour := (local.Hour() - s.shift + 24) % 24
	stage := s.coldDay(date, seed)
	// 夜猫子过了零点还没睡，手上做的是昨天的事。
	if local.Hour() < s.shift {
		date = date.AddDate(0, 0, -1)
	}
	weekend := date.Weekday() == time.Saturday || date.Weekday() == time.Sunday
	day := date.Unix() / 86400
	plan := plans[(seed+day)%int64(len(plans))]
	var activity string
	switch {
	case hour < 7 || hour >= 23:
		activity = "在睡觉，被叫到时还有些迷糊，闲聊可以简短些"
	case stage == 2:
		activity = "把今天的安排推迟了，正在安静休息"
	case hour < 9:
		activity = "刚起床，" + plan.before
	case hour < 12 && weekend:
		activity = "周末空闲，" + plan.during
	case hour < 12:
		activity = "手头有些事，晚点" + plan.before
	case hour < 14:
		activity = "午休中，" + plan.during
	case hour < 19:
		activity = plan.during
	case hour < 22:
		activity = plan.after
	default:
		activity = plan.after + "，准备睡了"
	}
	const guidance = "角色近况（虚构，仅在相关闲聊时参考，已有约定和人设优先；不要照念、反复诉苦或推断对方身体状况）："
	health := [...]string{"", "刚着凉，嗓子有点痒，想早点休息。", "昨天开始的感冒还没好，有些没精神。", "感冒已经好转，今天能慢慢恢复平时的安排了。"}
	return guidance + health[stage] + activity + "。"
}

func (s schedule) coldDay(date time.Time, seed int64) int {
	var days int64
	switch {
	case s.occasional:
		// 不按消息抽签。每个角色在各自的 6～10 周周期内只着凉一次。
		days = (date.Unix()/86400 + seed) % (42 + (seed/42)%29)
	case !s.onset.IsZero():
		days = (date.Unix() - s.onset.Unix()) / 86400
	default:
		return 0
	}
	if days >= 0 && days < 3 {
		return int(days) + 1
	}
	return 0
}
