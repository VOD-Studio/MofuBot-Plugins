package guard

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot-plugins/plugins/moderation/internal/rules"
	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

// 管理员对一条记录能做的事，除了处罚以外的几样。
const (
	Undo   = "undo"
	Ignore = "ignore"
	Trust  = "trust"

	originGroupCard   = "群卡"
	originPrivateCard = "管理员私信卡"
)

var (
	errGone     = errors.New("这条记录已经不在了")
	errHandled  = errors.New("已经处理过了")
	errManager  = errors.New("只有这个群的管理员能处理")
	errMutation = errors.New("上次平台操作的结果未能核对，请先在 Telegram 群管理里检查，不要重复执行")
	errStale    = errors.New("记录或处罚时长已变更，请重新发起")
	errNewer    = errors.New("另有更新的限制记录，不能从这条旧记录解除")
	errExpired  = errors.New("这条处罚已经到期，不会再发送解禁操作")
)

// Decide 由管理员处理一条记录。他亲手点的，试运行时也真的执行。
func (g *Guard) Decide(ctx context.Context, id, action, by string) (Case, error) {
	return g.decide(ctx, id, action, by, nil)
}

func (g *Guard) decide(ctx context.Context, id, action, by string, button *plugin.PressParams) (Case, error) {
	origin := "后台"
	if button != nil {
		origin = "群管理面板"
	}
	g.deciding.Lock()
	c, effect, err := g.decideLocked(ctx, id, action, by, origin, button, nil)
	g.deciding.Unlock()
	g.afterDecision(ctx, id, c, effect)
	return c, err
}

type decisionEffect struct {
	saved, lifted, penalized bool
}

func (g *Guard) afterDecision(ctx context.Context, id string, c Case, effect decisionEffect) {
	if effect.saved {
		g.refresh(ctx, id, c)
	}
	if effect.lifted {
		g.notifyLift(ctx, c)
	}
	if effect.penalized {
		g.tellPenalty(ctx, c)
	}
}

func (g *Guard) decideLocked(ctx context.Context, id, requested, by, origin string, button *plugin.PressParams, confirmed *confirmation) (Case, decisionEffect, error) {
	c, found, err := cases.Get(ctx, g.host, id)
	var effect decisionEffect
	if err != nil {
		return c, effect, err
	}
	if !found || button != nil && (c.SiteID != button.Room.SiteID || c.GroupID != button.GroupID) {
		return c, effect, errGone
	}
	// 私信回调和房间应用在入口绑定原群；真正处置时再查权限。
	checkManager := func() error {
		if button != nil && !g.manages(ctx, c.Room, button.Person.ID) {
			return fmt.Errorf("%w: %w", plugin.ErrRefused, errManager)
		}
		return nil
	}
	if err := checkManager(); err != nil {
		return c, effect, err
	}
	if c.Mutation != "" {
		return c, effect, errMutation
	}
	reviewBasis := c
	if c.liftAction() != "" && g.activeLift(c) == "" {
		reviewBasis.State = Expired
	}
	action, err := reviewChoice(reviewBasis, requested)
	if err != nil {
		return c, effect, err
	}
	if action != reviewOnly && !slices.Contains(c.choices(), action) {
		return c, effect, errHandled
	}
	before := c
	seconds, err := g.caseSeconds(ctx, c, action)
	if err != nil {
		return c, effect, err
	}
	if confirmed == nil && (origin == originGroupCard || origin == originPrivateCard) && highRisk(action, seconds) {
		return c, effect, errStale
	}
	if confirmed != nil && (confirmed.caseBefore.Group != c.Group || confirmed.caseBefore.Room != c.Room ||
		confirmed.caseBefore.Person.ID != c.Person.ID || confirmed.caseBefore.MessageID != c.MessageID ||
		confirmed.caseBefore.AppliedAt != c.AppliedAt || confirmed.caseBefore.State != c.State ||
		confirmed.caseBefore.Action != c.Action || confirmed.seconds != seconds) {
		return c, effect, errStale
	}
	var partial error
	actorID := ""
	if button != nil {
		actorID = button.Person.ID
	}
	actor := auditActor(by, actorID)
	run := func() error {
		if err := checkManager(); err != nil {
			return err
		}
		if action != Ignore && action != reviewOnly {
			p, err := g.confirmTarget(ctx, c.Room, c.Person, action == Undo || action == Trust)
			if err != nil {
				return fmt.Errorf("%w: %w", plugin.ErrRefused, err)
			}
			c.Person = p
		}
		c.Last, c.ActorID = by, actorID
		switch action {
		case reviewOnly:
			if requested == acceptAppeal && c.State != Undone {
				return g.forgive(ctx, c, false)
			}
		case Ignore:
			c.State = Ignored
		case Undo, Trust:
			if err := g.lift(ctx, id, c, actor); err != nil {
				return err
			}
			effect.lifted = c.liftAction() != ""
			if err := g.forgive(ctx, c, action == Trust); err != nil {
				if !effect.lifted {
					return err
				}
				partial = fmt.Errorf("处罚已解除，但未能更新累计次数：%w", err)
			}
			if c.State == Done {
				c.State = Undone
			} else {
				c.State = Ignored
			}
		default:
			if confirmed != nil && !g.now().Before(confirmed.until) {
				return fmt.Errorf("%w: %w", plugin.ErrRefused, errConfirmationExpired)
			}
			var appliedAt time.Time
			if err := g.mutateCase(ctx, id, action, actor, func() error {
				appliedAt = g.now()
				if confirmed != nil && !appliedAt.Before(confirmed.until) {
					return fmt.Errorf("%w: %w", plugin.ErrRefused, errConfirmationExpired)
				}
				if action == Delete {
					return g.host.ChatModerate(ctx, plugin.ChatModerateParams{
						Room: c.Room, Action: plugin.ModerateDelete, MessageIDs: []string{c.MessageID},
					})
				}
				op := action
				if action == Hold {
					op = plugin.ModerateMute
				}
				return g.host.ChatModerate(ctx, plugin.ChatModerateParams{Room: c.Room, Action: op, Person: c.Person.ID, Seconds: seconds})
			}); err != nil {
				return err
			}
			c.State, c.Action, c.Note = Done, action, ""
			c.setApplied(appliedAt, seconds)
			effect.penalized = action != Delete
			if effect.penalized && c.MessageID != "" && before.State != Done {
				// 处罚获准后仅清理仍在的原消息。自动拦下的广告和封禁已清理的消息不再请求。
				list, err := g.host.ChatMessages(ctx, plugin.ChatMessagesParams{Room: c.Room, IDs: []string{c.MessageID}})
				if err == nil && len(list) == 1 && list[0].Room == c.Room && list[0].GroupID == c.GroupID &&
					list[0].ID == c.MessageID && list[0].Sender.ID == c.Person.ID {
					err = g.host.ChatModerate(ctx, plugin.ChatModerateParams{
						Room: c.Room, Action: plugin.ModerateDelete, MessageIDs: []string{c.MessageID},
					})
				}
				if err != nil {
					c.Note = "未能清理原消息：" + clip(err.Error(), 120)
				}
			}
		}
		return nil
	}

	lift := c.liftAction()
	switch {
	case action == Mute || action == Hold || action == Kick || action == Ban,
		(action == Undo || action == Trust) && lift == plugin.ModerateUnmute:
		err = g.overrideCheck(ctx, c.Group, c.Person.ID, run)
	case (action == Undo || action == Trust) && lift != "":
		err = g.withPersonCheck(c, run)
	default:
		err = run()
	}
	if err != nil {
		return before, effect, err
	}
	now := g.now()
	c.finishReview(now, requested, by)
	auditAction := labels[action]
	switch requested {
	case acceptAppeal:
		auditAction = "通过申诉，记为误判"
		if action == Undo {
			auditAction += "并撤销处罚"
		}
	case rejectAppeal:
		auditAction = "驳回申诉"
	}
	if origin != actor {
		auditAction = origin + "：" + auditAction
	}
	c.record(now, actor, auditAction)
	c.Mutation = ""
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if err := cases.Update(finish, g.host, id, func(latest *Case) error {
		if latest.Kind == "" {
			return errGone
		}
		c.Cards = latest.Cards
		*latest = c
		return nil
	}); err != nil {
		if effect.penalized || effect.lifted || action == Delete {
			return c, effect, fmt.Errorf("平台已执行，但未能更新记录：%w", err)
		}
		return c, effect, err
	}
	effect.saved = true
	return c, effect, partial
}

// choices 是现在能做的事，最常用的在前面。
func (c Case) choices() []string {
	if c.Kind == KindExternal || c.State == Expired || c.Mutation != "" || c.Kind == KindManual && c.State != Done {
		return nil
	}
	someone := c.Person.ID != "" && !channel(c.Person.ID)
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

// liftAction 是这条已执行的处罚对应的解除操作。踢出和删消息不能解除。
func (c Case) liftAction() string {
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

func (g *Guard) activeLift(c Case) string {
	if c.Kind == KindExternal || c.Mutation != "" || c.Until > 0 && c.Until <= g.now().Unix() {
		return ""
	}
	return c.liftAction()
}

func newerDecision(a Case, aID string, b Case, bID string) bool {
	x, y := a.AppliedAt, b.AppliedAt
	if x == 0 {
		x = time.Unix(a.At, 0).UnixNano()
	}
	if y == 0 {
		y = time.Unix(b.At, 0).UnixNano()
	}
	return x > y || x == y && aID < bID
}

// lift 在目标成员的锁内检查更晚的处罚。外部管理员的动作不能被旧记录覆盖。
func (g *Guard) lift(ctx context.Context, id string, c Case, actor string) error {
	op := c.liftAction()
	if op == "" {
		return nil
	}
	if g.activeLift(c) == "" {
		return fmt.Errorf("%w: %w", plugin.ErrRefused, errExpired)
	}
	newer := false
	var banID string
	var lastBan Case
	err := each(ctx, g, cases, "", func(e plugin.Entry[Case]) bool {
		v := e.Value
		if e.Key == id || v.Group != c.Group || v.Person.ID != c.Person.ID {
			return true
		}
		same := func(action string) bool {
			if op == plugin.ModerateUnmute {
				return action == Mute || action == Hold || action == plugin.ModerateUnmute
			}
			return action == Ban || action == plugin.ModerateUnban
		}
		applied := v.State == Done || v.State == Undone || v.State == Expired
		if same(v.Mutation) || same(v.Action) && applied && newerDecision(v, e.Key, c, id) {
			newer = true
			return false
		}
		if op == plugin.ModerateUnmute {
			if v.Mutation == Ban {
				newer = true
				return false
			}
			if applied && (v.Action == Ban || v.Action == plugin.ModerateUnban) &&
				(banID == "" || newerDecision(v, e.Key, lastBan, banID)) {
				banID, lastBan = e.Key, v
			}
		}
		return true
	})
	if err != nil {
		return fmt.Errorf("%w: %w", plugin.ErrRefused, err)
	}
	// Telegram 的成员权限接口不是只改一项；已有封禁时不从禁言记录改权限。
	if newer || lastBan.Action == Ban && lastBan.State == Done && (lastBan.Until == 0 || lastBan.Until > g.now().Unix()) {
		return fmt.Errorf("%w: %w", plugin.ErrRefused, errNewer)
	}
	return g.mutateCase(ctx, id, op, actor, func() error {
		return g.host.ChatModerate(ctx, plugin.ChatModerateParams{Room: c.Room, Action: op, Person: c.Person.ID})
	})
}

func (g *Guard) withPersonCheck(c Case, run func() error) error {
	g.policy.RLock()
	defer g.policy.RUnlock()
	lock := g.checkLock(c.person(c.Person.ID))
	lock.Lock()
	defer lock.Unlock()
	return run()
}

func denied(err error) bool {
	return errors.Is(err, plugin.ErrRefused) || errors.Is(err, plugin.ErrUnsupported)
}

// mutateCase 在请求平台之前写下执行标记。结果不明确时保留标记，避免重复处罚或解除。
func (g *Guard) mutateCase(ctx context.Context, id, action, actor string, run func() error) error {
	err := cases.Update(ctx, g.host, id, func(c *Case) error {
		if c.Kind == "" {
			return errGone
		}
		if c.Mutation != "" {
			return errMutation
		}
		c.Mutation = action
		c.record(g.now(), actor, "请求平台操作："+action)
		return nil
	})
	if err != nil {
		return fmt.Errorf("%w: %w", plugin.ErrRefused, err)
	}
	err = run()
	if denied(err) {
		finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		warn("没有清除平台操作标记", cases.Update(finish, g.host, id, func(c *Case) error {
			c.Mutation = ""
			c.record(g.now(), actor, "平台拒绝操作："+action)
			return nil
		}))
	}
	return err
}

func (g *Guard) caseSeconds(ctx context.Context, c Case, action string) (int64, error) {
	if action != Mute {
		return 0, nil
	}
	set, _, err := g.Settings(ctx, c.Group)
	return int64(set.MuteHours) * 3600, err
}

func auditActor(display, id string) string {
	display = clip(strings.Join(strings.Fields(display), " "), 80)
	if id == "" || display == id {
		return display
	}
	if display == "" {
		return id
	}
	return display + " (" + id + ")"
}

func (c *Case) setApplied(now time.Time, seconds int64) {
	c.AppliedAt, c.Until = now.UnixNano(), 0
	c.Hours = int((seconds + 3599) / 3600)
	if seconds > 0 {
		c.Until = now.Unix() + seconds
	}
}

// forgive 去掉这条记录记下的一次，trusted 时以后都放行。
func (g *Guard) forgive(ctx context.Context, c Case, trusted bool) error {
	return people.Update(ctx, g.host, c.person(c.Person.ID), func(p *Person) error {
		p.forgive(c)
		p.Trusted = p.Trusted || trusted
		p.Name, p.Username = c.Person.Name, c.Person.Username
		if p.First == 0 {
			p.First, p.Seen = g.now().Unix(), g.now().Unix()
		}
		return nil
	})
}

var labels = map[string]string{Undo: "撤销", Ignore: "没问题", Trust: "以后都放行", Delete: "删消息", Mute: "禁言", Hold: "限制发言", Kick: "移出群", Ban: "封禁"}

// buttons 是管理员卡片上的按钮，太多了不好点，信任只在后台里。
func (c Case) buttons(id string) (rows [][]plugin.ChatButton) {
	var row []plugin.ChatButton
	for _, action := range c.choices() {
		if action == Trust {
			continue
		}
		row = append(row, plugin.ChatButton{Text: labels[action], Data: "c:" + action + ":" + id})
		if len(row) == 2 {
			rows, row = append(rows, row), nil
		}
	}
	if row != nil {
		rows = append(rows, row)
	}
	return rows
}

func name(p plugin.ChatPerson) string {
	out := plugin.EscapeChat(clip(strings.TrimSpace(p.Name), 60))
	if out == "" {
		out = "没有名字的人"
	}
	if p.Username != "" {
		out += "（" + plugin.EscapeChat(p.Username) + "）" // 不写 @，免得叫到对方
	}
	return out
}

func length(hours int) string {
	if hours > 0 && hours%24 == 0 {
		return fmt.Sprintf("%d 天", hours/24)
	}
	return fmt.Sprintf("%d 小时", hours)
}

// done 用一句话说现在怎么样了。
func (c Case) done() string {
	switch c.State {
	case Waiting:
		return "等管理员处理"
	case Trial:
		return "试运行，没有动手"
	case Ignored:
		return "没问题"
	case Undone:
		return "已经撤销"
	case Failed:
		return "没有成功：" + c.Note
	case Expired:
		return "处罚期限已到"
	}
	switch c.Action {
	case Mute:
		if c.Until > 0 && c.AppliedAt > 0 {
			return "已禁言 " + spoken(time.Duration(c.Until-time.Unix(0, c.AppliedAt).Unix())*time.Second)
		}
		if c.Hours == 0 {
			return "已禁言（无到期时间）"
		}
		return "已禁言 " + length(c.Hours)
	case Hold:
		return "已禁言，等管理员决定"
	case Warn:
		return "已警告"
	case Kick:
		return "已移出群"
	case Ban:
		return "已封禁"
	}
	return "已删消息"
}

var reasons = map[string]string{
	rules.Contact: "留联系方式", rules.Reach: "让人私聊", rules.Lure: "赚钱和福利", rules.Trade: "灰产", rules.Adult: "色情", rules.Gamble: "博彩", rules.Split: "把词拆开写", rules.Name: "名字像广告",
	rules.Invite: "拉人的网址", rules.Link: "没放行的网址", rules.Short: "看不出去哪的短网址", rules.Forward: "转发", rules.Quote: "引用别处的话", rules.Card: "名片", rules.Story: "动态", rules.Via: "借机器人发的",
	rules.Poll: "投票", rules.QR: "图片里的二维码", rules.Repeat: "刷屏", rules.Newcomer: "新人", rules.Custom: "你设的关键词", rules.Forbidden: "新人不能发网址和转发",
}

func why(hits []rules.Hit) string {
	out := make([]string, 0, len(hits))
	for _, h := range hits {
		text := reasons[h.Rule]
		if h.Detail != "" && h.Rule != rules.Name {
			text += "“" + clip(strings.ReplaceAll(h.Detail, "\n", " "), 30) + "”"
		}
		out = append(out, text)
	}
	return strings.Join(out, "、")
}

func (c Case) card() string {
	title := map[string]string{KindAd: "拦下一条广告", KindReport: "有人举报", KindSuspect: "可能是广告"}[c.Kind]
	if title == "" {
		title = "处罚"
	}
	who := "谁：" + name(c.Person)
	if c.Kind == KindReport {
		who = "被举报人：" + name(c.Person)
		if c.Text != "" {
			who += " · " + plugin.EscapeChat(c.Person.ID)
		}
	}
	lines := []string{"**" + title + " · " + plugin.EscapeChat(c.done()) + "**", "群：" + plugin.EscapeChat(c.RoomName), who}
	if (c.Kind == KindAd || c.Kind == KindCheck) && c.State == Waiting {
		action := labels[c.Action]
		if c.Action == Mute {
			action += " " + length(c.Hours)
		}
		lines = append(lines, "建议："+action+"（尚未对成员执行）")
	}
	if c.Text != "" {
		lines = append(lines, "说了："+plugin.EscapeChat(clip(c.Text, 200)))
	}
	if len(c.Hits) > 0 {
		lines = append(lines, "原因："+plugin.EscapeChat(why(c.Hits)))
	}
	if c.Last != "" {
		lines = append(lines, "处理的人："+plugin.EscapeChat(c.Last))
	}
	if c.State == Done && (c.Action == Mute || c.Action == Hold || c.Action == Kick || c.Action == Ban) {
		lines = append(lines, appealTip)
	}
	return strings.Join(lines, "\n")
}

var quiet = plugin.ChatStyle{Markdown: true, NoPreview: true}

// tell 把记录发给管理员，发出去的写进 c.Cards，返回有没有人收到。
func (g *Guard) tell(ctx context.Context, set Settings, id string, c *Case) bool {
	switch set.Tell {
	case TellNone:
		return false
	case TellRoom:
		return g.post(ctx, id, c)
	}
	managers, err := g.host.ChatPeople(ctx, plugin.ChatPeopleParams{Room: c.Room})
	if err != nil {
		warn("没有找到管理员", err)
		return false
	}
	now := g.now()
	for _, p := range managers {
		if !p.Manage || p.ID == "" || p.Automated || p.Self || channel(p.ID) || len(c.Cards) >= 10 {
			continue
		}
		key := c.SiteID + "|" + p.ID
		if c.Kind != KindReport {
			g.mu.Lock()
			skip := now.Sub(g.silent[key]) < time.Hour
			g.mu.Unlock()
			if skip {
				continue
			}
		}
		sent, err := g.host.ChatSend(ctx, plugin.ChatSendParams{Room: c.Room, Person: p.ID, Text: c.card(), Buttons: c.buttons(id), ChatStyle: quiet})
		if err != nil {
			// 自动通知别反复找收不到私信的人；手工重试举报不等这一个小时。
			if c.Kind != KindReport {
				g.mu.Lock()
				g.silent[key] = now
				g.mu.Unlock()
			}
			continue
		}
		c.Cards = append(c.Cards, Card{Room: sent.Room, MessageID: sent.MessageID, Recipient: p.ID})
	}
	return len(c.Cards) > 0
}

// attach 记下卡片发到了哪里。发出去以后可能马上就有人点，所以只改这一项。
func (g *Guard) attach(ctx context.Context, id string, cards []Card) {
	var now Case
	if err := cases.Update(ctx, g.host, id, func(c *Case) error {
		if c.Kind == "" {
			return errGone
		}
		c.Cards = cards
		now = *c
		return nil
	}); err != nil {
		warn("没有记下卡片", err)
		return
	}
	if now.State != Waiting && now.Last != "" {
		g.refresh(ctx, id, now)
	}
}

// post 把记录发在群里，按钮只有管理员点得动。广告的内容不再说一遍。
func (g *Guard) post(ctx context.Context, id string, c *Case) bool {
	public := *c
	public.Text, public.Hits, public.By = "", nil, ""
	sent, err := g.host.ChatSend(ctx, plugin.ChatSendParams{Room: c.Room, Text: public.card(), Buttons: c.buttons(id), ChatStyle: quiet})
	if err != nil {
		warn("没有在群里说明", err)
		return false
	}
	c.Cards = append(c.Cards, Card{Room: sent.Room, MessageID: sent.MessageID})
	return true
}

// refresh 改掉发出去的卡片，别的管理员就知道已经处理过了。
func (g *Guard) refresh(ctx context.Context, id string, c Case) {
	for _, card := range c.Cards {
		shown := c
		if card.Room == c.Room {
			shown.Text, shown.Hits, shown.By = "", nil, ""
		}
		warn("没有改掉卡片", g.host.ChatEdit(ctx, plugin.ChatEditParams{Room: card.Room, MessageID: card.MessageID, Text: shown.card(), Buttons: c.buttons(id), ChatStyle: quiet}))
	}
}

func (g *Guard) press(ctx context.Context, p plugin.PressParams) (plugin.PressResult, error) {
	kind, rest, _ := strings.Cut(p.Data, ":")
	switch kind {
	case "j":
		return g.pass(ctx, p, rest)
	case "m", "a":
		return g.panelPress(ctx, p)
	case "q":
		return g.confirmPress(ctx, p, rest)
	case "c":
		action, id, _ := strings.Cut(rest, ":")
		return g.pressCase(ctx, p, id, action), nil
	default:
		return plugin.PressResult{Toast: errGone.Error()}, nil
	}
}

func (g *Guard) pressCase(ctx context.Context, p plugin.PressParams, id, action string) plugin.PressResult {
	g.deciding.Lock()
	c, found, err := cases.Get(ctx, g.host, id)
	if err != nil {
		g.deciding.Unlock()
		return decisionToast(c, err)
	}
	if !found || c.SiteID != p.Room.SiteID || (p.Room == c.Room && p.GroupID != c.GroupID) {
		g.deciding.Unlock()
		return decisionToast(c, errGone)
	}
	if !slices.ContainsFunc(c.Cards, func(card Card) bool {
		return card.Room == p.Room && card.MessageID == p.MessageID && (card.Recipient == "" || card.Recipient == p.Person.ID)
	}) {
		g.deciding.Unlock()
		return decisionToast(c, errGone)
	}
	if !g.manages(ctx, c.Room, p.Person.ID) {
		g.deciding.Unlock()
		return decisionToast(c, errManager)
	}
	if c.Mutation != "" {
		g.deciding.Unlock()
		return decisionToast(c, errMutation)
	}
	if action == Trust || !slices.Contains(c.choices(), action) {
		g.deciding.Unlock()
		return decisionToast(c, errHandled)
	}
	seconds, err := g.caseSeconds(ctx, c, action)
	if err != nil {
		g.deciding.Unlock()
		return decisionToast(c, err)
	}
	origin := originGroupCard
	if p.Room != c.Room {
		origin = originPrivateCard
	}
	if highRisk(action, seconds) {
		roomOK, err := g.moderationRoom(ctx, c.Room, c.GroupID)
		if err == nil && !roomOK {
			err = errors.New(telegramGroups)
		}
		if err == nil {
			c.Person, err = g.confirmTarget(ctx, c.Room, c.Person, false)
		}
		if err == nil {
			err = g.askConfirm(ctx, confirmation{actor: p.Person.ID, action: action, id: id, source: origin, seconds: seconds, caseBefore: c})
		}
		g.deciding.Unlock()
		if err != nil {
			return decisionToast(c, err)
		}
		return plugin.PressResult{Toast: "请在确认卡片上确认或取消，未确认不会执行。"}
	}
	p.Room, p.GroupID = c.Room, c.GroupID
	c, effect, err := g.decideLocked(ctx, id, action, p.Person.Name, origin, &p, nil)
	g.deciding.Unlock()
	g.afterDecision(ctx, id, c, effect)
	return decisionToast(c, err)
}

func decisionToast(c Case, err error) plugin.PressResult {
	if errors.Is(err, errHandled) {
		return plugin.PressResult{Toast: err.Error() + "：" + c.done()}
	}
	if err != nil {
		return plugin.PressResult{Toast: clip(err.Error(), 180), Alert: true}
	}
	return plugin.PressResult{Toast: c.done()}
}

func (g *Guard) manages(ctx context.Context, room plugin.RoomRef, person string) bool {
	p, err := g.currentPerson(ctx, room, person)
	return err == nil && p.Manage
}
