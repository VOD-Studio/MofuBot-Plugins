package subscription_test

import (
	"slices"
	"testing"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/subscription"
)

func TestTargetsKeepExactTelegramRooms(t *testing.T) {
	group := telegramRoom("platform:pf_abc:-100123", false)
	topic := telegramRoom("platform:pf_abc:-100123/456", false)
	topic.GroupID = group.RoomID
	personal := telegramRoom("platform:pf_abc:123", true)
	foreign := group
	foreign.Platform = "QQ"
	noRoom := topic
	noRoom.RoomID = ""
	noSite := topic
	noSite.SiteID = ""
	rooms := []plugin.ChatRoom{foreign, noRoom, group, personal, noSite, topic}
	original := slices.Clone(rooms)

	if got := subscription.Targets(rooms, false); !slices.Equal(got, []plugin.ChatRoom{group, personal, topic}) {
		t.Fatalf("通知目标 = %+v；应保留群、私聊和完整话题地址", got)
	}
	if got := subscription.Targets(rooms, true); !slices.Equal(got, []plugin.ChatRoom{group, topic}) {
		t.Fatalf("绑定目标 = %+v；应只有群及话题", got)
	}
	if !slices.Equal(rooms, original) {
		t.Fatalf("过滤覆盖了宿主返回的房间：%+v", rooms)
	}
}

func TestTopicOnlyReadsTelegramRoomAddresses(t *testing.T) {
	for _, tc := range []struct{ address, want string }{
		{"platform:pf_abc:-100123/456", "456"},
		{"telegram:-100123/789", "789"},
		{"platform:pf_abc:-100123", ""},
		{"platform:pf_abc:123/456", ""},
		{"platform:pf_:-100123/456", ""},
		{"platform:abc:-100123/456", ""},
		{"platform:pf_abc:group/456", ""},
		{"qq:-100123/456", ""},
		{"telegram:/456", ""},
		{"telegram:-100123/456/789", ""},
		{"telegram:-100123/0", ""},
		{"telegram:-100123/+456", ""},
	} {
		t.Run(tc.address, func(t *testing.T) {
			got := subscription.Topic(plugin.RoomRef{SiteID: "site", RoomID: tc.address})
			if got != tc.want {
				t.Fatalf("话题 = %q，想要 %q", got, tc.want)
			}
		})
	}
}

func telegramRoom(address string, direct bool) plugin.ChatRoom {
	return plugin.ChatRoom{
		RoomRef:  plugin.RoomRef{SiteID: "site", RoomID: address},
		Name:     "更新日志",
		Platform: "Telegram",
		Direct:   direct,
	}
}
