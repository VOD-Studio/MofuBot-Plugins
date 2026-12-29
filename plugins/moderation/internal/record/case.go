package record

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/rules"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

// 处罚的一步。
const (
	Delete = "delete"
	Warn   = "warn"
	Mute   = "mute"
	// Hold 一直禁言，等管理员决定要不要封禁。封禁会让对方说过的话全部消失，找不回来，所以默认不自动做。
	Hold = "hold"
	Kick = "kick"
	Ban  = "ban"
)

// 管理员对一条记录能做的事，除了处罚以外的几样。
const (
	Undo   = "undo"
	Ignore = "ignore"
	Trust  = "trust"
)

// 一条记录是怎么来的。
const (
	KindAd       = "ad"
	KindSuspect  = "suspect"
	KindReport   = "report"
	KindManual   = "manual"
	KindName     = "name"
	KindCheck    = "check"
	KindExternal = "external"
)

// 一条记录现在怎么样。
const (
	// Trial 是试运行，没有动手。
	Trial = "trial"
	// Waiting 等人看。
	Waiting = "waiting"
	Done    = "done"
	Ignored = "ignored"
	Undone  = "undone"
	Expired = "expired"
	// Failed 是平台没有让做，原因在 Note 里。
	Failed = "failed"
)

// Case 是一条处罚记录。
type Case struct {
	telegram.Group
	Room      plugin.RoomRef    `json:"room"`
	RoomName  string            `json:"room_name,omitempty"`
	At        int64             `json:"at"`
	Kind      string            `json:"kind"`
	State     string            `json:"state"`
	Action    string            `json:"action,omitempty"`
	Hours     int               `json:"hours,omitempty"`
	Person    plugin.ChatPerson `json:"person"`
	MessageID string            `json:"message_id,omitempty"`
	Text      string            `json:"text,omitempty"`
	Hits      []rules.Hit       `json:"hits,omitempty"`
	// By 是谁举报或动手的，Last 是最后处理的人。
	By               string   `json:"by,omitempty"`
	Last             string   `json:"last,omitempty"`
	Note             string   `json:"note,omitempty"`
	Until            int64    `json:"until,omitempty"`
	AppliedAt        int64    `json:"applied_at,omitempty"`
	StrikeAt         int64    `json:"strike_at,omitempty"`
	StrikeTrial      bool     `json:"strike_trial,omitempty"`
	ActorID          string   `json:"actor_id,omitempty"`
	Reporters        []string `json:"reporters,omitempty"`
	Misjudged        bool     `json:"misjudged,omitempty"`
	Appeal           string   `json:"appeal,omitempty"`
	AppealAt         int64    `json:"appeal_at,omitempty"`
	AppealReviewedAt int64    `json:"appeal_reviewed_at,omitempty"`
	AppealState      string   `json:"appeal_state,omitempty"`
	Reviewer         string   `json:"reviewer,omitempty"`
	History          []string `json:"history,omitempty"`
	Mutation         string   `json:"mutation,omitempty"`
	RequestID        string   `json:"request_id,omitempty"`
	// Cards 是发给管理员的消息，处理以后要一起改掉。
	Cards []Card `json:"cards,omitempty"`
}

// Audit 只保留最近的管理动作，完整内容仅供管理人员查看。
func (c *Case) Audit(now time.Time, actor, text string) {
	line := now.UTC().Format(time.RFC3339) + " · " + actor + " · " + text
	if len(c.History) >= 20 {
		c.History = c.History[len(c.History)-19:]
	}
	c.History = append(c.History, line)
}

// Card 是发给管理员的一条消息。
type Card struct {
	Room      plugin.RoomRef `json:"room"`
	MessageID string         `json:"message_id"`
	Recipient string         `json:"recipient,omitempty"`
}

// Pending 是还没有点按钮的新人。

const newest = int64(9_999_999_999_999)

func ID(at time.Time) string {
	return fmt.Sprintf("%013d%04x", newest-at.UnixMilli(), rand.N(1<<16))
}

func New(kind string, group telegram.Group, m plugin.ChatMessage, at time.Time) Case {
	return Case{Group: group, Room: m.Room, RoomName: m.RoomName, At: at.Unix(), Kind: kind, Person: m.Sender, MessageID: m.ID, Text: Excerpt(m)}
}

// Excerpt 是写进记录里的内容，附件只写有什么。
func Excerpt(m plugin.ChatMessage) string {
	parts := []string{strings.TrimSpace(m.Text), strings.TrimSpace(m.Quote)}
	for _, a := range m.Attachments {
		label := map[string]string{
			plugin.AttachImage: "图片", plugin.AttachVideo: "视频", plugin.AttachAnimation: "动图", plugin.AttachFile: "文件", plugin.AttachContact: "联系人", plugin.AttachPoll: "投票",
			plugin.AttachStory: "动态", plugin.AttachVoice: "语音", plugin.AttachAudio: "音频", plugin.AttachSticker: "贴纸",
		}[a.Kind]
		parts = append(parts, strings.TrimSpace("［"+label+"］"+a.Name))
	}
	parts = slices.DeleteFunc(parts, func(s string) bool { return s == "" })
	return Clip(strings.Join(parts, "\n"), maxText)
}

func Clip(s string, most int) string {
	if r := []rune(s); len(r) > most {
		return string(r[:most]) + "…"
	}
	return s
}

func AuditActor(display, id string) string {
	display = Clip(strings.Join(strings.Fields(display), " "), 80)
	if id == "" || display == id {
		return display
	}
	if display == "" {
		return id
	}
	return display + " (" + id + ")"
}

func (c *Case) SetApplied(now time.Time, seconds int64) {
	c.AppliedAt, c.Until = now.UnixNano(), 0
	c.Hours = int((seconds + 3599) / 3600)
	if seconds > 0 {
		c.Until = now.Unix() + seconds
	}
}

func (c Case) Due(now time.Time) bool {
	return c.Kind != KindExternal && c.State == Done && c.Mutation == "" && c.Until > 0 && c.Until <= now.Unix() && (c.Action == Mute || c.Action == Ban)
}

const maxText = 300
