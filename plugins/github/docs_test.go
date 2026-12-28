package main

import (
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
)

func library(t *testing.T) *bench {
	b := setup(t)
	b.hub.files = map[string]string{
		"README.md":            "# App\n\n一个客户端。\n\n## 安装\n\n从发布页下载。\n",
		"docs/usage.md":        "# 使用\n\n## 导入订阅\n\n打开“配置”，点右上角的加号，粘贴链接。\n\n```sh\n# 这不是标题\n```\n\n## 分流 & 规则\n\n选“规则”模式。\n",
		"docs/agents/skill.md": "导入订阅 agents",
		"CHANGELOG.md":         "导入订阅 changelog",
		"main.go":              "导入订阅 code",
	}
	b.hub.wiki = map[string]string{
		"Home":     "看 [[常见问题|FAQ]]、[排错](https://github.com/o/app/wiki/Trouble-Shooting#x) 和 [别处](https://example.com/wiki/Evil)",
		"FAQ":      "## 耗电\n\n关掉“始终开启”。",
		"Lonely":   "没有链接指着这里",
		"_Sidebar": "",
	}
	b.hub.releases = []gh.Release{
		{Tag: "v2.1-beta", Prerelease: true, Published: b.now, URL: "https://github.com/o/app/releases/tag/v2.1-beta"},
		{Tag: "v2.0", Published: b.now, URL: "https://github.com/o/app/releases/tag/v2.0", Body: "## 新增\n- 支持小组件"},
	}
	return b
}

func TestDocs(t *testing.T) {
	b := library(t)
	var asked []string
	reply := ""
	b.group.model = func(p plugin.HostGenerateParams) string {
		asked = append(asked, p.Prompt)
		if len(asked)%2 == 1 {
			return "订阅 导入 subscription import"
		}
		return reply
	}
	ask := func(text string) string {
		t.Helper()
		b.now = b.now.Add(time.Minute)
		return b.command(said(50, "张三三", "/docs "+text))
	}

	reply = "打开“配置”点加号，粘贴链接 [1]。看 https://evil.example/a <@telegram:1>"
	got := ask("怎么导入订阅")
	if !strings.Contains(got, "点加号，粘贴链接 [1]") || !strings.Contains(got, "https://github.com/o/app/blob/dev/docs/usage.md#导入订阅") || strings.Contains(got, "evil") || strings.Contains(got, "<@") {
		t.Fatal(got)
	}
	if p := asked[1]; strings.Contains(p, "agents") || strings.Contains(p, "changelog") || strings.Contains(p, " code") || !strings.Contains(p, "# 这不是标题") {
		t.Error(p)
	}

	// 没有依据的回答不用，列出最接近的几处。
	for _, reply = range []string{"NONE", "我觉得应该是点加号", "点加号 [77]"} {
		if got = ask("怎么导入订阅"); !strings.HasPrefix(got, "文档里没有写") || !strings.Contains(got, "usage.md") {
			t.Errorf("%q：%s", reply, got)
		}
	}
	// 只留有依据的话。
	reply = "步骤如下：\n- 打开“配置”。点加号 [1]。然后重启手机。\n- 找客服要激活码\n- 乱标的 [66]\nMISSING: 能不能批量导入"
	if got = ask("怎么导入订阅"); !strings.HasPrefix(got, "步骤如下：\n- 打开“配置”。点加号 [1]。\n文档里没有写：能不能批量导入\n\n出处：") {
		t.Error(got)
	}
	reply = "NONE"
	if got = ask("最新版本是多少"); !strings.Contains(got, "releases/tag/v2.0") {
		t.Error(got)
	}

	// 没有命中时，最新版本仍然可以回答。
	reply = "最新是 v2.0 [1]"
	if got = ask("zzz"); !strings.Contains(asked[len(asked)-1], "最新的正式版本是 v2.0") {
		t.Error(got, asked[len(asked)-1])
	}

	// 群里直接问时由模型调用工具。
	who := plugin.Scope{SiteID: "s", Room: true, RoomID: room.RoomID}
	out, err := b.Tool(t.Context(), who, "github_docs", map[string]any{"query": "耗电 battery"})
	if err != nil || !strings.Contains(out.Text, "始终开启") || !strings.Contains(out.Text, "https://github.com/o/app/wiki/FAQ#耗电") {
		t.Errorf("%v %v", out, err)
	}
	if out, err = b.Tool(t.Context(), who, "github_docs", map[string]any{"query": "指着"}); err != nil || strings.Contains(out.Text, "Lonely") {
		t.Errorf("%v %v", out, err)
	}
	who.RoomID = "telegram:-1002"
	if _, err = b.Tool(t.Context(), who, "github_docs", map[string]any{"query": "耗电"}); err == nil {
		t.Error("没有选仓库的群不能查")
	}

	// 更新时没有变过的文件不再下载，先用旧的回答。
	n := b.hub.blobs
	if n != 2 {
		t.Errorf("下载了 %d 次", n)
	}
	b.hub.files["README.md"] += "\n## 卸载\n\n长按删除。\n"
	b.now = b.now.Add(2 * time.Hour)
	reply = "长按删除 [1]"
	ask("怎么卸载")
	if ask("怎么卸载"); b.hub.blobs != n+1 || !strings.Contains(asked[len(asked)-1], "README.md#卸载") {
		t.Errorf("%d %s", b.hub.blobs, asked[len(asked)-1])
	}
	if page := b.page("/docs"); !strings.Contains(page, "2 篇文档，2 页 Wiki，2 个版本") {
		t.Error(page)
	}

	b.act("answers", map[string]any{"repo": "o/app", "on": false}, nil)
	if got = ask("怎么卸载"); got != "管理员没有打开文档问答。" {
		t.Error(got)
	}
}

func TestDocsWithoutModel(t *testing.T) {
	b := library(t)
	if got := b.command(said(50, "张三三", "/docs 导入订阅")); !strings.Contains(got, "没有能用的模型") || !strings.Contains(got, "usage.md#导入订阅") || strings.Contains(got, "最新版本") {
		t.Error(got)
	}
	b.hub.files, b.hub.wiki = nil, nil
	b.hub.releases = []gh.Release{{Tag: "v2.0", Published: b.now, URL: "https://github.com/o/app/releases/tag/v2.0"}}
	b.act("reread", map[string]any{"repo": "o/app"}, nil)
	if got := b.command(said(50, "张三三", "/docs 最新版本")); !strings.Contains(got, "releases/tag/v2.0") {
		t.Error(got)
	}
}

func TestPrivateDocsRequireGrantForEachBinding(t *testing.T) {
	b := library(t)
	b.hub.private = true
	other := plugin.RoomRef{SiteID: "other", RoomID: room.RoomID}
	b.act("rules", nil, map[string]any{"room:" + issue.Key(other): []any{"o/app"}})
	if err := b.desk.Change(t.Context(), func(s *issue.Settings) error {
		s.Answers = map[string]bool{"o/app": true} // 旧版本整仓开启，不等于同意公开私有内容
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ask := said(50, "张三三", "/docs 导入订阅")
	if got := b.command(ask); got != "管理员没有打开文档问答。" || b.hub.downloads() != 0 || len(b.group.prompts) != 0 {
		t.Fatalf("旧设置越权：%s；下载 %d 次；模型调用 %d 次", got, b.hub.downloads(), len(b.group.prompts))
	}
	b.act("private_docs", map[string]any{"repo": "o/app", "room": issue.Key(room), "on": true}, nil)
	if got := b.command(ask); !strings.Contains(got, "usage.md") || strings.Contains(got, "Wiki") {
		t.Fatal(got)
	}
	for _, r := range []plugin.RoomRef{other, {SiteID: room.SiteID, RoomID: "telegram:-1002"}} {
		scope := plugin.Scope{SiteID: r.SiteID, Room: true, RoomID: r.RoomID}
		if out, err := b.Tool(t.Context(), scope, "github_docs", map[string]any{"query": "导入订阅"}); err == nil || out.Text != "" {
			t.Errorf("%s 读到另一群的私有文档：%v %v", issue.Key(r), out, err)
		}
	}

	// 解除绑定后再绑回来，旧授权也不能继续用。
	b.act("rules", nil, map[string]any{"room:" + issue.Key(room): []any{}})
	b.act("rules", nil, map[string]any{"room:" + issue.Key(room): []any{"o/app"}})
	n := len(b.group.prompts)
	if got := b.command(ask); got != "管理员没有打开文档问答。" || len(b.group.prompts) != n {
		t.Errorf("重新绑定后还是用了旧授权：%s", got)
	}
}

func TestPublicDocsToggleDoesNotAuthorizePrivate(t *testing.T) {
	b := library(t)
	ask := said(50, "张三三", "/docs 导入订阅")
	b.act("answers", map[string]any{"repo": "o/app", "on": false}, nil)
	if got := b.command(ask); got != "管理员没有打开文档问答。" || len(b.group.prompts) != 0 {
		t.Fatalf("关掉以后仍用了模型：%s", got)
	}
	b.act("answers", map[string]any{"repo": "o/app", "on": true}, nil)
	if got := b.command(ask); !strings.Contains(got, "usage.md") {
		t.Fatal(got)
	}
	b.hub.private = true
	n := len(b.group.prompts)
	if got := b.command(ask); got != "管理员没有打开文档问答。" || len(b.group.prompts) != n {
		t.Errorf("公开时重新开启不该让私有文档可查：%s", got)
	}
}

type docsTransport func(*http.Request) (*http.Response, error)

func (f docsTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDocsDoNotUseModelBeforeAuthorizing(t *testing.T) {
	b := library(t)
	var calls atomic.Int64
	b.desk.GitHub.HTTP.Transport = docsTransport(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return nil, errors.New("GitHub 离线")
	})
	if page := b.page("/docs"); !strings.Contains(page, "o/app") || !strings.Contains(page, "private_docs") || calls.Load() != 0 {
		t.Fatalf("页面离线打不开或检查了网络：%s；%d 次请求", page, calls.Load())
	}
	for _, scope := range []plugin.Scope{
		{SiteID: room.SiteID, RoomID: room.RoomID},
		{SiteID: room.SiteID, Room: true, RoomID: "telegram:-1002"},
		{SiteID: room.SiteID, Room: true, RoomID: room.RoomID},
	} {
		if out, err := b.Command(t.Context(), scope, "docs", "导入订阅"); err != nil || strings.Contains(out.Text, "usage.md") || len(b.group.prompts) != 0 {
			t.Errorf("未验证仓库却用了模型或文档：%v %v；%d 次模型调用", out, err, len(b.group.prompts))
		}
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("私聊和未绑定群不应检查 GitHub：%d 次请求", n)
	}
}

func TestDocsUseMetadataWithoutIssueEndpoints(t *testing.T) {
	b := library(t)
	b.desk.GitHub.HTTP.Transport = docsTransport(func(r *http.Request) (*http.Response, error) {
		for _, endpoint := range []string{"/contents/.github/ISSUE_TEMPLATE", "/issues", "/labels"} {
			if strings.Contains(r.URL.Path, endpoint) {
				t.Errorf("读文档时调用了 Issue 接口：%s", r.URL.Path)
				return nil, errors.New("令牌只能读文档")
			}
		}
		return http.DefaultTransport.RoundTrip(r)
	})
	if got := b.command(said(50, "张三三", "/docs 导入订阅")); !strings.Contains(got, "usage.md") {
		t.Fatal(got)
	}
}

func TestDocsCheckVisibilityBetweenModelCalls(t *testing.T) {
	b := library(t)
	b.group.model = func(plugin.HostGenerateParams) string {
		b.hub.private = true
		return "导入订阅"
	}
	if got := b.command(said(50, "张三三", "/docs 导入订阅")); got != "管理员没有打开文档问答。" || len(b.group.prompts) != 1 {
		t.Errorf("关键词生成后权限已变：%s；%d 次模型调用", got, len(b.group.prompts))
	}
}

func TestDocsRevokeStopsRefresh(t *testing.T) {
	b := library(t)
	b.hub.private = true
	grant := func(on bool) {
		b.act("private_docs", map[string]any{"repo": "o/app", "room": issue.Key(room), "on": on}, nil)
	}
	grant(true)
	ask := said(50, "张三三", "/docs 导入订阅")
	if got := b.command(ask); !strings.Contains(got, "usage.md") {
		t.Fatal(got)
	}
	b.hub.files["README.md"] += "\n\n新文档内容"
	entered, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer close(release)
	b.desk.GitHub.HTTP.Transport = docsTransport(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "/git/blobs/") {
			close(entered)
			select {
			case <-r.Context().Done():
				close(canceled)
				return nil, r.Context().Err()
			case <-release:
			}
		}
		return http.DefaultTransport.RoundTrip(r)
	})
	if err := b.docs.Read(t.Context(), "o/app"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("没有开始重新下载文档")
	}
	// 直接调用 Act，不等后台任务，验证撤权动作本身会取消读请求。
	if _, err := b.Act(t.Context(), plugin.UIRequest{UI: "github", Lang: "zh", Viewer: plugin.Viewer{Audience: plugin.ForAdmin},
		Action: "private_docs", Args: map[string]any{"repo": "o/app", "room": issue.Key(room), "on": false}}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("撤销授权没有取消下载")
	}
	b.docs.Wait()
	if v, reading, err := b.docs.Status(t.Context(), "o/app"); v != nil || reading || err != nil {
		t.Errorf("撤权后仍有缓存或后台任务：%v %v %v", v, reading, err)
	}
	n := len(b.group.prompts)
	if got := b.command(ask); got != "管理员没有打开文档问答。" || len(b.group.prompts) != n {
		t.Errorf("撤权后仍然用了文档或模型：%s", got)
	}
	b.desk.GitHub.HTTP.Transport = nil
	grant(true)
	scope := plugin.Scope{SiteID: room.SiteID, Room: true, RoomID: room.RoomID}
	out, err := b.Tool(t.Context(), scope, "github_docs", map[string]any{"query": "新文档内容"})
	if err != nil || !strings.Contains(out.Text, "新文档内容") {
		t.Errorf("重新授权后仍使用撤权前的缓存：%v %v", out, err)
	}
}

func TestDocsUnbindStopsInFlightAnswer(t *testing.T) {
	b := library(t)
	b.hub.private = true
	b.act("private_docs", map[string]any{"repo": "o/app", "room": issue.Key(room), "on": true}, nil)
	entered, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	b.group.model = func(p plugin.HostGenerateParams) string {
		if !strings.HasPrefix(p.Prompt, "资料：") {
			return "导入订阅"
		}
		close(entered)
		<-release
		return "私有文档内容 [1]"
	}
	type result struct {
		out plugin.Result
		err error
	}
	done := make(chan result, 1)
	go func() {
		scope := plugin.Scope{SiteID: room.SiteID, Room: true, RoomID: room.RoomID}
		out, err := b.Command(t.Context(), scope, "docs", "导入订阅")
		done <- result{out, err}
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("没有开始用文档回答")
	}
	b.act("rules", nil, map[string]any{"room:" + issue.Key(room): []any{}})
	select {
	case res := <-done:
		if res.err != nil || res.out.Text != "管理员没有打开文档问答。" {
			t.Errorf("解除绑定后还返回了私有答案：%v %v", res.out, res.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("解除绑定没有取消等待中的模型回答")
	}
}
