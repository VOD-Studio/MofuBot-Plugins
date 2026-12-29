package subscription

import (
	"strconv"
	"strings"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

// Targets 从宿主列出的聊天室里挑出可选目标，不用群的地址代替话题地址。
func Targets(rooms []plugin.ChatRoom, groupsOnly bool) []plugin.ChatRoom {
	var out []plugin.ChatRoom
	for _, room := range rooms {
		if selectable(room, groupsOnly) {
			out = append(out, room)
		}
	}
	return out
}

func selectable(room plugin.ChatRoom, groupsOnly bool) bool {
	return strings.EqualFold(room.Platform, "Telegram") && (!groupsOnly || !room.Direct) &&
		strings.TrimSpace(room.SiteID) != "" && strings.TrimSpace(room.RoomID) != ""
}

// Topic 从宿主的 Telegram 聊天室地址读出话题编号，只用于显示。
func Topic(room plugin.RoomRef) string {
	address, ok := strings.CutPrefix(room.RoomID, "telegram:")
	if !ok {
		platform, host := strings.CutPrefix(room.RoomID, "platform:pf_")
		if !host {
			return ""
		}
		account, rest, found := strings.Cut(platform, ":")
		if !found || account == "" || strings.ContainsAny(account, "/ \t\r\n") {
			return ""
		}
		address = rest
	}
	chat, topic, found := strings.Cut(address, "/")
	if !found {
		return ""
	}
	chatID, err := strconv.ParseInt(chat, 10, 64)
	if err != nil || chatID >= 0 {
		return ""
	}
	if n, err := strconv.ParseUint(topic, 10, 63); err != nil || n == 0 {
		return ""
	}
	return topic
}
