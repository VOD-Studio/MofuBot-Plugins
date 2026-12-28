package follow

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
)

// delivery 和查询进度一同保存；成功之前不丢，也不会因其他人的投递失败重发。
type delivery struct {
	Person  string   `json:"person"`
	Private bool     `json:"private,omitempty"`
	Lines   []string `json:"lines"`
}

func (f *Follow) saveWatch(ctx context.Context, id string, w *watch) error {
	return watches.Update(ctx, f.host, id, func(current *watch) error {
		// 查 GitHub 或等投递期间，本人可能已经点了不再提醒。
		w.Muted = current.Muted
		if w.Muted {
			w.Pending = nil
		}
		*current = *w
		return nil
	})
}

func (f *Follow) deliver(ctx context.Context, d issue.Draft, w *watch) error {
	if err := f.tell(ctx, d, w); err != nil {
		return fmt.Errorf("没有告诉 #%d 的反馈人：%w", d.Number, err)
	}
	w.Pending = nil
	return f.saveWatch(ctx, d.ID, w)
}

// mayTell 从存储复核绑定、反馈人及静音，不把轮询开始时的快照当成授权。
func (f *Follow) mayTell(ctx context.Context, old issue.Draft, person string) (bool, error) {
	d, err := f.Desk.Get(ctx, old.ID)
	if errors.Is(err, issue.ErrGone) {
		return false, nil
	}
	if err != nil || d.Room != old.Room || d.Repo != old.Repo || d.Number != old.Number || reporter(d) != person {
		return false, err
	}
	w, _, err := watches.Get(ctx, f.host, d.ID)
	if err != nil || w.Muted {
		return false, err
	}
	set, err := f.Desk.Settings(ctx)
	return err == nil && watching(set, d), err
}

func (f *Follow) recipient(ctx context.Context, d issue.Draft, person string) (plugin.ChatPerson, error) {
	people, err := f.host.ChatPeople(ctx, plugin.ChatPeopleParams{Room: d.Room, ID: person})
	if err != nil {
		return plugin.ChatPerson{}, err
	}
	for _, who := range people {
		if who.ID != person || who.Automated || who.Self {
			continue
		}
		// 查群成员要请求聊天平台，等它返回后再确认设置没被撤销。
		if ok, err := f.mayTell(ctx, d, person); ok {
			return who, nil
		} else {
			return plugin.ChatPerson{}, err
		}
	}
	return plugin.ChatPerson{}, nil // 他已经不在原来的群里了。
}

// tell 先私聊。只有已知公开的内容才可在私聊明确被拒后发到原群。
func (f *Follow) tell(ctx context.Context, d issue.Draft, w *watch) error {
	pending := w.Pending
	if ok, err := f.mayTell(ctx, d, pending.Person); !ok {
		return err
	}
	public, err := f.Desk.GitHub.Public(ctx, d.Repo)
	if err != nil {
		return err
	}
	if !public && !pending.Private {
		pending.Private = true
		if err := f.saveWatch(ctx, d.ID, w); err != nil || w.Pending == nil {
			return err
		}
	}
	who, err := f.recipient(ctx, d, pending.Person)
	if err != nil || who.ID == "" {
		return err
	}
	if pending.Private {
		// 还能看到仓库，不代表令牌还可以读取其中的 Issue。
		if _, err := f.Desk.GitHub.Get(ctx, d.Repo, d.Number); err != nil {
			return err
		}
		if ok, err := f.mayTell(ctx, d, pending.Person); !ok {
			return err
		}
	}
	text := fmt.Sprintf("你反馈的 #%d「%s」有进展：\n\n%s\n\nhttps://github.com/%s/issues/%d", d.Number, issue.Clip(d.Title, 80), strings.Join(pending.Lines, "\n\n"), d.Repo, d.Number)
	p := plugin.ChatSendParams{Room: d.Room, Person: who.ID, Text: text, Buttons: [][]plugin.ChatButton{{{Text: "不再提醒", Data: "mute:" + d.ID}}}}
	_, err = f.host.ChatSend(ctx, p)
	if err == nil || pending.Private || !errors.Is(err, plugin.ErrRefused) && !errors.Is(err, plugin.ErrUnsupported) {
		return err
	}
	if ok, latestErr := f.mayTell(ctx, d, pending.Person); !ok {
		return latestErr
	}
	who, memberErr := f.recipient(ctx, d, pending.Person)
	if memberErr != nil || who.ID == "" {
		return memberErr
	}
	public, repoErr := f.Desk.GitHub.Public(ctx, d.Repo)
	if repoErr != nil {
		return repoErr
	}
	if !public {
		pending.Private = true
		return errors.Join(err, f.saveWatch(ctx, d.ID, w))
	}
	if ok, latestErr := f.mayTell(ctx, d, pending.Person); !ok {
		return latestErr
	}
	p.Person, p.ReplyTo = "", d.Seed
	p.Text = "<@" + who.ID + "> " + text
	p.Mentions = []plugin.ChatPerson{who}
	_, err = f.host.ChatSend(ctx, p)
	return err
}

func (f *Follow) mute(ctx context.Context, id string, who plugin.ChatPerson) (plugin.PressResult, error) {
	d, err := f.Desk.Get(ctx, id)
	if err != nil {
		return plugin.PressResult{Toast: "这条提醒已经失效了"}, nil
	}
	if who.ID == "" || reporter(d) != who.ID {
		return plugin.PressResult{Toast: "只有反馈的人可以关掉"}, nil
	}
	err = watches.Update(ctx, f.host, id, func(w *watch) error { w.Muted, w.Pending = true, nil; return nil })
	return plugin.PressResult{Toast: "好，这个 issue 不再提醒你"}, err
}
