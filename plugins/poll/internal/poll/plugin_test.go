package poll

import (
	"strings"
	"sync"
	"testing"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

func startPollPlugin(t *testing.T, dir string) *plugin.Plugin {
	t.Helper()
	p := newPlugin()
	if err := p.Init(t.Context(), nil, plugin.InitializeParams{DataDir: dir}); err != nil {
		t.Fatal(err)
	}
	return p
}

func pollCommand(t *testing.T, p *plugin.Plugin, name string) plugin.Command {
	t.Helper()
	for _, command := range p.Commands {
		if command.Name == name {
			return command
		}
	}
	t.Fatalf("找不到命令 %s", name)
	return plugin.Command{}
}

func checkPoll(t *testing.T, p *plugin.Plugin, scope plugin.Scope, command, args string, want ...string) string {
	t.Helper()
	got, err := pollCommand(t, p, command).Run(t.Context(), args, scope)
	if err != nil {
		t.Fatalf("%s %q 执行失败：%v", command, args, err)
	}
	for _, fragment := range want {
		if !strings.Contains(got.Text, fragment) {
			t.Errorf("%s %q 应包含 %q，得到 %q", command, args, fragment, got.Text)
		}
	}
	if strings.Contains(got.Text, scope.Speaker) {
		t.Errorf("%s 公开了用户标识：%q", command, got.Text)
	}
	return got.Text
}

func TestPollIsolatedAndSealedAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	p := startPollPlugin(t, dir)
	creator := plugin.Scope{Room: true, SiteID: "站甲", Owner: "room:room-a-private", Speaker: "user:creator-private"}
	voter := creator
	voter.Speaker = "user:voter-private"
	otherRoom := creator
	otherRoom.Owner = "room:room-b-private"
	otherSite := creator
	otherSite.SiteID = "站乙"

	checkPoll(t, p, creator, "poll", "团建 去山区 看展", "投票已发起")
	checkPoll(t, p, voter, "poll", "换一个 购物 骑车", "已有进行中的投票")
	checkPoll(t, p, otherSite, "poll", "", "没有进行中")
	checkPoll(t, p, otherRoom, "poll", "吃什么 火锅 面条", "投票已发起")
	checkPoll(t, p, voter, "vote", "3", "1 到 2")
	checkPoll(t, p, voter, "vote", "2", "已记录")
	checkPoll(t, p, creator, "vote", "1", "已记录")
	checkPoll(t, p, voter, "endpoll", "", "只有发起人或站点管理员")
	checkPoll(t, p, voter, "cancelpoll", "", "只有发起人或站点管理员")

	p = startPollPlugin(t, dir)
	checkPoll(t, p, voter, "vote", "1", "已经投过")
	checkPoll(t, p, otherRoom, "poll", "", "吃什么", "共 0 票")
	checkPoll(t, p, creator, "endpoll", "", "去山区：1 票", "看展：1 票", "共 2 票")
	checkPoll(t, p, creator, "endpoll", "", "没有进行中")
	checkPoll(t, p, voter, "vote", "1", "没有进行中")

	p = startPollPlugin(t, dir)
	checkPoll(t, p, voter, "poll", "", "没有进行中", "最近一次投票", "团建", "共 2 票")
	checkPoll(t, p, voter, "poll", "下周见面 | 去 公园 | 喝 咖啡", "下周见面", "去 公园", "喝 咖啡", "共 0 票")
	checkPoll(t, p, creator, "poll", "", "下周见面", "最近一次投票", "团建")
	checkPoll(t, p, creator, "cancelpoll", "", "只有发起人或站点管理员")
	creator.Admin = true
	checkPoll(t, p, creator, "cancelpoll", "", "下周见面", "已取消")
	if got := checkPoll(t, p, voter, "poll", "", "没有进行中", "已取消"); strings.Contains(got, "团建") {
		t.Fatalf("不应保留超过一场结果：%q", got)
	}
}

func TestPollInvalidRequestsDoNotStartOrVote(t *testing.T) {
	p := startPollPlugin(t, t.TempDir())
	room := plugin.Scope{Room: true, SiteID: "站甲", Owner: "room:room-a-private", Speaker: "user:creator-private"}
	other := room
	other.Room = false
	anonymous := room
	anonymous.Speaker = ""
	for _, tc := range []struct {
		scope plugin.Scope
		name  string
		args  string
		want  string
	}{
		{other, "poll", "周末 爬山 休息", "只能在聊天室"},
		{anonymous, "poll", "周末 爬山 休息", "无法确认你的身份"},
		{room, "poll", "周末 爬山", "用法"},
		{room, "poll", "周末 爬山 爬山", "选项不能重复"},
		{room, "poll", "周末|爬山||休息", "每项须为"},
		{room, "poll", "周末 1 2 3 4 5 6 7 8 9 10 11", "最多设置"},
		{room, "poll", strings.Repeat("长", 121) + " 甲 乙", "120 字"},
		{room, "vote", "-1", "用法"},
	} {
		if got, err := pollCommand(t, p, tc.name).Run(t.Context(), tc.args, tc.scope); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s %q 应失败并说明 %q，得到 %q %v", tc.name, tc.args, tc.want, got.Text, err)
		}
	}
	checkPoll(t, p, room, "poll", "", "没有进行中")
	checkPoll(t, p, room, "poll", "周末 爬山 休息", "共 0 票")
	tool := p.Tools[0]
	if got, err := tool.Run(t.Context(), []byte(`{"vote":1}`), room); err != nil || !strings.Contains(got.Text, "共 0 票") {
		t.Fatalf("模型只能查看投票：%q %v", got.Text, err)
	}
	if got, err := tool.Run(t.Context(), nil, other); err == nil || got.Text != "" {
		t.Fatalf("不能在群外查询：%q %v", got.Text, err)
	}
	checkPoll(t, p, room, "endpoll", "", "共 0 票")
}

func TestConcurrentPollVotesCountOnce(t *testing.T) {
	p := startPollPlugin(t, t.TempDir())
	room := plugin.Scope{Room: true, SiteID: "站甲", Owner: "room:room-a-private", Speaker: "user:creator-private"}
	checkPoll(t, p, room, "poll", "周末 爬山 休息", "投票已发起")
	vote := pollCommand(t, p, "vote").Run
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			if _, err := vote(t.Context(), "1", room); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	checkPoll(t, p, room, "poll", "", "爬山：1 票", "休息：0 票", "共 1 票")
}
