package issue

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/redact"
)

const (
	maxLines  = 80
	maxMedia  = 20
	maxFiles  = 3
	maxLog    = 20000
	around    = 10 * time.Minute
	longest   = 24 * time.Hour
	imageTop  = 10 << 20
	videoTop  = 100 << 20
	viewSide  = 1600
	viewBytes = 180 << 10
	thumbSide = 320
)

var (
	span  = regexp.MustCompile(`^(?i)(\d{1,4})\s*(m|min|分钟|分|h|小时|时)$`)
	clock = regexp.MustCompile(`^(\d{1,2})[:：](\d{2})(?:\s*(?:[-~－—～]|到|至)\s*(\d{1,2})[:：](\d{2}))?$`)
)

// period 读出“最近 30 分钟”或“14:00-14:30”这样的一段时间，不是时间时 ok 为假。
func period(s string, now time.Time) (from, to time.Time, ok bool) {
	s = strings.TrimSpace(s)
	if m := span.FindStringSubmatch(s); m != nil {
		n, _ := strconv.Atoi(m[1])
		unit := time.Minute
		if strings.HasPrefix(strings.ToLower(m[2]), "h") || strings.HasSuffix(m[2], "时") {
			unit = time.Hour
		}
		return now.Add(-min(time.Duration(n)*unit, longest)), now, n > 0
	}
	m := clock.FindStringSubmatch(s)
	if m == nil {
		return from, to, false
	}
	at := func(h, minute string) (time.Time, bool) {
		a, _ := strconv.Atoi(h)
		b, _ := strconv.Atoi(minute)
		return time.Date(now.Year(), now.Month(), now.Day(), a, b, 0, 0, now.Location()), a < 24 && b < 60
	}
	from, ok = at(m[1], m[2])
	to = now
	if m[3] != "" {
		var fine bool
		to, fine = at(m[3], m[4])
		to, ok = to.Add(59*time.Second), ok && fine
		if to.Before(from) { // 跨过零点
			from = from.AddDate(0, 0, -1)
		}
	}
	if from.After(now) { // 说的是昨天
		from, to = from.AddDate(0, 0, -1), to.AddDate(0, 0, -1)
		if m[3] == "" {
			to = now
		}
	}
	return from, to, ok
}

// near 找出和一条消息有关的消息：同一组图、前后说的话、它回复的和回复它的。
func (d *Desk) near(ctx context.Context, seed plugin.ChatMessage) ([]plugin.ChatMessage, error) {
	asks := []plugin.ChatMessagesParams{{Room: seed.Room, From: seed.SentAt - int64(around/time.Second), To: seed.SentAt + int64(around/time.Second), Limit: maxLines}}
	if seed.Album != "" {
		asks = append(asks, plugin.ChatMessagesParams{Room: seed.Room, Album: seed.Album})
	}
	asks = append(asks, plugin.ChatMessagesParams{Room: seed.Room, ReplyTo: seed.ID, Limit: 20})
	out := []plugin.ChatMessage{seed}
	for _, p := range asks {
		list, err := d.host.ChatMessages(ctx, p)
		if err != nil {
			return nil, err
		}
		out = append(out, list...)
	}
	for parent, n := seed.ReplyTo, 0; parent != "" && n < 3; n++ {
		list, err := d.host.ChatMessages(ctx, plugin.ChatMessagesParams{Room: seed.Room, IDs: []string{parent}})
		if err != nil {
			return nil, err
		}
		if len(list) == 0 {
			break
		}
		out, parent = append(out, list[0]), list[0].ReplyTo
	}
	return out, nil
}

// tidy 去掉重复的、机器人说的和命令，按先后排好。
func tidy(list []plugin.ChatMessage, keep string) []plugin.ChatMessage {
	seen := map[string]bool{}
	out := make([]plugin.ChatMessage, 0, len(list))
	for _, m := range list {
		if seen[m.ID] || m.Sender.Self || m.Sender.Automated || m.ID != keep && strings.HasPrefix(strings.TrimSpace(m.Text), "/") {
			continue
		}
		seen[m.ID] = true
		out = append(out, m)
	}
	slices.SortStableFunc(out, func(a, b plugin.ChatMessage) int {
		x, _ := strconv.ParseInt(a.ID, 10, 64)
		y, _ := strconv.ParseInt(b.ID, 10, 64)
		return cmp.Or(cmp.Compare(a.SentAt, b.SentAt), cmp.Compare(x, y))
	})
	// 太多时留下离 keep 近的，没有 keep 时留下新的。
	for len(out) > maxLines {
		at := slices.IndexFunc(out, func(m plugin.ChatMessage) bool { return m.ID == keep })
		if at >= 0 && at < len(out)/2 {
			out = out[:len(out)-1]
		} else {
			out = out[1:]
		}
	}
	return out
}

// take 把消息收进草稿，只留遮过的文字。
func (v *Draft) take(list []plugin.ChatMessage) {
	for _, m := range list {
		v.join(m.Sender) // 先认全所有人，再遮名字
	}
	for _, m := range list {
		text := strings.TrimSpace(m.Text)
		if m.Forward != nil && text != "" {
			text = "（转发别人的话）" + text
		}
		v.Lines = append(v.Lines, Line{ID: m.ID, By: v.party(m.Sender.ID), At: m.SentAt, Text: v.mask(Clip(text, 1500)), Reply: m.ReplyTo})
	}
}

// fetch 取回这些消息里的图片、视频和日志。取不到的写进说明，不影响别的。
func (d *Desk) fetch(ctx context.Context, v *Draft, list []plugin.ChatMessage) {
	dir := d.folder(v.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		v.note("没有地方存图片")
		return
	}
	var lost int
	var why error
	for _, m := range list {
		by := v.party(m.Sender.ID)
		if by < 0 {
			continue
		}
		for _, a := range m.Attachments {
			var err error
			switch {
			case a.Kind == "file" && logFile(a) && len(v.Files) < maxFiles:
				err = d.fetchLog(ctx, v, m, by, a)
			case a.Kind == "image" || a.Kind == "animation" || a.Kind == "video" || a.Kind == "file" && (strings.HasPrefix(a.MIME, "image/") || strings.HasPrefix(a.MIME, "video/")):
				if len(v.Media) >= maxMedia {
					err = errors.New("最多收 20 个")
				} else {
					err = d.fetchMedia(ctx, v, m, by, a, dir)
				}
			}
			if err != nil {
				slog.Warn("没有取到附件", "draft", v.ID, "kind", a.Kind, "error", err)
				lost, why = lost+1, err
			}
		}
	}
	if lost > 0 {
		text := "没有取到"
		switch {
		case errors.Is(why, plugin.ErrTooLarge):
			text = "超过了平台 20 MB 的下载上限"
		case errors.Is(why, redact.ErrFormat):
			text = "格式不支持"
		}
		v.note(fmt.Sprintf("%d 个附件%s", lost, text))
	}
}

func (v *Draft) note(s string) {
	if v.Note != "" && !strings.Contains(v.Note, s) {
		s = v.Note + "；" + s
	}
	v.Note = s
}

func logFile(a plugin.Attachment) bool {
	ext := strings.ToLower(filepath.Ext(a.Name))
	return slices.Contains([]string{".log", ".txt", ".json", ".yaml", ".yml", ".md"}, ext) && a.Size <= 5<<20
}

func (d *Desk) read(ctx context.Context, room plugin.RoomRef, ref, name string) ([]byte, error) {
	if ref == "" {
		return nil, errors.New("平台没有给出文件")
	}
	f, err := d.host.ChatMedia(ctx, plugin.ChatMediaParams{Room: room, Ref: ref, Name: name})
	if err != nil {
		return nil, err
	}
	return os.ReadFile(f.Path)
}

func (d *Desk) fetchLog(ctx context.Context, v *Draft, m plugin.ChatMessage, by int, a plugin.Attachment) error {
	raw, err := d.read(ctx, m.Room, a.Ref, a.Name)
	if err != nil {
		return err
	}
	if !utf8.Valid(raw) {
		return redact.ErrFormat
	}
	text := v.mask(strings.TrimSpace(string(raw)))
	if r := []rune(text); len(r) > maxLog {
		text = "（前面的省略了）\n" + string(r[len(r)-maxLog:])
	}
	v.Files = append(v.Files, File{Line: m.ID, By: by, Name: v.mask(Clip(a.Name, 60)), Text: text})
	return nil
}

func (d *Desk) fetchMedia(ctx context.Context, v *Draft, m plugin.ChatMessage, by int, a plugin.Attachment, dir string) error {
	raw, err := d.read(ctx, m.Room, a.Ref, a.Name)
	if err != nil {
		return err
	}
	data, mime, ext, err := redact.Media(raw)
	if err != nil {
		return err
	}
	video := strings.HasPrefix(mime, "video/")
	if !video && len(data) > imageTop || len(data) > videoTop {
		return errors.New("超过 GitHub 的大小上限")
	}
	// 名字会出现在 GitHub 上，不用原来的。
	name := fmt.Sprintf("%d%s", len(v.Media)+1, ext)
	still := data
	if video {
		still = nil
		if a.ThumbRef != "" {
			still, _ = d.read(ctx, m.Room, a.ThumbRef, "")
		}
	}
	for suffix, size := range map[string]struct{ side, limit int }{".view": {viewSide, viewBytes}, ".thumb": {thumbSide, 24 << 10}} {
		small, err := redact.Shrink(still, size.side, size.limit)
		if err != nil {
			continue // webp 和有的视频没有缩略图，界面上会写明
		}
		if err := os.WriteFile(filepath.Join(dir, name+suffix), small, 0o600); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
		return err
	}
	v.Media = append(v.Media, Media{Line: m.ID, By: by, Name: name, MIME: mime, Size: len(data), Video: video})
	return nil
}

// Picture 返回一张图的缩略图或大图，没有时为空。
func (d *Desk) Picture(id, name string, large bool) []byte {
	suffix := ".thumb"
	if large {
		suffix = ".view"
	}
	raw, _ := os.ReadFile(filepath.Join(d.folder(id), filepath.Base(name)+suffix))
	return raw
}
