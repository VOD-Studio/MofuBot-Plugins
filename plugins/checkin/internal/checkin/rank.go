package checkin

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

const (
	rankLimit    = 10
	maxNameRunes = 24
)

type rankEntry struct {
	name   string
	points int
}

func (c *checkin) rank(ctx context.Context, args string, scope plugin.Scope) (plugin.Result, error) {
	if strings.TrimSpace(args) != "" {
		return plugin.Result{Text: "用法：/排行（不带参数）"}, nil
	}
	return c.withLedger(ctx, scope, func(data *ledger) (string, bool) {
		if len(data.Members) == 0 {
			return "这里还没有签到记录，可以用 /签到 开始。", false
		}
		if !scope.Room {
			return fmt.Sprintf("你的私聊签到积分：%d 积分。", data.Members[scope.Speaker].Points), false
		}
		return leaderboard(data.Members), false
	})
}

func leaderboard(members map[string]member) string {
	var leaders [rankLimit]rankEntry
	count := 0
	for _, person := range members {
		name := person.Name
		if name == "" {
			name = "匿名成员"
		}
		entry := rankEntry{name: name, points: person.Points}
		i, _ := slices.BinarySearchFunc(leaders[:count], entry, compareRanks)
		if i == len(leaders) {
			continue
		}
		count = min(count+1, len(leaders))
		copy(leaders[i+1:count], leaders[i:count-1])
		leaders[i] = entry
	}
	var out strings.Builder
	fmt.Fprintf(&out, "本群累计积分榜（前 %d 位）\n\n```\n", rankLimit)
	place := 1
	for i, leader := range leaders[:count] {
		if i > 0 && leader.points != leaders[i-1].points {
			place = i + 1
		}
		fmt.Fprintf(&out, "第 %d 名｜%s · %d 积分\n", place, leader.name, leader.points)
	}
	out.WriteString("```")
	return out.String()
}

func compareRanks(a, b rankEntry) int {
	if order := cmp.Compare(b.points, a.points); order != 0 {
		return order
	}
	return strings.Compare(a.name, b.name)
}

func displayName(scope plugin.Scope) string {
	name := strings.TrimSpace(scope.UserName)
	// 名字缺失或上游用账号标识当名字时，不能退回到显示标识。
	if len(name) > 512 || name == scope.Speaker || name == strings.TrimPrefix(scope.Speaker, "user:") {
		return ""
	}
	var out strings.Builder
	count, space := 0, false
	for _, char := range name {
		switch {
		case unicode.IsSpace(char):
			space = count > 0
		case unicode.IsControl(char) || unicode.Is(unicode.Cf, char):
		default:
			if space {
				if count == maxNameRunes-1 {
					return out.String()
				}
				out.WriteByte(' ')
				count++
				space = false
			}
			out.WriteRune(char)
			count++
			if count == maxNameRunes {
				return out.String()
			}
		}
	}
	return out.String()
}
