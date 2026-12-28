package main

import (
	"strings"
	"testing"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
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

func TestPrivateDocsAreOff(t *testing.T) {
	b := library(t)
	b.hub.private = true
	b.act("add", nil, map[string]any{"repo": "o/app"}) // 重新读仓库的情况
	if got := b.command(said(50, "张三三", "/docs 导入订阅")); got != "管理员没有打开文档问答。" || b.hub.blobs != 0 {
		t.Error(got)
	}
	b.act("answers", map[string]any{"repo": "o/app", "on": true}, nil)
	if got := b.command(said(50, "张三三", "/docs 导入订阅")); !strings.Contains(got, "usage.md") || strings.Contains(got, "Wiki") {
		t.Error(got)
	}
}

// 刚改成私有的仓库，读过的文档也不能再问；读到一半时关掉，读完也不能存回来。
func TestDocsStopAtOnce(t *testing.T) {
	b := library(t)
	if got := b.command(said(50, "张三三", "/docs 导入订阅")); !strings.Contains(got, "usage.md") {
		t.Fatal(got)
	}
	b.hub.private = true
	if got := b.command(said(50, "张三三", "/docs 导入订阅")); got != "管理员没有打开文档问答。" {
		t.Error(got)
	}

	b.hub.private = false
	b.hub.files["README.md"] += "改过"
	b.hub.hold = make(chan struct{})
	b.docs.Read(t.Context(), "o/app")
	for b.hub.downloads() < 3 {
		time.Sleep(time.Millisecond)
	}
	b.docs.Forget("o/app")
	close(b.hub.hold)
	b.docs.Wait()
	if v, err := b.docs.Index("o/app"); v != nil || err != nil {
		t.Errorf("关掉以后又存回来了：%v %v", v, err)
	}
}
