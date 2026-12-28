package raffle

import (
	"strings"
	"sync"
	"testing"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

func startRafflePlugin(t *testing.T, dir string) *plugin.Plugin {
	t.Helper()
	p := newPlugin()
	if err := p.Init(t.Context(), nil, plugin.InitializeParams{DataDir: dir}); err != nil {
		t.Fatal(err)
	}
	return p
}

func raffleCommand(t *testing.T, p *plugin.Plugin, name string) plugin.Command {
	t.Helper()
	for _, command := range p.Commands {
		if command.Name == name {
			return command
		}
	}
	t.Fatalf("找不到命令 %s", name)
	return plugin.Command{}
}

func checkRaffle(t *testing.T, p *plugin.Plugin, scope plugin.Scope, command, args string, want ...string) string {
	t.Helper()
	got, err := raffleCommand(t, p, command).Run(t.Context(), args, scope)
	if err != nil {
		t.Fatalf("%s %q 执行失败：%v", command, args, err)
	}
	for _, fragment := range want {
		if !strings.Contains(got.Text, fragment) {
			t.Errorf("%s %q 应包含 %q，得到 %q", command, args, fragment, got.Text)
		}
	}
	return got.Text
}

func TestRaffleIsolatedAndSealedAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	p := startRafflePlugin(t, dir)
	creator := plugin.Scope{Room: true, SiteID: "站甲", Owner: "room:room-a-private", Speaker: "user:creator-private"}
	entrant := creator
	entrant.Speaker = "user:entrant-private"
	entrant.UserName = "小满"
	otherRoom := creator
	otherRoom.Owner = "room:room-b-private"
	otherSite := creator
	otherSite.SiteID = "站乙"

	checkRaffle(t, p, creator, "raffle", "新年礼物", "抽奖已发起")
	checkRaffle(t, p, entrant, "raffle", "试图覆盖", "已有进行中的抽奖")
	checkRaffle(t, p, otherSite, "raffle", "", "没有进行中")
	checkRaffle(t, p, otherRoom, "raffle", "别群礼物", "抽奖已发起")
	checkRaffle(t, p, creator, "pickwinner", "", "还没有人参加", "/cancelraffle")
	checkRaffle(t, p, entrant, "join", "", "参加成功", "#1")
	checkRaffle(t, p, entrant, "pickwinner", "", "只有发起人或站点管理员")
	checkRaffle(t, p, entrant, "cancelraffle", "", "只有发起人或站点管理员")

	p = startRafflePlugin(t, dir)
	entrant.UserName = "改名后"
	checkRaffle(t, p, entrant, "join", "", "你已参加", "#1")
	checkRaffle(t, p, otherRoom, "raffle", "", "别群礼物", "0 人参加")
	checkRaffle(t, p, creator, "pickwinner", "", "共 1 人参加", "中奖票号 #1（小满）")
	checkRaffle(t, p, entrant, "join", "", "没有进行中")

	p = startRafflePlugin(t, dir)
	checkRaffle(t, p, creator, "pickwinner", "", "没有进行中", "中奖票号 #1（小满）")
	got := checkRaffle(t, p, entrant, "raffle", "", "最近一次抽奖", "新年礼物", "中奖票号 #1（小满）")
	for _, id := range []string{creator.Speaker, entrant.Speaker, creator.Owner} {
		if strings.Contains(got, id) {
			t.Fatalf("公开了内部标识：%q", got)
		}
	}
	checkRaffle(t, p, entrant, "raffle", "新春礼物", "抽奖已发起")
	checkRaffle(t, p, entrant, "raffle", "", "新春礼物", "0 人参加", "新年礼物")
	checkRaffle(t, p, creator, "cancelraffle", "", "只有发起人或站点管理员")
	creator.Admin = true
	checkRaffle(t, p, creator, "cancelraffle", "", "新春礼物", "已取消")
	got = checkRaffle(t, p, entrant, "raffle", "", "没有进行中", "最近一次抽奖", "已取消")
	if strings.Contains(got, "新年礼物") {
		t.Fatalf("不应保留超过一场结果：%q", got)
	}
}

func TestRafflePrivateScopeAndTicketFallback(t *testing.T) {
	p := startRafflePlugin(t, t.TempDir())
	room := plugin.Scope{Room: true, SiteID: "站甲", Owner: "room:room-a-private", Speaker: "user:creator-private"}
	outside := room
	outside.Room = false
	anonymous := room
	anonymous.Speaker, anonymous.Admin = "", true
	if _, err := raffleCommand(t, p, "raffle").Run(t.Context(), "群礼物", outside); err == nil {
		t.Fatal("群外不能创建抽奖")
	}
	if _, err := raffleCommand(t, p, "raffle").Run(t.Context(), "无\n效名称", room); err == nil {
		t.Fatal("抽奖名称不得拆成多行")
	}
	checkRaffle(t, p, room, "raffle", "", "没有进行中")
	checkRaffle(t, p, room, "raffle", "群礼物", "抽奖已发起")
	if _, err := raffleCommand(t, p, "cancelraffle").Run(t.Context(), "", anonymous); err == nil {
		t.Fatal("没有发言人身份的请求即使标记了管理员也不能取消")
	}
	if _, err := raffleCommand(t, p, "join").Run(t.Context(), "给别人加入", room); err == nil {
		t.Fatal("不能代别人加入")
	}
	tool := p.Tools[0]
	if got, err := tool.Run(t.Context(), []byte(`{"join":true}`), room); err != nil || !strings.Contains(got.Text, "0 人参加") {
		t.Fatalf("模型只能查看抽奖：%q %v", got.Text, err)
	}
	if got, err := tool.Run(t.Context(), nil, outside); err == nil || got.Text != "" {
		t.Fatalf("不能在群外查询：%q %v", got.Text, err)
	}
	room.UserName = "creator-private"
	checkRaffle(t, p, room, "join", "", "票号 #1")
	got := checkRaffle(t, p, room, "pickwinner", "", "中奖票号 #1")
	if strings.Contains(got, room.UserName) {
		t.Fatalf("未提供独立显示名时只能公开票号：%q", got)
	}
}

func TestConcurrentRaffleJoinsAndDraws(t *testing.T) {
	p := startRafflePlugin(t, t.TempDir())
	creator := plugin.Scope{Room: true, SiteID: "站甲", Owner: "room:room-a-private", Speaker: "user:creator-private", UserName: "小满"}
	other := creator
	other.Speaker = "user:other-private" // 昵称相同也属于不同发言人。
	checkRaffle(t, p, creator, "raffle", "小礼物", "抽奖已发起")
	join := raffleCommand(t, p, "join").Run
	var wg sync.WaitGroup
	for range 8 {
		for _, entrant := range []plugin.Scope{creator, other} {
			wg.Go(func() {
				if _, err := join(t.Context(), "", entrant); err != nil {
					t.Error(err)
				}
			})
		}
	}
	wg.Wait()
	checkRaffle(t, p, creator, "raffle", "", "已有 2 人参加")

	draw := raffleCommand(t, p, "pickwinner").Run
	var replies [8]string
	for i := range replies {
		wg.Go(func() {
			got, err := draw(t.Context(), "", creator)
			if err != nil {
				t.Error(err)
			}
			replies[i] = got.Text
		})
	}
	wg.Wait()
	newResults := 0
	for _, reply := range replies {
		if strings.HasPrefix(reply, "抽奖结果：") {
			newResults++
		}
	}
	if newResults != 1 {
		t.Fatalf("只应开奖一次，得到 %q", replies)
	}
	last := checkRaffle(t, p, creator, "raffle", "", "没有进行中", "共 2 人参加")
	winner := "中奖票号 #1（小满）"
	if !strings.Contains(last, winner) {
		winner = "中奖票号 #2（小满）"
	}
	for _, reply := range replies {
		if !strings.Contains(reply, winner) {
			t.Fatalf("开奖结果必须与存档一致，存档 %q，回复 %q", last, reply)
		}
	}
}
