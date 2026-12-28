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
)

var (
	errGone    = errors.New("这条记录已经不在了")
	errHandled = errors.New("已经处理过了")
	errManager = errors.New("只有这个群的管理员能处理")
)

// Decide 由管理员处理一条记录。他亲手点的，试运行时也真的执行。
func (g *Guard) Decide(ctx context.Context, id, action, by string) (Case, error) {
	return g.decide(ctx, id, action, by, nil)
}

func (g *Guard) decide(ctx context.Context, id, action, by string, button *plugin.PressParams) (Case, error) {
	g.deciding.Lock()
	defer g.deciding.Unlock()
	c, found, err := cases.Get(ctx, g.host, id)
	if err != nil {
		return c, err
	}
	if !found || button != nil && c.SiteID != button.Room.SiteID {
		return c, errGone
	}
	// 私信里的按钮也按原群的身份判断，等到轮到它执行时再查。
	checkManager := func() error {
		if button != nil && !g.manages(ctx, c.Room, button.Person.ID) {
			return errManager
		}
		return nil
	}
	if !slices.Contains(c.choices(), action) {
		if err := checkManager(); err != nil {
			return c, err
		}
		return c, errHandled
	}
	before := c
	run := func() error {
		if err := checkManager(); err != nil {
			return fmt.Errorf("%w: %w", plugin.ErrRefused, err)
		}
		if action != Ignore {
			p, err := g.confirmTarget(ctx, c.Room, c.Person, action == Undo || action == Trust)
			if err != nil {
				return fmt.Errorf("%w: %w", plugin.ErrRefused, err)
			}
			c.Person = p
		}
		c.Last = by
		switch action {
		case Ignore:
			c.State = Ignored
		case Undo, Trust:
			if err := g.lift(ctx, c); err != nil {
				return err
			}
			if err := g.forgive(ctx, c, action == Trust); err != nil {
				return err
			}
			if c.State == Done || c.State == Failed {
				c.State = Undone
			} else {
				c.State = Ignored
			}
		default:
			c.Action, c.Hours = action, 0
			if action == Mute {
				set, _, err := g.Settings(ctx, c.Group)
				if err != nil {
					return fmt.Errorf("%w: %w", plugin.ErrRefused, err)
				}
				c.Hours = set.MuteHours
			}
			if c.MessageID != "" && (c.State != Done || action == Delete) {
				// 消息可能已经被人删了，删不掉也继续处罚。
				err := g.host.ChatModerate(ctx, plugin.ChatModerateParams{Room: c.Room, Action: plugin.ModerateDelete, MessageIDs: []string{c.MessageID}})
				if action == Delete && err != nil {
					return err
				}
			}
			c.State = ""
			return g.apply(ctx, &c)
		}
		return nil
	}

	switch {
	case action == Mute || action == Kick || action == Ban,
		(action == Undo || action == Trust) && c.liftAction() == plugin.ModerateUnmute:
		err = g.overrideCheck(ctx, c.Group, c.Person.ID, run)
	default:
		err = run()
	}
	if err != nil {
		return before, err
	}
	if err := cases.Update(ctx, g.host, id, func(latest *Case) error {
		if latest.Kind == "" {
			return errGone
		}
		c.Cards = latest.Cards
		*latest = c
		return nil
	}); err != nil {
		return c, err
	}
	g.refresh(ctx, id, c)
	return c, nil
}

// choices 是现在能做的事，最常用的在前面。
func (c Case) choices() []string {
	someone := c.Person.ID != "" && !channel(c.Person.ID)
	var out []string
	switch c.State {
	case Waiting, Trial, Failed:
		if c.MessageID != "" {
			out = append(out, Delete)
		}
		if someone {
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

func (g *Guard) lift(ctx context.Context, c Case) error {
	if action := c.liftAction(); action != "" {
		return g.host.ChatModerate(ctx, plugin.ChatModerateParams{Room: c.Room, Action: action, Person: c.Person.ID})
	}
	return nil
}

// forgive 去掉这条记录记下的一次，trusted 时以后都放行。
func (g *Guard) forgive(ctx context.Context, c Case, trusted bool) error {
	return people.Update(ctx, g.host, c.person(c.Person.ID), func(p *Person) error {
		drop := func(list []int64) []int64 { return slices.DeleteFunc(list, func(at int64) bool { return at == c.At }) }
		p.Strikes, p.Trial, p.Burst = drop(p.Strikes), drop(p.Trial), 0
		p.Trusted = p.Trusted || trusted
		p.Name, p.Username = c.Person.Name, c.Person.Username
		if p.First == 0 {
			p.First, p.Seen = g.now().Unix(), g.now().Unix()
		}
		return nil
	})
}

var labels = map[string]string{Undo: "撤销", Ignore: "没问题", Trust: "以后都放行", Delete: "删消息", Mute: "禁言", Kick: "移出群", Ban: "封禁"}

// buttons 是管理员卡片上的按钮，太多了不好点，信任只在后台里。
func (c Case) buttons(id string) (rows [][]plugin.ChatButton) {
	var row []plugin.ChatButton
	for _, action := range c.choices() {
		if action == Trust || action == Kick {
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
	}
	switch c.Action {
	case Mute:
		return "已禁言 " + length(c.Hours)
	case Hold:
		return "已禁言，等管理员决定"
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
	lines := []string{"**" + title + " · " + plugin.EscapeChat(c.done()) + "**", "群：" + plugin.EscapeChat(c.RoomName), "谁：" + name(c.Person)}
	if c.Text != "" {
		lines = append(lines, "说了："+plugin.EscapeChat(clip(c.Text, 200)))
	}
	if len(c.Hits) > 0 {
		lines = append(lines, "原因："+plugin.EscapeChat(why(c.Hits)))
	}
	if c.By != "" {
		lines = append(lines, "举报的人："+plugin.EscapeChat(c.By))
	}
	if c.Last != "" {
		lines = append(lines, "处理的人："+plugin.EscapeChat(c.Last))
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
		if p.Automated || p.Self || len(c.Cards) >= 10 {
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
		c.Cards = append(c.Cards, Card{sent.Room, sent.MessageID})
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
	c.Cards = append(c.Cards, Card{sent.Room, sent.MessageID})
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
	if kind == "j" {
		return g.pass(ctx, p, rest)
	}
	if kind != "c" {
		return plugin.PressResult{Toast: errGone.Error()}, nil
	}
	action, id, _ := strings.Cut(rest, ":")
	c, err := g.decide(ctx, id, action, p.Person.Name, &p)
	if errors.Is(err, errGone) {
		return plugin.PressResult{Toast: err.Error()}, nil
	}
	if errors.Is(err, errHandled) {
		return plugin.PressResult{Toast: err.Error() + "：" + c.done()}, nil
	}
	if err != nil {
		return plugin.PressResult{Toast: clip(err.Error(), 180), Alert: true}, nil
	}
	return plugin.PressResult{Toast: c.done()}, nil
}

func (g *Guard) manages(ctx context.Context, room plugin.RoomRef, person string) bool {
	p, err := g.currentPerson(ctx, room, person)
	return err == nil && p.Manage
}
