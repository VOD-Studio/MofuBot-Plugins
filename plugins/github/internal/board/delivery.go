package board

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/ui"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/notice"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/subscription"
)

func (b *Board) noticeDetail(ctx context.Context, l lang, key string) (ui.Nodes, error) {
	set, err := b.Desk.Settings(ctx)
	if err != nil {
		return nil, err
	}
	back := ui.Button{ID: "all-notices", Label: l.t("全部订阅", "All subscriptions", "購読一覧"), Look: "quiet", Action: ui.Action{To: "/notices"}}
	v, ok := subscription.Find(set, key)
	if !ok {
		return ui.Nodes{back, ui.Empty{Title: l.t("这条订阅已经停止", "This subscription has ended", "この購読は停止しました")}}, nil
	}
	stamp := subscription.Stamp(v)
	args := map[string]any{"key": key, "stamp": stamp}
	edit := l.t("调整订阅", "Edit subscription", "購読の変更")
	stop := l.stopNotice(v)
	test := l.t("发送测试通知", "Send a test", "テスト送信")
	title := l.noticeName(v)
	out := ui.Nodes{
		ui.Row{Wrap: true, Justify: "between", Children: ui.Nodes{back, ui.Button{ID: "notice-edit", Label: edit, Action: ui.Action{Open: "edit-notice"}}}},
		ui.Heading{Level: 2, Text: title},
		ui.Text{Text: l.events(v)},
		ui.Dialog{ID: "edit-notice", Title: edit, Width: "m", Children: ui.Nodes{
			ui.Text{Text: title},
			ui.Form{ID: "edit-" + stamp, Children: l.eventFields(false, v.On, v.Digest), Submit: &ui.Action{Do: "notice", Args: args}, Label: l.t("保存订阅", "Save", "保存")},
			ui.Button{ID: "stop-notice", Look: "danger", Label: stop.Label, Action: stop.Action},
		}},
	}
	out = append(out, b.scheduleNote(ctx, l)...)
	buttons := l.previewButtons("", key)
	buttons.Children = append(buttons.Children, ui.Button{ID: "send-test", Label: test, Action: ui.Action{Do: "notice-test", Args: args, Confirm: &ui.Confirm{
		Title: test + "？", Label: test, Text: title + "\n" + issue.Key(v.Room) + "\n" + l.t("只发一条测试消息，不含更新日志。", "One test message, without release notes.", "更新情報を含まないテストメッセージを 1 件送信します。"),
	}}})
	out = append(out, buttons, ui.Stack{ID: "release-preview", Children: ui.Nodes{}})
	h, err := b.Notice.History(ctx, v)
	if err != nil {
		return append(out, ui.Text{Tone: ui.Danger, Text: l.t("没有读到通知记录", "Couldn't load notification history", "通知履歴を読み込めませんでした")}), nil
	}
	return append(out, b.history(l, h)...), nil
}

func (l lang) previewButtons(form, key string) ui.Row {
	buttons := ui.Row{Wrap: true, Gap: ui.S}
	for _, kind := range []string{issue.OnRelease, issue.OnPrerelease} {
		label := l.t("预览最新正式版", "Preview stable release", "最新の正式版を確認")
		if kind == issue.OnPrerelease {
			label = l.t("预览最新测试版", "Preview pre-release", "最新のテスト版を確認")
		}
		buttons.Children = append(buttons.Children, ui.Button{
			ID: "preview-" + kind, Label: label,
			Action: ui.Action{Do: "notice-preview", Form: form, Args: map[string]any{"key": key, "kind": kind}},
		})
	}
	return buttons
}

func (l lang) preview(p notice.Preview, v issue.Notice, kind string, zone *time.Location) ui.Stack {
	out := ui.Stack{ID: "release-preview", Children: ui.Nodes{
		ui.Text{Style: "note", Text: l.t("仅预览，尚未发送", "Preview only. Nothing sent.", "プレビューのみ。未送信です。") + " · " + l.when(p.Published, zone)},
	}}
	for _, msg := range p.Messages {
		out.Children = append(out.Children, ui.Container{Surface: "card", Tone: ui.Sky, Children: ui.Nodes{ui.Text{Text: msg}}})
	}
	if v.Room.RoomID != "" {
		label := l.t("补发这个版本", "Resend this release", "このバージョンを再送")
		to := l.noticeName(v) + "\n" + issue.Key(v.Room)
		out.Children = append(out.Children, ui.Button{ID: "resend", Label: label, Look: "primary", Action: ui.Action{
			Do: "notice-resend", Args: map[string]any{"key": subscription.Key(v), "kind": kind, "revision": p.Revision, "stamp": subscription.Stamp(v)},
			Confirm: &ui.Confirm{
				Title: l.event(kind) + " · " + p.Tag, Label: label,
				Text: to + "\n" + fmt.Sprintf(l.t("发送预览中的 %d 条消息。不会改变自动推送进度，已发过的版本也会再发。", "Send the %d previewed message(s), even if sent before. Automatic delivery is unchanged.", "表示した %d 件を送信済みでも再送します。自動通知の進捗は変わりません。"), len(p.Messages)),
			},
		}})
	}
	return out
}

func (b *Board) deliver(ctx context.Context, l lang, r plugin.UIRequest, key string) ui.Reply {
	set, err := b.Desk.Settings(ctx)
	if err != nil {
		return l.noticeError(err)
	}
	kind, _ := r.Args["kind"].(string)
	stamp, _ := r.Args["stamp"].(string)
	v, found := subscription.Find(set, key)
	if r.Action == "notice-preview" && key == "" {
		return b.bindingPreview(ctx, l, r.Form, set.Repos, kind)
	}
	if !found || r.Action != "notice-preview" && stamp != subscription.Stamp(v) {
		return l.noticeError(notice.ErrChanged)
	}
	if r.Action == "notice-preview" {
		p, err := b.Notice.Preview(ctx, v.Repo, kind)
		if err != nil {
			out := l.noticeError(err)
			out.Ops = []ui.Op{replacePreview(ui.Stack{ID: "release-preview", Children: ui.Nodes{}})}
			return out
		}
		return ui.Reply{Ops: []ui.Op{replacePreview(l.preview(p, v, kind, b.Zone))}}
	}
	var sent string
	if r.Action == "notice-test" {
		err = b.Notice.SendTest(ctx, v)
		sent = l.t("测试通知已发送", "Test sent", "テストを送信しました")
	} else {
		revision, _ := r.Args["revision"].(string)
		err = b.Notice.Resend(ctx, v, kind, revision)
		sent = l.t("已补发更新日志", "Release notes resent", "更新情報を再送しました")
	}
	if err != nil {
		out := l.noticeError(err)
		out.Reload = true
		return out
	}
	return ui.Reply{Toast: &ui.Toast{Tone: ui.Mint, Text: sent}, Reload: true}
}

func replacePreview(preview ui.Stack) ui.Op {
	return ui.Op{Op: ui.Replace, ID: "release-preview", Nodes: ui.Nodes{preview}}
}

// 带表单的操作成功后，宿主会清掉草稿。连同预览一起交还尚未保存的选择。
func (b *Board) bindingPreview(ctx context.Context, l lang, draft map[string]any, repos []string, kind string) ui.Reply {
	repo, _ := draft["repo"].(string)
	if !slices.Contains(repos, repo) {
		return ui.Reply{Errors: map[string]string{"repo": l.gone()}}
	}
	rooms, err := b.destinations(ctx, true)
	if err != nil {
		return ui.Reply{Errors: map[string]string{"room": l.failure(notice.Failure(err))}}
	}
	out := ui.Reply{Ops: []ui.Op{{Op: ui.Replace, ID: "bind", Nodes: ui.Nodes{l.noticeForm(repos, rooms, true, draft)}}}}
	p, err := b.Notice.Preview(ctx, repo, kind)
	if err != nil {
		out.Toast = l.noticeError(err).Toast
		out.Ops = append(out.Ops, replacePreview(ui.Stack{ID: "release-preview", Children: ui.Nodes{}}))
		return out
	}
	out.Ops = append(out.Ops, replacePreview(l.preview(p, issue.Notice{Repo: repo}, kind, b.Zone)))
	return out
}

func (b *Board) history(l lang, h notice.History) ui.Nodes {
	checked := l.t("等待首次检查", "Not checked yet", "初回確認待ち")
	if !h.Checked.IsZero() {
		checked = l.when(h.Checked, b.Zone)
	}
	last := h.LastRelease
	if last == "" {
		last = l.t("还没有推送版本", "No releases sent", "未送信")
	}
	out := ui.Nodes{
		ui.Heading{Level: 2, Text: l.t("通知记录", "Notification history", "通知履歴")},
		ui.Grid{Min: "m", Columns: 2, Children: ui.Nodes{
			ui.Stat{Value: checked, Label: l.t("上次检查", "Last check", "前回の確認")},
			ui.Stat{Value: last, Label: l.t("上次推送版本", "Last release sent", "前回送信したバージョン")},
		}},
	}
	if h.CheckFailure != "" {
		out = append(out, ui.Text{Tone: ui.Danger, Text: l.t("检查失败：", "Check failed: ", "確認失敗：") + l.failure(h.CheckFailure)})
	}
	items := make([]ui.Moment, 0, len(h.Deliveries))
	for i, d := range h.Deliveries {
		title := l.t("自动推送", "Automatic", "自動通知")
		switch d.Source {
		case "test":
			title = l.t("测试通知", "Test", "テスト通知")
		case "resend":
			title = l.t("手动补发", "Manual resend", "手動再送")
		}
		if d.Kind != "" {
			title += " · " + l.event(d.Kind)
		}
		if d.Tag != "" {
			title += " · " + d.Tag
		}
		result := ui.Text{Text: l.t("发送成功", "Sent", "送信済み")}
		if d.Failure != "" {
			result.Tone, result.Text = ui.Danger, l.t("发送失败：", "Delivery failed: ", "送信失敗：")+l.failure(d.Failure)
		}
		if d.Total > 1 {
			result.Text += fmt.Sprintf(l.t("（已发送 %d/%d 条）", " (%d/%d sent)", "（%d/%d 件送信済み）"), d.Sent, d.Total)
		}
		items = append(items, ui.Moment{Key: strconv.Itoa(i), At: d.At.Format(time.RFC3339), Title: title, Children: ui.Nodes{result}})
	}
	return append(out, ui.Timeline{ID: "deliveries", Items: items, Empty: ui.Nodes{ui.Text{Tone: ui.Muted, Text: l.t("还没有发送记录。可以先发一条测试通知。", "Nothing sent yet. Try sending a test.", "送信履歴はありません。テストを送信できます。")}}})
}

func (l lang) noticeError(err error) ui.Reply {
	var text string
	switch {
	case errors.Is(err, notice.ErrNotRecorded):
		text = l.t("消息已发出，但记录保存失败。请勿重复发送。", "Delivered, but history could not be saved. Don't send it again.", "送信済みですが履歴を保存できませんでした。再送しないでください。")
	case errors.Is(err, notice.ErrChanged):
		text = l.t("订阅、目标或版本已经变化，请重新打开订阅并确认", "The subscription, destination or release changed. Reopen the subscription and check again.", "購読、送信先またはバージョンが変更されました。購読を開き直して確認してください。")
	case errors.Is(err, issue.ErrBusy):
		text = l.fail(err)
	default:
		text = l.failure(notice.Failure(err))
	}
	return ui.Reply{Toast: &ui.Toast{Tone: ui.Danger, Text: text}}
}

func (l lang) failure(code string) string {
	switch code {
	case "token":
		return l.fail(gh.ErrToken)
	case "access":
		return l.fail(gh.ErrAccess)
	case "limit":
		return l.fail(gh.ErrLimit)
	case "offline":
		return l.t("暂时无法连接，请检查网络或机器人状态", "Check the connection and bot status", "接続とボットの状態を確認してください")
	case "timeout":
		return l.t("请求超时，请先检查是否已收到消息", "Timed out. Check the chat before retrying.", "タイムアウトしました。再試行の前にチャットを確認してください。")
	case "refused":
		return l.t("目标拒绝了请求，请检查机器人权限", "Request refused. Check the bot's permissions.", "拒否されました。ボットの権限を確認してください。")
	case "unsupported":
		return l.t("当前渠道不支持这个操作", "Unsupported on this channel", "このチャンネルでは利用できません")
	case "too_large":
		return l.t("内容超过了允许的大小", "Content too large", "サイズが上限を超えています")
	case "no_release":
		return l.t("这个仓库还没有发布这类版本", "No published releases of this type yet", "この種類の公開済みバージョンはありません")
	case "changed":
		return l.t("订阅、目标或版本已变化", "Subscription, destination or release changed", "購読、送信先またはバージョンが変わりました")
	}
	return l.t("请求未完成，请检查仓库和聊天是否可用", "Request failed. Check the repository and chat.", "処理できませんでした。リポジトリとチャットを確認してください。")
}
