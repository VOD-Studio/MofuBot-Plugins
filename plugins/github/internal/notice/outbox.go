package notice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
)

var (
	progress = plugin.Collection[checkpoint]{Name: "notice_progress", Scope: plugin.PerPlugin}
	outbox   = plugin.Collection[batch]{Name: "notice_outbox", Scope: plugin.PerPlugin}
	// 旧版的全仓进度和简报日期只作为升级时的起点。
	marks   = plugin.Collection[legacyMark]{Name: "marks", Scope: plugin.PerPlugin}
	digests = plugin.Collection[string]{Name: "digests", Scope: plugin.PerPlugin}
)

type legacyMark struct {
	Issue   time.Time `json:"issue"`
	Release time.Time `json:"release"`
	Run     time.Time `json:"run"`
	Failing []string  `json:"failing"`
}

type checkpoint struct {
	Seen      map[string]cursor `json:"seen"`
	Failing   []string          `json:"failing,omitempty"`
	DigestDay string            `json:"digest_day,omitempty"`
	Sequence  uint64            `json:"sequence,omitempty"`
}

type cursor struct {
	At      time.Time `json:"at"`
	Version string    `json:"version,omitempty"`
}

type target struct {
	notice issue.Notice
	key    string
	state  checkpoint
	dirty  bool
	check  checkResult
}

type batch struct {
	Title string `json:"title"`
	Parts []part `json:"parts"`
}

type part struct {
	Kind    string `json:"kind"`
	Version string `json:"version,omitempty"`
	Text    string `json:"text"`
	Tag     string `json:"tag,omitempty"`
	Index   int    `json:"index,omitempty"`
	Total   int    `json:"total,omitempty"`
}

func enabled(v issue.Notice, kind string) bool {
	if kind == issue.OnDigest {
		return v.Digest >= 0
	}
	return slices.Contains(v.On, kind)
}

func (n *Notice) load(ctx context.Context, key string, v issue.Notice) (target, error) {
	state, found, err := progress.Get(ctx, n.host, key)
	t := target{notice: v, key: key, state: state}
	if err != nil {
		return t, err
	}
	if !found {
		t.state.Seen = make(map[string]cursor)
	}
	var old legacyMark
	if !found && slices.ContainsFunc(v.On, func(kind string) bool { return v.Versions[kind] == "" }) {
		if old, _, err = marks.Get(ctx, n.host, v.Repo); err != nil {
			return t, err
		}
	}
	for kind := range t.state.Seen {
		if !enabled(v, kind) {
			delete(t.state.Seen, kind)
			t.dirty = true
		}
	}
	for _, kind := range v.On {
		version := v.Versions[kind]
		if seen, ok := t.state.Seen[kind]; ok && seen.Version == version {
			continue
		}
		at := v.Since[kind]
		if kind == issue.OnFailure {
			t.state.Failing = nil
		}
		if version == "" {
			switch kind {
			case issue.OnIssue, issue.OnPull:
				at = later(at, old.Issue)
			case issue.OnRelease:
				at = later(at, old.Release)
			case issue.OnFailure:
				if !old.Run.IsZero() && !at.After(old.Run) {
					at, t.state.Failing = old.Run, old.Failing
				}
			}
		}
		if at.IsZero() {
			at = n.Desk.Now()
		}
		t.state.Seen[kind] = cursor{At: at, Version: version}
		t.dirty = true
	}
	if v.Digest >= 0 {
		version := v.Versions[issue.OnDigest]
		if seen, ok := t.state.Seen[issue.OnDigest]; !ok || seen.Version != version {
			t.state.Seen[issue.OnDigest] = cursor{Version: version}
			t.state.DigestDay = ""
			if !found && version == "" {
				last, known, err := digests.Get(ctx, n.host, key)
				if err != nil {
					return t, err
				}
				if known {
					t.state.DigestDay = last
					if last == "" {
						t.state.DigestDay = beforeFirstDigest
					}
				}
			}
			t.dirty = true
		}
	} else if t.state.DigestDay != "" {
		t.state.DigestDay = ""
		t.dirty = true
	}
	if !enabled(v, issue.OnFailure) && len(t.state.Failing) > 0 {
		t.state.Failing = nil
		t.dirty = true
	}
	return t, nil
}

func (t *target) advance(kind string, at time.Time) {
	v := t.state.Seen[kind]
	if at.After(v.At) {
		v.At = at
		t.state.Seen[kind] = v
		t.dirty = true
	}
}

// stage 同时保存进度和要发的内容。中途停机或落库失败不会只保存其中一项。
func (n *Notice) stage(ctx context.Context, t *target, title string, parts []part) error {
	if len(parts) == 0 {
		if !t.dirty {
			return nil
		}
		if err := progress.Put(ctx, n.host, t.key, t.state); err != nil {
			return err
		}
	} else {
		seq := t.state.Sequence + 1
		state := t.state
		state.Sequence = seq
		checkpointData, err := json.Marshal(state)
		if err != nil {
			return err
		}
		batchData, err := json.Marshal(batch{Title: title, Parts: parts})
		if err != nil {
			return err
		}
		if err := n.host.StorageWrite(ctx, plugin.StorageWriteParams{StorageRef: plugin.StorageRef{Scope: plugin.PerPlugin}, Writes: []plugin.StorageWrite{
			{Collection: progress.Name, Key: t.key, Value: checkpointData},
			{Collection: outbox.Name, Key: fmt.Sprintf("%s|%020d", t.key, seq), Value: batchData},
		}}); err != nil {
			return err
		}
		t.state.Sequence = seq
	}
	t.dirty = false
	return nil
}

func (n *Notice) live(ctx context.Context, t target) (issue.Notice, error) {
	set, err := n.Desk.Settings(ctx)
	if err != nil {
		return issue.Notice{}, err
	}
	if slices.Contains(set.Repos, t.notice.Repo) {
		for _, v := range set.Notices {
			if v.Room == t.notice.Room && v.Repo == t.notice.Repo && v.ID == t.notice.ID {
				return v, nil
			}
		}
	}
	return issue.Notice{}, nil
}

func (n *Notice) flush(ctx context.Context, t target, blocked map[string]bool, history *historyRecord) error {
	var errs []error
	failed := map[bool]bool{} // 简报发送失败不挡住动态，反过来也一样。
	for after := ""; ; {
		list, next, err := outbox.List(ctx, n.host, t.key+"|", after)
		if err != nil {
			return errors.Join(append(errs, err)...)
		}
		for _, e := range list {
			daily := e.Value.Parts[0].Kind == issue.OnDigest
			if !failed[daily] {
				if err := n.deliver(ctx, t, e.Key, e.Value, blocked, history); err != nil {
					errs = append(errs, err)
					failed[daily] = true
				}
			}
		}
		if after = next; after == "" || failed[true] && failed[false] {
			return errors.Join(errs...)
		}
	}
}

func (n *Notice) deliver(ctx context.Context, t target, key string, b batch, blocked map[string]bool, history *historyRecord) error {
	for {
		v, err := n.live(ctx, t)
		if err != nil {
			return err
		}
		before := len(b.Parts)
		b.Parts = slices.DeleteFunc(b.Parts, func(p part) bool {
			return v.Repo == "" || !enabled(v, p.Kind) || p.Version != v.Versions[p.Kind]
		})
		var text strings.Builder
		length, end := utf8.RuneCountInString(b.Title), 0
		for i, p := range b.Parts {
			if blocked[p.Kind] {
				continue
			}
			if length += 2 + utf8.RuneCountInString(p.Text); length > messageLimit {
				break
			}
			if text.Len() == 0 {
				text.WriteString(b.Title)
			}
			text.WriteString("\n\n")
			text.WriteString(p.Text)
			end = i + 1
		}
		if end > 0 {
			_, err := n.host.ChatSend(ctx, plugin.ChatSendParams{Room: v.Room, Text: text.String(), ChatStyle: plugin.ChatStyle{NoPreview: true}})
			history.sent(n.Desk.Now(), b.Parts[:end], blocked, err)
			if err != nil {
				if len(b.Parts) != before {
					err = errors.Join(err, outbox.Put(ctx, n.host, key, b))
				}
				return fmt.Errorf("没有发出去：%w", err)
			}
			i := -1
			b.Parts = slices.DeleteFunc(b.Parts, func(p part) bool { i++; return i < end && !blocked[p.Kind] })
		}
		if len(b.Parts) == 0 {
			return outbox.Delete(ctx, n.host, key)
		}
		if len(b.Parts) != before {
			if err := outbox.Put(ctx, n.host, key, b); err != nil {
				return err
			}
		}
		if end == 0 {
			return nil
		}
	}
}

func (n *Notice) forget(ctx context.Context, active map[string]bool) error {
	for after := ""; ; {
		list, next, err := progress.List(ctx, n.host, "", after)
		if err != nil {
			return err
		}
		for _, e := range list {
			if active[e.Key] {
				continue
			}
			for cursor := ""; ; {
				pending, more, err := outbox.List(ctx, n.host, e.Key+"|", cursor)
				if err != nil {
					return err
				}
				for _, item := range pending {
					if err := outbox.Delete(ctx, n.host, item.Key); err != nil {
						return err
					}
				}
				if cursor = more; cursor == "" {
					break
				}
			}
			if err := progress.Delete(ctx, n.host, e.Key); err != nil {
				return err
			}
		}
		if after = next; after == "" {
			return nil
		}
	}
}

const messageLimit = 3900

func appendParts(parts []part, title, kind, version, text string) []part {
	first := len(parts)
	limit := messageLimit - 2 - utf8.RuneCountInString(title)
	for text != "" {
		end, count := len(text), 0
		for i := range text {
			if count == limit {
				end = i
				break
			}
			count++
		}
		if end < len(text) {
			if line := strings.LastIndexByte(text[:end], '\n'); line >= end/2 {
				end = line + 1
			}
		}
		parts = append(parts, part{Kind: kind, Version: version, Text: text[:end]})
		text = text[end:]
	}
	if total := len(parts) - first; total > 1 {
		for i := range total {
			parts[first+i].Index, parts[first+i].Total = i+1, total
		}
	}
	return parts
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
