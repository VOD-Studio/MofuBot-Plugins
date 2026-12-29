package telegram

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

var ErrTargetRequired = errors.New("回复对方的一条消息再发这个命令，或者写上 @用户名。")

// UsernameCandidates visits historical member IDs; Telegram is authoritative for the current handle.
type UsernameCandidates func(context.Context, *plugin.Host, Group, string, func(string) bool) error

func Replied(ctx context.Context, host *plugin.Host, m *plugin.ChatMessage) (*plugin.ChatMessage, error) {
	list, err := host.ChatMessages(ctx, plugin.ChatMessagesParams{Room: m.Room, IDs: []string{m.ReplyTo}})
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errors.New("找不到那条消息，可能已经删掉，或者是我来之前发的。写上 @用户名 再试试。")
	}
	if len(list) != 1 || list[0].ID != m.ReplyTo || list[0].Room != m.Room || list[0].GroupID != m.GroupID || list[0].Sender.ID == "" {
		return nil, errors.New("无法确认原消息和发言人，没有处理。")
	}
	return &list[0], nil
}

func currentPerson(ctx context.Context, host *plugin.Host, room plugin.RoomRef, id string) (plugin.ChatPerson, error) {
	if id == "" {
		return plugin.ChatPerson{}, ErrTargetRequired
	}
	list, err := host.ChatPeople(ctx, plugin.ChatPeopleParams{Room: room, ID: id})
	if err != nil {
		return plugin.ChatPerson{}, err
	}
	if len(list) == 0 {
		return plugin.ChatPerson{}, nil // 已经不在群里，和查询失败不同。
	}
	if len(list) != 1 || list[0].ID != id {
		return plugin.ChatPerson{}, errors.New("没有确认对方现在的身份。")
	}
	return list[0], nil
}

func touchable(p plugin.ChatPerson) error {
	if p.Self || p.Manage {
		return errors.New("不能处罚群主、管理员和我自己。")
	}
	return nil
}

func ConfirmTarget(ctx context.Context, host *plugin.Host, room plugin.RoomRef, saved plugin.ChatPerson, allowLeft bool) (plugin.ChatPerson, error) {
	p, err := currentPerson(ctx, host, room, saved.ID)
	if err != nil {
		return p, err
	}
	if p.ID == "" {
		if allowLeft {
			return saved, nil
		}
		return p, errors.New("对方已经不在群里。")
	}
	// 频道的查询结果只有身份和管理状态。
	p.Name = cmp.Or(p.Name, saved.Name)
	return p, touchable(p)
}

var errHandle = errors.New("没法确认现在谁在用这个用户名。请回复对方的消息；解除历史处罚也可以用记录里的 Telegram 编号。")

// named 用历史成员作为候选，只接受平台实时确认的用户名。
func named(ctx context.Context, host *plugin.Host, group Group, room plugin.RoomRef, handle string, candidates UsernameCandidates) (plugin.ChatPerson, error) {
	var match plugin.ChatPerson
	var lookupErr error
	err := candidates(ctx, host, group, handle, func(id string) bool {
		p, err := currentPerson(ctx, host, room, id)
		if err != nil {
			lookupErr = err
			return false
		}
		if p.ID != "" && strings.EqualFold(p.Username, handle) {
			if match.ID != "" {
				lookupErr = errHandle
				return false
			}
			match = p
		}
		return true
	})
	if err = cmp.Or(err, lookupErr); err != nil {
		return plugin.ChatPerson{}, err
	}
	if match.ID == "" {
		return match, errHandle
	}
	return match, touchable(match)
}

// Target 从回复中取出稳定身份；没有回复时，查找现在使用该用户名的人。
func Target(ctx context.Context, host *plugin.Host, m *plugin.ChatMessage, args []string, candidates UsernameCandidates) (plugin.ChatPerson, *plugin.ChatMessage, []string, error) {
	if m.ReplyTo != "" {
		said, err := Replied(ctx, host, m)
		if err != nil {
			return plugin.ChatPerson{}, nil, args, err
		}
		return said.Sender, said, args, nil
	}
	if len(args) > 0 {
		if handle, ok := strings.CutPrefix(args[0], "@"); ok && handle != "" {
			p, err := named(ctx, host, Group{m.Room.SiteID, m.GroupID}, m.Room, handle, candidates)
			return p, nil, args[1:], err
		}
	}
	return plugin.ChatPerson{}, nil, args, ErrTargetRequired
}

// RecheckCommand 在请求处置前核对身份。复核失败时平台尚未执行，可保留原来的验证。
func RecheckCommand(ctx context.Context, host *plugin.Host, m *plugin.ChatMessage, p plugin.ChatPerson, words []string, allowLeft bool) (plugin.ChatPerson, error) {
	if !Manages(ctx, host, m.Room, m.Sender.ID) {
		return p, fmt.Errorf("%w: %s", plugin.ErrRefused, AdminsOnly)
	}
	handle := ""
	if m.ReplyTo == "" && len(words) > 0 {
		if given, ok := strings.CutPrefix(words[0], "@"); ok {
			handle = given
		}
	}
	live, err := ConfirmTarget(ctx, host, m.Room, p, allowLeft && handle == "")
	if err == nil && handle != "" && !strings.EqualFold(live.Username, handle) {
		err = errHandle
	}
	if err != nil {
		return p, fmt.Errorf("%w: %w", plugin.ErrRefused, err)
	}
	return live, nil
}
