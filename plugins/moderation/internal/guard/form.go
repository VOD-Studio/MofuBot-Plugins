package guard

import (
	"context"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/rules"
	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/ui"
)

func (g *Guard) rulesPage(ctx context.Context, r plugin.UIRequest, l tongue, groups []plugin.ChatRoom) (ui.Nodes, error) {
	key := r.Param("group", "")
	set, own, err := g.Settings(ctx, parseGroup(key))
	if err != nil {
		return nil, err
	}
	target := map[string]any{"group": key}
	out := ui.Nodes{ui.Filter{ID: "group", Param: "group", Label: l.say("给哪个群", "For", "対象"), Value: key, Options: groupOptions(l, groups)}}
	if key != "" {
		out = append(out, g.rights(ctx, l, key, groups))
		if !own {
			return append(out, ui.Container{Surface: "card", Children: ui.Nodes{
				ui.Text{Text: l.say("这个群用的是“所有群”的规则。", "This group follows the rules for all groups.", "このグループは「すべてのグループ」のルールに従っています。")},
				ui.Button{ID: "own", Label: l.say("给它单独设置", "Give it its own rules", "個別に設定する"), Action: ui.Action{Do: "own", Args: target}},
			}}), nil
		}
		out = append(out, ui.Row{Justify: "between", Wrap: true, Children: ui.Nodes{
			ui.Text{Style: "note", Text: l.say("这个群有自己的规则。", "This group has its own rules.", "このグループには個別のルールがあります。")},
			ui.Button{ID: "share", Look: "quiet", Label: l.say("改回和所有群一样", "Use the rules for all groups", "共通のルールに戻す"), Action: ui.Action{Do: "share", Args: target,
				Confirm: &ui.Confirm{Title: l.say("去掉这个群自己的规则？", "Drop this group's own rules?", "このグループの個別ルールを削除しますか？"), Label: l.say("去掉", "Drop", "削除"), Danger: true}}},
		}})
	}
	out = append(out, l.mode(set, target), l.form(set, key, target))
	return out, nil
}

// rights 提醒机器人缺少的权限，没有缺时返回空。
func (g *Guard) rights(ctx context.Context, l tongue, key string, groups []plugin.ChatRoom) ui.Node {
	i := slices.IndexFunc(groups, func(v plugin.ChatRoom) bool { return Group{v.SiteID, v.GroupID}.key() == key })
	if i < 0 {
		return nil
	}
	list, err := g.host.ChatRooms(ctx, plugin.ChatRoomsParams{Room: &groups[i].RoomRef, Rights: true})
	if err != nil || len(list) == 0 || list[0].Rights == nil || list[0].Rights.Delete && list[0].Rights.Restrict {
		return nil
	}
	return ui.Container{Surface: "card", Tone: ui.Danger, Children: ui.Nodes{
		ui.Text{Style: "title", Text: l.say("机器人在这个群里还不能动手", "The bot can't act in this group yet", "ボットはまだこのグループで操作できません")},
		ui.Text{Text: l.say("在 Telegram 里把它设为群管理员，打开“删除消息”和“封禁用户”。", "Make it an admin in Telegram and allow “Delete messages” and “Ban users”.", "Telegram でボットを管理者にし、「メッセージの削除」と「ユーザーのブロック」を許可します。")},
	}}
}

func (l tongue) mode(set Settings, target map[string]any) ui.Node {
	args := map[string]any{"on": !set.Enforce}
	for k, v := range target {
		args[k] = v
	}
	if set.Enforce {
		return ui.Container{Surface: "card", Tone: ui.Mint, Children: ui.Nodes{
			ui.Text{Style: "title", Text: l.say("已经正式开始", "Acting for real", "本番稼働中")},
			ui.Text{Text: l.say("发现广告会按下面的步骤处罚。", "Ads are handled with the steps below.", "広告には下の手順で対処します。")},
			ui.Button{ID: "mode", Label: l.say("回到试运行", "Back to the trial run", "試運転に戻す"), Action: ui.Action{Do: "enforce", Args: args}},
		}}
	}
	return ui.Container{Surface: "card", Tone: ui.Lemon, Children: ui.Nodes{
		ui.Text{Style: "title", Text: l.say("试运行中：只记录，不动手", "Trial run: it only takes notes", "試運転中：記録だけで、何もしません")},
		ui.Text{Text: l.say("命令、举报和你在记录里点的处罚照样执行。", "Commands, reports and what you choose in the log still work.", "コマンド、通報、記録から選んだ操作は実行されます。")},
		ui.Button{ID: "mode", Look: "primary", Label: l.say("正式开始", "Start for real", "本番を始める"), Action: ui.Action{Do: "enforce", Args: args, Confirm: &ui.Confirm{
			Title: l.say("开始自动处罚？", "Start acting on ads?", "自動で対処を始めますか？"), Label: l.say("正式开始", "Start for real", "本番を始める"),
			Text: l.say("先看看记录里试运行会拦的有没有误伤。", "Check the trial hits in the log for mistakes first.", "先に記録で試運転の誤検出がないか確認してください。"),
		}}},
	}}
}

// limits 是数字设置的范围。
var limits = map[string][2]float64{"new_hours": {0, 720}, "old_days": {0, 365}, "old_messages": {1, 1000}, "mute_hours": {1, 8760}, "forget_days": {1, 365}, "check_minutes": {1, 60}, "pictures": {0, 1000}}

func (l tongue) form(set Settings, key string, target map[string]any) ui.Node {
	number := func(name string, value int, label, help string) ui.Field {
		low, high := limits[name][0], limits[name][1]
		return ui.Field{Key: name, Kind: "number", Label: label, Help: help, Value: value, Min: &low, Max: &high, Required: true}
	}
	step := func(name, value, label string) ui.Field {
		return ui.Field{Key: name, Kind: "select", Label: label, Value: value, Options: []ui.Option{
			{Value: Delete, Label: l.say("只删消息", "Delete the message", "メッセージを削除")},
			{Value: Mute, Label: l.say("删消息并禁言", "Delete and mute", "削除してミュート")},
			{Value: Hold, Label: l.say("一直禁言，等管理员决定", "Mute until an admin decides", "管理者が決めるまでミュート")},
			{Value: Kick, Label: l.say("移出群，可以再进", "Remove, can rejoin", "退出（再参加可）")},
			{Value: Ban, Label: l.say("封禁，说过的话全部消失", "Ban, all their messages disappear", "BAN（発言もすべて消える）")},
		}}
	}
	form := "rules-" + key
	section := func(title string, children ...ui.Node) ui.Node {
		return ui.Container{Surface: "card", Children: append(ui.Nodes{ui.Heading{Text: title, Level: 3}}, children...)}
	}
	return ui.Form{ID: form, Submit: &ui.Action{Do: "save", Args: target}, Children: ui.Nodes{
		section(l.say("什么算广告", "What counts as an ad", "広告の判定"),
			ui.Field{Key: "off", Kind: "boolean", Label: l.say("不管这里", "Leave it alone", "ここは管理しない"), Help: l.say("打开以后不检查、不记录，命令还能用。", "Nothing is checked or logged. Commands still work.", "確認も記録もしません。コマンドは使えます。"), Value: set.Off},
			ui.Field{Key: "level", Kind: "select", Label: l.say("松紧", "Strictness", "厳しさ"), Value: set.Level, Options: []ui.Option{
				{Value: rules.Loose, Label: l.say("松，只拦很明显的", "Loose: only the obvious", "ゆるい：明らかなものだけ")},
				{Value: rules.Normal, Label: l.say("普通", "Normal", "普通")},
				{Value: rules.Strict, Label: l.say("严，容易误伤", "Strict: more mistakes", "厳しい：誤検出が増える")},
			}},
			ui.Field{Key: "words", Kind: "long", Label: l.say("一定要拦的词", "Words that are always ads", "必ず止める語"), Value: strings.Join(set.Words, "\n"),
				Help: l.say("一行一个，拆开写和全角也认得出。用斜线包住的是正则表达式，例如 /便宜.{0,3}节点/。", "One per line. Split-up and full-width spellings are caught too. Wrap a regular expression in slashes, like /cheap.{0,3}nodes/.", "1 行に 1 つ。分割や全角の表記も見つけます。スラッシュで囲むと正規表現です。例 /cheap.{0,3}nodes/")},
			ui.Field{Key: "allow", Kind: "long", Label: l.say("放行的网址", "Links that are fine", "許可するリンク"), Value: strings.Join(set.Allow, "\n"),
				Help: l.say("一行一个，写域名就包括子域名，也可以带路径，例如 t.me/你的频道。", "One per line. A domain covers its subdomains. A path works too, like t.me/yourchannel.", "1 行に 1 つ。ドメインはサブドメインを含みます。t.me/yourchannel のようにパスも書けます。")},
			number("pictures", set.Pictures, l.say("每天读几张图片里的字", "Pictures to read per day", "1 日に文字を読む画像の数"),
				l.say("只读新人和不熟的人发的，每张调用一次看图的模型，要在插件的权限里打开“用模型”。写 0 就不读，二维码不用模型，一直会看。", "Only from people who aren't long-time members. Each one uses the vision model once and needs the model permission. 0 turns it off. QR codes need no model and are always checked.", "古参でない人の画像だけ。1 枚ごとに画像モデルを 1 回使い、モデルの権限が必要です。0 で無効。QR コードはモデルなしで常に確認します。")),
		),
		section(l.say("新人和老成员", "Newcomers and long-time members", "新人と古参"),
			number("new_hours", set.NewHours, l.say("进群多少小时内算新人", "Newcomer for this many hours", "新人とみなす時間"), l.say("新人看得更严。没说过三句话的也算新人。", "Newcomers are checked more closely. So is anyone with fewer than three messages.", "新人はより厳しく確認します。発言が 3 回未満の人も同じです。")),
			ui.Field{Key: "new_links", Kind: "boolean", Label: l.say("新人不能发网址和转发", "Newcomers can't post links or forwards", "新人のリンクと転送を禁止"), Help: l.say("放行的网址不受影响。", "Links on the list are still fine.", "許可したリンクは送れます。"), Value: set.NewLinks},
			number("old_days", set.OldDays, l.say("来了多少天算老成员", "Long-time member after days", "古参とみなす日数"), l.say("老成员说的话不检查。写 0 就谁都检查。", "Long-time members aren't checked. 0 checks everyone.", "古参の発言は確認しません。0 で全員を確認します。")),
			number("old_messages", set.OldMessages, l.say("还要说过多少句", "And after this many messages", "さらに必要な発言数"), ""),
		),
		section(l.say("怎么处罚", "What happens", "対処"),
			step("step1", set.Steps[0], l.say("第一次", "First time", "1 回目")), step("step2", set.Steps[1], l.say("第二次", "Second time", "2 回目")), step("step3", set.Steps[2], l.say("第三次以后", "From the third time", "3 回目以降")),
			number("mute_hours", set.MuteHours, l.say("禁言多少小时", "Hours to mute", "ミュートする時間"), ""),
			number("forget_days", set.ForgetDays, l.say("多少天以后不再算", "Forget after days", "回数を忘れる日数"), ""),
			ui.Field{Key: "tell", Kind: "select", Label: l.say("处罚以后告诉谁", "Who to tell", "通知先"), Value: set.Tell,
				Help: l.say("只删消息的不通知。管理员要先私聊过机器人才收得到。", "Deletions alone aren't announced. Admins only get messages after they've talked to the bot once.", "削除だけのときは知らせません。管理者は一度ボットに話しかけておく必要があります。"), Options: []ui.Option{
					{Value: TellAdmins, Label: l.say("私聊告诉管理员", "Message the admins", "管理者に個別に知らせる")},
					{Value: TellRoom, Label: l.say("在群里说一声", "Say so in the group", "グループで知らせる")},
					{Value: TellNone, Label: l.say("只写进记录", "Only log it", "記録だけ")},
				}},
		),
		section(l.say("进群", "Joining", "参加時"),
			ui.Field{Key: "check", Kind: "boolean", Label: l.say("新人先点一下才能发言", "Newcomers press a button before they can talk", "新人はボタンを押すまで発言できない"), Help: l.say("管理员拉进来的人不用点。试运行时不生效。", "People added by an admin skip it. It's off during the trial run.", "管理者が追加した人は不要です。試運転中は働きません。"), Value: set.Check},
			number("check_minutes", set.CheckMinutes, l.say("几分钟内要点", "Minutes to press it", "押すまでの分数"), ""),
			ui.Field{Key: "check_keep", Kind: "select", Label: l.say("没有点的人", "If they don't", "押さなかった人"), Value: map[bool]string{true: "keep", false: "kick"}[set.CheckKeep], Options: []ui.Option{
				{Value: "kick", Label: l.say("移出群，可以再进", "Remove, can rejoin", "退出（再参加可）")}, {Value: "keep", Label: l.say("留着，一直不能说话", "Keep them muted", "ミュートのまま残す")},
			}},
			ui.Field{Key: "notices", Kind: "select", Label: l.say("“某人加入了群组”", "“Someone joined the group”", "「〜がグループに参加しました」"), Value: set.Notices, Options: []ui.Option{
				{Value: NoticeAds, Label: l.say("名字像广告时删掉", "Delete when the name is an ad", "名前が広告なら削除")}, {Value: NoticeAll, Label: l.say("都删掉", "Always delete", "常に削除")}, {Value: NoticeKeep, Label: l.say("都留着", "Keep", "残す")},
			}},
		),
		ui.Button{ID: "save", Look: "primary", Label: l.say("保存", "Save", "保存"), Action: ui.Action{Do: "save", Args: target, Form: form}},
	}}
}

func (g *Guard) change(ctx context.Context, r plugin.UIRequest, l tongue) (ui.Reply, error) {
	g.policy.Lock()
	out, release, err := g.savePolicy(ctx, r, l)
	g.policy.Unlock()
	for _, key := range release {
		warn("没有解开验证禁言", g.settleCheck(ctx, key))
	}
	return out, err
}

func (g *Guard) savePolicy(ctx context.Context, r plugin.UIRequest, l tongue) (ui.Reply, []string, error) {
	key, _ := r.Args["group"].(string)
	group := parseGroup(key)
	set, own, err := g.Settings(ctx, group)
	if err != nil {
		return ui.Reply{}, nil, err
	}
	out := ui.Reply{Reload: true}
	if key != "" && !own && r.Action != "own" {
		return out, nil, nil // 别人刚改回共用的规则
	}
	next := set
	switch r.Action {
	case "own":
		if key == "" || own {
			return out, nil, nil
		}
	case "share":
		if key == "" {
			return ui.Reply{}, nil, nil
		}
		next, _, err = g.Settings(ctx, Group{})
		if err != nil {
			return ui.Reply{}, nil, err
		}
	case "enforce":
		next.Enforce, _ = r.Args["on"].(bool)
	default:
		if bad := l.fill(&next, r.Form); len(bad) > 0 {
			return ui.Reply{Errors: bad}, nil, nil
		}
		out.Toast = &ui.Toast{Text: l.say("保存好了", "Saved", "保存しました"), Tone: ui.Mint}
	}

	var release []string
	if set.verifies() != next.verifies() || (set.verifies() && set.CheckKeep != next.CheckKeep) {
		release, err = g.stopChecks(ctx, group)
		if err != nil {
			return ui.Reply{}, release, err
		}
	}
	at := settingsKey(group)
	if r.Action == "share" {
		err = settings.Delete(ctx, g.host, at)
	} else {
		err = settings.Put(ctx, g.host, at, next)
	}
	if err != nil {
		return ui.Reply{}, release, err
	}
	g.policySeq++
	g.changes[at] = g.policySeq
	return out, release, nil
}

// stopChecks 先存下取消验证，再改设置；即使重新开启也不会恢复旧验证。
func (g *Guard) stopChecks(ctx context.Context, group Group) (release []string, err error) {
	prefix := ""
	if group.GroupID != "" {
		prefix = group.key() + "|"
	}
	var stopped error
	owns := map[Group]bool{}
	err = each(ctx, g, pending, prefix, func(e plugin.Entry[Pending]) bool {
		p := e.Value
		if p.Resolution == checkDone {
			return true
		}
		if group.GroupID == "" {
			own, known := owns[p.Group]
			if !known {
				_, own, stopped = settings.Get(ctx, g.host, p.Group.key())
				if stopped != nil {
					return false
				}
				owns[p.Group] = own
			}
			if own {
				return true
			}
		}
		if p.Resolution != checkRelease {
			p.Resolution = checkRelease
			if stopped = pending.Put(ctx, g.host, e.Key, p); stopped != nil {
				return false
			}
		}
		release = append(release, e.Key)
		return true
	})
	if stopped != nil {
		return release, stopped
	}
	return release, err
}

// fill 把表单写进 set，返回哪一项不对。
func (l tongue) fill(set *Settings, form map[string]any) map[string]string {
	bad := map[string]string{}
	pick := func(key string, to *string, allowed ...string) {
		if v, ok := form[key].(string); ok && slices.Contains(allowed, v) {
			*to = v
		} else {
			bad[key] = l.say("选一项", "Pick one", "選んでください")
		}
	}
	number := func(key string, to *int) {
		v, ok := form[key].(float64)
		if low, high := limits[key][0], limits[key][1]; !ok || v != math.Trunc(v) || v < low || v > high {
			bad[key] = l.say("要在 ", "Must be ", "") + trim(low) + l.say(" 到 ", " to ", "〜") + trim(high) + l.say(" 之间", "", " の範囲で入力してください")
			return
		}
		*to = int(v)
	}
	lines := func(key string, most int) (out []string) {
		text, _ := form[key].(string)
		for v := range strings.Lines(text) {
			if v = strings.TrimSpace(v); v != "" && !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
		if len(out) > most {
			bad[key] = l.say("最多 ", "At most ", "最大 ") + trim(float64(most)) + l.say(" 行", " lines", " 行")
		}
		return out
	}
	yes := func(key string) bool { v, _ := form[key].(bool); return v }

	set.Off, set.NewLinks, set.Check = yes("off"), yes("new_links"), yes("check")
	pick("level", &set.Level, rules.Loose, rules.Normal, rules.Strict)
	for i, key := range []string{"step1", "step2", "step3"} {
		pick(key, &set.Steps[i], Delete, Mute, Hold, Kick, Ban)
	}
	pick("tell", &set.Tell, TellAdmins, TellRoom, TellNone)
	pick("notices", &set.Notices, NoticeAds, NoticeAll, NoticeKeep)
	var keep string
	pick("check_keep", &keep, "kick", "keep")
	set.CheckKeep = keep == "keep"
	number("new_hours", &set.NewHours)
	number("old_days", &set.OldDays)
	number("old_messages", &set.OldMessages)
	number("mute_hours", &set.MuteHours)
	number("forget_days", &set.ForgetDays)
	number("check_minutes", &set.CheckMinutes)
	number("pictures", &set.Pictures)
	set.Words, set.Allow = lines("words", 200), lines("allow", 200)
	for _, w := range set.Words {
		if err := rules.CheckWord(w); err != nil {
			bad["words"] = l.say("这一行用不了：", "This line doesn't work: ", "この行は使えません：") + clip(w, 40)
			break
		}
	}
	for _, v := range set.Allow {
		if strings.ContainsAny(v, " \t") || !strings.Contains(v, ".") {
			bad["allow"] = l.say("这一行不是网址：", "Not an address: ", "アドレスではありません：") + clip(v, 40)
			break
		}
	}
	return bad
}

func trim(v float64) string { return strconv.Itoa(int(v)) }
