package telegram

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

// Group 指明一个群。分话题的群每个话题是一个聊天室，规则和处罚按群算。
type Group struct {
	SiteID  string `json:"site_id"`
	GroupID string `json:"group_id"`
}

func (g Group) Key() string { return g.SiteID + "|" + g.GroupID }

func (g Group) PersonKey(id string) string { return g.Key() + "|" + id }

func ParseGroup(key string) Group {
	site, group, _ := strings.Cut(key, "|")
	return Group{site, group}
}

// RoomAccount distinguishes different bots at the same site. The SDK's
// room reference contains the host's platform account ID before the chat ID.
func RoomAccount(room plugin.RoomRef) (account, chat string, ok bool) {
	plain, prefixed := strings.CutPrefix(room.RoomID, "platform:")
	account, chat, split := strings.Cut(plain, ":")
	return account, chat, prefixed && split && room.SiteID != "" && account != "" && chat != ""
}

func Human(p plugin.ChatPerson) (string, bool) {
	id, ok := strings.CutPrefix(p.ID, "telegram:")
	n, err := strconv.ParseInt(id, 10, 64)
	return id, ok && err == nil && n > 0 && strconv.FormatInt(n, 10) == id && !p.Automated && !p.Self
}

func DirectAccount(room plugin.RoomRef, p plugin.ChatPerson) (string, bool) {
	account, chat, roomOK := RoomAccount(room)
	id, personOK := Human(p)
	return account, roomOK && personOK && chat == id
}

func IsChannel(person string) bool { return strings.Contains(person, ":-") }

// Groups 列出能管的群，分话题的只算一个。
func Groups(ctx context.Context, host *plugin.Host) ([]plugin.ChatRoom, error) {
	list, err := host.ChatRooms(ctx, plugin.ChatRoomsParams{})
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	return slices.DeleteFunc(list, func(r plugin.ChatRoom) bool {
		key := Group{r.SiteID, r.GroupID}.Key()
		if !supportsModeration(r) || seen[key] {
			return true
		}
		seen[key] = true
		return false
	}), nil
}

func supportsModeration(r plugin.ChatRoom) bool {
	return !r.Direct && r.Moderation && r.Platform == "Telegram"
}

var errRoomBinding = errors.New("moderation room unavailable")

func BoundGroup(ctx context.Context, host *plugin.Host, room plugin.RoomRef) (Group, error) {
	account, chat, ok := RoomAccount(room)
	if !ok {
		return Group{}, errRoomBinding
	}
	rooms, err := host.ChatRooms(ctx, plugin.ChatRoomsParams{Room: &room})
	if err != nil {
		return Group{}, err
	}
	chat, _, _ = strings.Cut(chat, "/")
	for _, v := range rooms {
		if v.RoomRef != room || !supportsModeration(v) {
			continue
		}
		group := Group{v.SiteID, v.GroupID}
		groupAccount, groupChat, ok := RoomAccount(plugin.RoomRef{SiteID: v.SiteID, RoomID: v.GroupID})
		if ok && account == groupAccount && chat == groupChat && strings.HasPrefix(groupChat, "-") {
			return group, nil
		}
	}
	return Group{}, errRoomBinding
}

func ModerationRoom(ctx context.Context, host *plugin.Host, room plugin.RoomRef, group string) (bool, error) {
	rooms, err := host.ChatRooms(ctx, plugin.ChatRoomsParams{Room: &room})
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(rooms, func(r plugin.ChatRoom) bool {
		return r.RoomRef == room && r.GroupID == group && supportsModeration(r)
	}), nil
}

func Manages(ctx context.Context, host *plugin.Host, room plugin.RoomRef, person string) bool {
	p, err := currentPerson(ctx, host, room, person)
	return err == nil && p.Manage
}
