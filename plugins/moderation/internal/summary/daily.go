package summary

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/policy"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/present"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/storage"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

var digests = plugin.Collection[string]{Name: "digests", Scope: plugin.PerPlugin}
var errDigestClaimed = errors.New("moderation digest already claimed")

// Claim before sending: after an ambiguous platform timeout, retrying could
// send yesterday's digest twice. The claim persists across process restarts.
func SendDaily(ctx context.Context, host *plugin.Host, now time.Time, warn func(string, error)) {
	from, to := Yesterday(now)
	day := from.Format(time.DateOnly)
	rooms, err := telegram.Groups(ctx, host)
	if err != nil {
		warn("没有读取简报群组", err)
		return
	}
	type digest struct {
		room plugin.ChatRoom
		lang present.Language
		sum  Counts
	}
	groups := make(map[telegram.Group]*digest)
	for _, room := range rooms {
		if !room.Online {
			continue
		}
		group := telegram.Group{SiteID: room.SiteID, GroupID: room.GroupID}
		set, _, err := policy.Read(ctx, host, group)
		if err != nil || !set.Daily || set.Off || set.GlobalPause {
			warn("没有读取群简报设置", err)
			continue
		}
		sent, _, err := digests.Get(ctx, host, group.Key())
		if err != nil || sent >= day {
			warn("没有读取简报发送记录", err)
			continue
		}
		groups[group] = &digest{room: room, lang: present.Language(set.DailyLang)}
	}
	if len(groups) == 0 {
		return
	}
	if err := storage.Each(ctx, host, record.Cases, "", func(e plugin.Entry[record.Case]) bool {
		if d := groups[e.Value.Group]; d != nil {
			d.sum.Add(e.Value, from.Unix(), to.Unix())
		}
		return true
	}); err != nil {
		warn("没有汇总群简报", err)
		return
	}
	for group, d := range groups {
		members, err := host.ChatPeople(ctx, plugin.ChatPeopleParams{Room: d.room.RoomRef})
		if err != nil {
			warn("没有查到接收简报的管理员", err)
			continue
		}
		recipients := map[string]struct{}{}
		for _, person := range members {
			if _, human := telegram.Human(person); human && person.Manage {
				recipients[person.ID] = struct{}{}
			}
		}
		if len(recipients) == 0 {
			continue
		}
		if err := digests.Update(ctx, host, group.Key(), func(sent *string) error {
			if *sent >= day {
				return errDigestClaimed
			}
			*sent = day
			return nil
		}); err != nil {
			if !errors.Is(err, errDigestClaimed) {
				warn("没有记录简报发送", err)
			}
			continue
		}
		text := Title(d.lang, from) + "\n" + record.Clip(d.room.Name, 80) + "\n\n" + strings.Join(d.sum.Lines(d.lang), "\n")
		for id := range recipients {
			if telegram.Manages(ctx, host, d.room.RoomRef, id) {
				_, err := host.ChatSend(ctx, plugin.ChatSendParams{Room: d.room.RoomRef, Person: id, Text: text, ChatStyle: plugin.ChatStyle{NoPreview: true}})
				warn("没有发送群简报", err)
			}
		}
	}
}
