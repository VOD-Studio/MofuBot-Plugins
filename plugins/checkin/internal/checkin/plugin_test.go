package checkin

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

func openCheckin(t *testing.T, dir, timezone string, now func() time.Time) *plugin.Plugin {
	t.Helper()
	p := newCheckin(now)
	var config map[string]any
	if timezone != "" {
		config = map[string]any{"timezone": timezone}
	}
	if err := p.Init(t.Context(), nil, plugin.InitializeParams{DataDir: dir, Config: config}); err != nil {
		t.Fatal(err)
	}
	return p
}

func commandFor(t *testing.T, p *plugin.Plugin, name string) plugin.Command {
	t.Helper()
	for _, command := range p.Commands {
		if command.Name == name {
			return command
		}
	}
	t.Fatalf("命令 %q 未注册", name)
	return plugin.Command{}
}

func runCommand(t *testing.T, p *plugin.Plugin, scope plugin.Scope, name, args string) (plugin.Result, error) {
	t.Helper()
	return commandFor(t, p, name).Run(t.Context(), args, scope)
}

func checkReply(t *testing.T, p *plugin.Plugin, scope plugin.Scope, name, args string, want ...string) string {
	t.Helper()
	out, err := runCommand(t, p, scope, name, args)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range want {
		if !strings.Contains(out.Text, part) {
			t.Errorf("/%s %s 回复 %q，缺少 %q", name, args, out.Text, part)
		}
	}
	return out.Text
}

func privateScope(site, user string) plugin.Scope {
	return plugin.Scope{SiteID: site, Owner: user, Speaker: user}
}

func TestCheckinDeduplicatesAndRestartsStreak(t *testing.T) {
	// 中国时区的跨年午夜，比 UTC 日期切换早 8 小时。
	now := time.Date(2024, 12, 31, 15, 59, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	dir := t.TempDir()
	p := openCheckin(t, dir, "", clock)
	scope := privateScope("site", "user:internal-person")
	checkReply(t, p, scope, "checkin", "", "2024-12-31", "签到成功", "连续 1 天", "累计 1 积分")

	p = openCheckin(t, dir, "", clock)
	checkReply(t, p, scope, "checkin", "", "今天已签到", "连续 1 天", "累计 1 积分")
	now = now.Add(time.Minute)
	checkReply(t, p, scope, "stamps", "", "2025-01", "已签到 0/31 天", "当前连续 1 天")
	checkReply(t, p, scope, "checkin", "", "2025-01-01", "连续 2 天", "累计 2 积分")
	checkReply(t, p, scope, "stamps", "2024-12", "已签到 1/31 天", "31*")

	now = now.AddDate(0, 0, 2)
	checkReply(t, p, scope, "stamps", "", "当前连续 0 天")
	checkReply(t, p, scope, "checkin", "", "2025-01-03", "连续 1 天", "累计 3 积分")
}

func TestConcurrentCheckinAwardsOnlyOnePoint(t *testing.T) {
	p := openCheckin(t, t.TempDir(), "UTC", func() time.Time {
		return time.Date(2024, 4, 1, 8, 0, 0, 0, time.UTC)
	})
	scope := privateScope("site", "user:internal-person")
	type reply struct {
		text string
		err  error
	}
	const requests = 8
	start := make(chan struct{})
	results := make(chan reply, requests)
	run, ctx := commandFor(t, p, "checkin").Run, t.Context()
	for range requests {
		go func() {
			<-start
			out, err := run(ctx, "", scope)
			results <- reply{out.Text, err}
		}()
	}
	close(start)
	successes := 0
	for range requests {
		out := <-results
		if out.err != nil {
			t.Fatal(out.err)
		}
		if strings.Contains(out.text, "签到成功") {
			successes++
		} else if !strings.Contains(out.text, "今天已签到") {
			t.Errorf("并发签到返回意外内容：%q", out.text)
		}
	}
	if successes != 1 {
		t.Errorf("并发签到成功 %d 次，预期 1 次", successes)
	}
	checkReply(t, p, scope, "rank", "", "1 积分")
}

func TestCheckinIsolatesSitesRoomsAndPrivateChat(t *testing.T) {
	p := openCheckin(t, t.TempDir(), "UTC", func() time.Time {
		return time.Date(2024, 4, 1, 8, 0, 0, 0, time.UTC)
	})
	andrew := plugin.Scope{SiteID: "one", Owner: "room-a", Speaker: "user:andrew-id", Room: true, UserName: "安德鲁"}
	checkReply(t, p, andrew, "checkin", "", "签到成功")
	otherPerson := andrew
	otherPerson.Speaker, otherPerson.UserName = "user:bob-id", "鲍勃"
	checkReply(t, p, otherPerson, "stamps", "", "已签到 0/30 天")
	checkReply(t, p, otherPerson, "rank", "", "安德鲁")

	otherRoom, otherSite := andrew, andrew
	otherRoom.Owner, otherSite.SiteID = "room-b", "two"
	private := privateScope(andrew.SiteID, andrew.Speaker)
	collision := privateScope(andrew.SiteID, andrew.Owner)
	for _, scope := range []plugin.Scope{otherRoom, otherSite, private, collision} {
		checkReply(t, p, scope, "rank", "", "还没有签到记录")
		checkReply(t, p, scope, "stamps", "", "已签到 0/30 天")
		checkReply(t, p, scope, "checkin", "", "签到成功", "累计 1 积分")
	}
	checkReply(t, p, andrew, "checkin", "", "今天已签到", "累计 1 积分")

	noSpeaker, mismatchedPrivate := andrew, private
	noSpeaker.Speaker, mismatchedPrivate.Speaker = "", andrew.Owner
	for _, scope := range []plugin.Scope{noSpeaker, mismatchedPrivate} {
		if _, err := runCommand(t, p, scope, "checkin", ""); err == nil {
			t.Error("无法识别的身份仍可签到")
		}
	}
}

func TestRankingOrdersTiesAndHidesUnderlyingIDs(t *testing.T) {
	now := time.Date(2024, 6, 1, 0, 0, 0, 0, time.UTC)
	p := openCheckin(t, t.TempDir(), "UTC", func() time.Time { return now })
	scope := plugin.Scope{SiteID: "one", Owner: "room", Room: true}
	for i := range 12 {
		scope.Speaker = fmt.Sprintf("user:internal-%02d", i)
		scope.UserName = fmt.Sprintf("成员%02d", i)
		if i == 0 {
			scope.UserName = "internal-00"
		}
		if i == 1 {
			scope.UserName = "小青\n冒充新行"
		}
		checkReply(t, p, scope, "checkin", "", "签到成功")
	}
	now = now.AddDate(0, 0, 1)
	scope.Speaker, scope.UserName = "user:internal-01", "小青\n冒充新行"
	checkReply(t, p, scope, "checkin", "", "累计 2 积分")
	rank := checkReply(t, p, scope, "rank", "", "第 1 名｜小青 冒充新行 · 2 积分", "第 2 名｜匿名成员 · 1 积分", "第 2 名｜成员02 · 1 积分")
	if strings.Contains(rank, "internal-") || strings.Contains(rank, "\n冒充新行") || strings.Count(rank, " 名｜") != 10 {
		t.Errorf("排行榜泄露标识、插入新行或超过 10 位：%q", rank)
	}
	if strings.Index(rank, "成员02") >= strings.Index(rank, "成员03") || strings.Contains(rank, "成员11") {
		t.Errorf("同分排序或截断错误：%q", rank)
	}
}

func TestCommandArgumentsDoNotSignIn(t *testing.T) {
	p := openCheckin(t, t.TempDir(), "UTC", func() time.Time {
		return time.Date(2024, 6, 1, 8, 0, 0, 0, time.UTC)
	})
	scope := privateScope("site", "user:internal-person")
	checkReply(t, p, scope, "checkin", "2024-05-31", "用法")
	checkReply(t, p, scope, "stamps", "", "已签到 0/30 天")
	checkReply(t, p, scope, "rank", "", "还没有签到记录")
	checkReply(t, p, scope, "checkin", "", "累计 1 积分")
}

func TestCalendarLeapMonthAndConfiguredZone(t *testing.T) {
	// 04:59 UTC 仍是纽约的闰日；05:00 UTC 才进入 3 月。
	now := time.Date(2024, 3, 1, 4, 59, 0, 0, time.UTC)
	p := openCheckin(t, t.TempDir(), "America/New_York", func() time.Time { return now })
	scope := privateScope("site", "user:internal-person")
	checkReply(t, p, scope, "checkin", "", "2024-02-29", "签到成功")
	checkReply(t, p, scope, "stamps", "", "2024-02", "已签到 1/29 天", "\n            01 ", "29*\n")
	now = now.Add(time.Minute)
	checkReply(t, p, scope, "checkin", "", "2024-03-01", "连续 2 天")
	checkReply(t, p, scope, "stamps", "", "2024-03", "已签到 1/31 天", "01*")
	checkReply(t, p, scope, "stamps", "2023-02", "已签到 0/28 天", "28\n")
	for _, invalid := range []string{"2024-2", "2024-13", "2024-02 01", "0000-01"} {
		checkReply(t, p, scope, "stamps", invalid, "用法", "YYYY-MM")
	}
}

func TestBoardAddsUpRooms(t *testing.T) {
	now := time.Date(2024, 4, 1, 8, 0, 0, 0, time.UTC)
	p := openCheckin(t, t.TempDir(), "UTC", func() time.Time { return now })
	open := func() plugin.Page {
		t.Helper()
		page, err := p.Pages[0].Open(t.Context(), plugin.PageParams{Lang: "zh"})
		if err != nil || len(page.Sections) != 2 {
			t.Fatalf("%+v %v", page, err)
		}
		return page
	}
	if page := open(); page.Sections[1].Text == "" || page.Sections[0].Stats[0].Value != "0" {
		t.Errorf("没有人签到时应说明：%+v", page)
	}
	andrew := plugin.Scope{SiteID: "one", Owner: "room-a", Speaker: "user:andrew-id", Room: true, UserName: "安德鲁"}
	bob := plugin.Scope{SiteID: "one", Owner: "room-a", Speaker: "user:bob-id", Room: true, UserName: "鲍勃"}
	checkReply(t, p, andrew, "checkin", "", "签到成功")
	checkReply(t, p, bob, "checkin", "", "签到成功")
	now = now.AddDate(0, 0, 1)
	checkReply(t, p, bob, "checkin", "", "连续 2 天")
	bob.Owner = "room-b"
	checkReply(t, p, bob, "checkin", "", "签到成功")
	checkReply(t, p, privateScope("one", "user:quiet-id"), "checkin", "", "签到成功")

	page := open()
	if s := page.Sections[0].Stats; s[0].Value != "2" || s[1].Value != "3" || s[2].Value != "5" {
		t.Errorf("人数和积分不对：%+v", s)
	}
	items := page.Sections[1].Items
	if len(items) != 2 || items[0].Title != "鲍勃" || items[0].Tag.Text != "3 分" || items[0].Text != "连续 2 天" || items[1].Text != "连续 1 天" {
		t.Errorf("私聊里签到的人没有名字，不列出：%+v", items)
	}
}
