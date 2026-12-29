package record

import (
	"errors"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

const (
	AppealPending  = "pending"
	AppealAccepted = "accepted"
	AppealRejected = "rejected"
	AcceptAppeal   = "accept_appeal"
	RejectAppeal   = "reject_appeal"
	ReviewOnly     = "review_only"
)

var (
	ErrGone     = errors.New("这条记录已经不在了")
	ErrHandled  = errors.New("已经处理过了")
	ErrManager  = errors.New("只有这个群的管理员能处理")
	ErrMutation = errors.New("上次平台操作的结果未能核对，请先在 Telegram 群管理里检查，不要重复执行")
	ErrStale    = errors.New("记录或处罚时长已变更，请重新发起")
	ErrNewer    = errors.New("另有更新的限制记录，不能从这条旧记录解除")
	ErrExpired  = errors.New("这条处罚已经到期，不会再发送解禁操作")
)

func (c Case) appealable() bool {
	if c.Kind == KindExternal || c.Kind == "" || c.GroupID == "" || c.SiteID != c.Room.SiteID {
		return false
	}
	switch c.State {
	case Done, Expired, Undone:
		return c.Action == Delete || c.Action == Mute || c.Action == Hold || c.Action == Kick || c.Action == Ban || c.Action == Warn
	default:
		return false
	}
}

func (c Case) BelongsToAppealer(dm plugin.RoomRef, account, person string) bool {
	caseAccount, _, roomOK := telegram.RoomAccount(c.Room)
	groupAccount, _, groupOK := telegram.RoomAccount(plugin.RoomRef{SiteID: c.SiteID, RoomID: c.GroupID})
	return roomOK && groupOK && c.SiteID == dm.SiteID && account == caseAccount && account == groupAccount && c.Person.ID == person && c.appealable()
}

// Choices 是现在能做的事，最常用的在前面。
func (c Case) Choices() []string {
	if c.Kind == KindExternal || c.State == Expired || c.Mutation != "" || c.Kind == KindManual && c.State != Done {
		return nil
	}
	someone := c.Person.ID != "" && !telegram.IsChannel(c.Person.ID)
	var out []string
	switch c.State {
	case Waiting, Trial, Failed:
		if c.MessageID != "" {
			out = append(out, Delete)
		}
		if someone {
			if c.Action == Hold {
				out = append(out, Hold)
			}
			out = append(out, Mute, Kick)
		}
		if c.Person.ID != "" {
			out = append(out, Ban)
		}
		return append(out, Ignore, Trust)
	case Done:
		if c.Action != Delete && c.Action != Kick {
			out = append(out, Undo)
		}
		if c.Action != Ban && c.Person.ID != "" {
			if someone && c.Action == Delete {
				out = append(out, Mute)
			}
			out = append(out, Ban)
		}
		return append(out, Trust)
	}
	return nil
}

// LiftAction 是这条已执行的处罚对应的解除操作。踢出和删消息不能解除。
func (c Case) LiftAction() string {
	if c.State == Done {
		switch c.Action {
		case Mute, Hold:
			return plugin.ModerateUnmute
		case Ban:
			return plugin.ModerateUnban
		}
	}
	return ""
}

func (c Case) ActiveLift(now time.Time) string {
	if c.Kind == KindExternal || c.Mutation != "" || c.Until > 0 && c.Until <= now.Unix() {
		return ""
	}
	return c.LiftAction()
}

func NewerDecision(a Case, aID string, b Case, bID string) bool {
	x, y := a.AppliedAt, b.AppliedAt
	if x == 0 {
		x = time.Unix(a.At, 0).UnixNano()
	}
	if y == 0 {
		y = time.Unix(b.At, 0).UnixNano()
	}
	return x > y || x == y && aID < bID
}

// ReviewChoice resolves an appeal request into a case decision.
func ReviewChoice(c Case, action string) (string, error) {
	if action == ReviewOnly {
		return "", ErrHandled
	}
	if action != AcceptAppeal && action != RejectAppeal {
		return action, nil
	}
	if !c.appealable() || c.AppealState != AppealPending {
		return "", ErrHandled
	}
	if action == AcceptAppeal && c.State == Done && (c.LiftAction() != "" || c.Action == Warn) {
		return Undo, nil
	}
	return ReviewOnly, nil
}

func (c *Case) FinishReview(now time.Time, action, by string) {
	switch action {
	case AcceptAppeal:
		c.AppealState, c.Misjudged = AppealAccepted, true
	case RejectAppeal:
		c.AppealState = AppealRejected
	default:
		return
	}
	c.Reviewer, c.AppealReviewedAt = by, now.Unix()
}
