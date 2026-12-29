package notice

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/subscription"
)

var (
	// ErrNoRelease 表示仓库没有发布过所选种类的版本。
	ErrNoRelease = errors.New("没有找到这类已发布的版本")
	// ErrChanged 表示预览内容、订阅或聊天目标已失效，需要重新确认。
	ErrChanged = errors.New("预览或投递目标已变化，请重新确认")
	// ErrNotRecorded 表示 Telegram 已接收全部消息，不要因记录失败而重发。
	ErrNotRecorded = errors.New("消息已发出，但没能保存投递记录")
)

// Preview 是一版更新日志实际发送的各片文字及其内容版本。
type Preview struct {
	Tag       string
	Published time.Time
	Messages  []string
	Revision  string
}

// Preview 只读取已接入仓库，不发送消息，也不要求该仓库已有订阅。
func (n *Notice) Preview(ctx context.Context, repo, kind string) (Preview, error) {
	if !releaseKind(kind) {
		return Preview{}, ErrChanged
	}
	if err := n.connected(ctx, repo); err != nil {
		return Preview{}, err
	}
	preview, err := n.releasePreview(ctx, repo, kind)
	if err != nil {
		return Preview{}, err
	}
	if err := n.connected(ctx, repo); err != nil {
		return Preview{}, err
	}
	return preview, nil
}

// SendTest 只给已保存的 Telegram 目标发送固定测试文字。
func (n *Notice) SendTest(ctx context.Context, v issue.Notice) error {
	return n.manualSend(ctx, v, "", "")
}

// Resend 核对预览版本后发送所选更新日志，不读写定时任务的进度。
func (n *Notice) Resend(ctx context.Context, v issue.Notice, kind, revision string) error {
	if !releaseKind(kind) || revision == "" {
		return ErrChanged
	}
	return n.manualSend(ctx, v, kind, revision)
}

func releaseKind(kind string) bool {
	return kind == issue.OnRelease || kind == issue.OnPrerelease
}

func (n *Notice) connected(ctx context.Context, repo string) error {
	set, err := n.Desk.Settings(ctx)
	if err != nil {
		return err
	}
	if !slices.Contains(set.Repos, repo) {
		return ErrChanged
	}
	return nil
}

func (n *Notice) releasePreview(ctx context.Context, repo, kind string) (Preview, error) {
	r, err := n.Desk.GitHub.LatestPublished(ctx, repo, kind == issue.OnPrerelease)
	if err != nil {
		return Preview{}, err
	}
	if r.Published.IsZero() {
		return Preview{}, ErrNoRelease
	}
	tag, link := r.ForChat(repo)
	parts := appendParts(nil, repo, kind, "", releaseNotes(r, tag, link))
	p := Preview{Tag: tag, Published: r.Published, Messages: make([]string, len(parts))}
	h := sha256.New()
	fmt.Fprintf(h, "%s\n%s\n%s", kind, p.Published.UTC().Format(time.RFC3339Nano), repo)
	for i, piece := range parts {
		message := repo + "\n\n" + piece.Text
		p.Messages[i] = message
		fmt.Fprintf(h, "\n%d:", len(message))
		io.WriteString(h, message)
	}
	p.Revision = hex.EncodeToString(h.Sum(nil))
	return p, nil
}

func (n *Notice) manualSend(ctx context.Context, v issue.Notice, kind, revision string) (err error) {
	key := subscription.Key(v)
	if _, busy := n.manual.LoadOrStore(key, struct{}{}); busy {
		return issue.ErrBusy
	}
	defer n.manual.Delete(key)
	if err := n.manualCurrent(ctx, v); err != nil {
		return err
	}
	d := Delivery{Source: "test"}
	defer func() {
		d.Failure = Failure(err)
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if saveErr := n.recordDelivery(saveCtx, v, d); saveErr != nil {
			if err == nil {
				err = errors.Join(ErrNotRecorded, saveErr)
			} else {
				err = errors.Join(err, saveErr)
			}
		}
	}()

	var messages []string
	if kind == "" {
		messages = []string{v.Repo + "\n\nGitHub 通知测试：这个 Telegram 聊天可以收到仓库通知。"}
	} else {
		d.Source, d.Kind = "resend", kind
		p, err := n.releasePreview(ctx, v.Repo, kind)
		if errors.Is(err, ErrNoRelease) {
			return ErrChanged
		}
		if err != nil {
			return err
		}
		if revision != p.Revision {
			return ErrChanged
		}
		d.Tag, messages = p.Tag, p.Messages
	}
	d.Total = len(messages)
	for _, message := range messages {
		// 逐片复核。只认宿主返回的 Telegram 话题本身，不用 GroupID，也不把在线提示当作投递结果。
		rooms, err := n.host.ChatRooms(ctx, plugin.ChatRoomsParams{Room: &v.Room})
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(rooms, func(r plugin.ChatRoom) bool {
			return r.RoomRef == v.Room && strings.EqualFold(r.Platform, "Telegram") && r.Direct == v.Direct
		}) {
			return ErrChanged
		}
		if err := n.manualCurrent(ctx, v); err != nil {
			return err
		}
		if _, err := n.host.ChatSend(ctx, plugin.ChatSendParams{Room: v.Room, Text: message, ChatStyle: plugin.ChatStyle{NoPreview: true}}); err != nil {
			return err
		}
		d.Sent++
	}
	return nil
}

func (n *Notice) manualCurrent(ctx context.Context, v issue.Notice) error {
	saved, err := n.live(ctx, target{notice: v})
	if err != nil {
		return err
	}
	if saved.Repo == "" || saved.ID != v.ID || saved.Direct != v.Direct || saved.Digest != v.Digest ||
		!slices.Equal(saved.On, v.On) || !maps.Equal(saved.Versions, v.Versions) || !maps.EqualFunc(saved.Since, v.Since, time.Time.Equal) {
		return ErrChanged
	}
	return nil
}
