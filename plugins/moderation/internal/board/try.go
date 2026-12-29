package board

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/ui"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/policy"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/present"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/record"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/rules"
	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/telegram"
)

func reason(l present.Language, rule string) string {
	switch rule {
	case rules.Contact:
		return l.Say("留联系方式", "contact details", "連絡先")
	case rules.Reach:
		return l.Say("让人私聊", "asks for a DM", "DM への誘導")
	case rules.Lure:
		return l.Say("赚钱和福利", "money or perks", "儲け話や特典")
	case rules.Trade:
		return l.Say("灰产", "shady trade", "違法な取引")
	case rules.Adult:
		return l.Say("色情", "adult", "アダルト")
	case rules.Gamble:
		return l.Say("博彩", "gambling", "ギャンブル")
	case rules.Split:
		return l.Say("把词拆开写", "words split up", "語を分割")
	case rules.Name:
		return l.Say("名字像广告", "ad-like name", "広告のような名前")
	case rules.Invite:
		return l.Say("拉人的网址", "invite link", "招待リンク")
	case rules.Link:
		return l.Say("没放行的网址", "link not on the list", "許可のないリンク")
	case rules.Short:
		return l.Say("短网址", "short link", "短縮リンク")
	case rules.Forward:
		return l.Say("转发", "forwarded", "転送")
	case rules.Quote:
		return l.Say("引用别处的话", "quote from elsewhere", "外部の引用")
	case rules.Card:
		return l.Say("名片", "contact card", "連絡先カード")
	case rules.Story:
		return l.Say("动态", "story", "ストーリー")
	case rules.Via:
		return l.Say("借机器人发的", "sent via a bot", "ボット経由")
	case rules.Poll:
		return l.Say("投票", "poll", "投票")
	case rules.QR:
		return l.Say("图片里的二维码", "QR code in a picture", "画像の QR コード")
	case rules.Repeat:
		return l.Say("刷屏", "repeated", "連投")
	case rules.Newcomer:
		return l.Say("新人", "newcomer", "新人")
	case rules.Custom:
		return l.Say("你设的关键词", "your own word", "登録した語")
	}
	return l.Say("新人不能发网址和转发", "newcomers can't post links", "新人はリンク不可")
}

func why(l present.Language, hits []rules.Hit) string {
	out := make([]string, 0, len(hits))
	for _, h := range hits {
		text := reason(l, h.Rule)
		if h.Detail != "" {
			text += l.Say("“", " “", "「") + record.Clip(strings.ReplaceAll(h.Detail, "\n", " "), 40) + l.Say("”", "”", "」")
		}
		out = append(out, text)
	}
	return strings.Join(out, l.Say("、", ", ", "、"))
}

func tryPage(l present.Language) ui.Nodes {
	return ui.Nodes{
		ui.Text{Text: l.Say("贴一段话，看看会不会被当作广告。用的是“所有群”的规则，不会发到群里，也不会记录。", "Paste a message to see whether it counts as an ad under the rules for all groups. Nothing is posted or logged.", "文を貼ると、「すべてのグループ」のルールで広告と判定されるか確かめられます。投稿も記録もしません。")},
		ui.Form{ID: "try", Submit: &ui.Action{Do: "try"}, Children: ui.Nodes{
			ui.Field{Key: "text", Kind: "long", Label: l.Say("内容", "Message", "内容"), Required: true},
			ui.Field{Key: "name", Kind: "text", Label: l.Say("对方的名字", "Sender's name", "相手の名前")},
			ui.Field{Key: "new", Kind: "boolean", Label: l.Say("当作新人发的", "Sent by a newcomer", "新人の発言として扱う"), Value: true},
			ui.Button{ID: "check", Look: "primary", Label: l.Say("看看", "Check", "確かめる"), Action: ui.Action{Do: "try", Form: "try"}},
		}},
		ui.Stack{ID: "result", Children: ui.Nodes{}},
	}
}

func (g *Board) try(ctx context.Context, r plugin.UIRequest, l present.Language) (ui.Reply, error) {
	set, _, err := policy.Read(ctx, g.host, telegram.Group{})
	if err != nil {
		return ui.Reply{}, err
	}
	text, _ := r.Form["text"].(string)
	person, _ := r.Form["name"].(string)
	fresh, _ := r.Form["new"].(bool)
	v := rules.Check(set.Rules(), rules.Message{Text: text, Name: person, New: fresh, Links: rules.Find(text)})
	title, tone := l.Say("不是广告", "Not an ad", "広告ではありません"), ui.Mint
	if v.Suspect {
		title, tone = l.Say("可能是广告，会记下来等你看", "Maybe an ad: logged for you to look at", "広告かもしれません。記録して確認を待ちます"), ui.Lemon
	}
	if v.Ad {
		title, tone = l.Say("是广告", "An ad", "広告です"), ui.Pink
	}
	children := ui.Nodes{ui.Text{Style: "title", Text: title}}
	for _, h := range v.Hits {
		children = append(children, ui.Text{Text: why(l, []rules.Hit{h}) + " +" + points(h.Score)})
	}
	children = append(children, ui.Text{Style: "note", Text: l.Say(fmt.Sprintf("一共 %s 分，到 %d 分算广告。", points(v.Score), v.Need), fmt.Sprintf("%s points in total. %d counts as an ad.", points(v.Score), v.Need), fmt.Sprintf("合計 %s 点。%d 点から広告と判定します。", points(v.Score), v.Need))})
	return ui.Reply{Ops: []ui.Op{{Op: ui.Replace, ID: "result", Nodes: ui.Nodes{ui.Stack{ID: "result", Children: ui.Nodes{ui.Container{Surface: "card", Tone: tone, Children: children}}}}}}}, nil
}

// points 里关键词这类一定算的，写成 100+。
func points(n int) string {
	if n >= 100 {
		return "100+"
	}
	return strconv.Itoa(n)
}
