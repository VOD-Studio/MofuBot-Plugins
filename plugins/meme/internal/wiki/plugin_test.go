package wiki

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
)

func TestAsked(t *testing.T) {
	for text, want := range map[string]string{
		"绝绝子是什么梗":            "绝绝子",
		"@Mofu 请问“尊嘟假嘟”是啥梗？": "尊嘟假嘟",
		"刚才他说的 xyzz 是什么梗":    "xyzz",
		"泰裤辣这个是哪来的梗":         "泰裤辣",
		"你知道yyds是什么梗吗":       "yyds",
		"有人知道尊嘟假嘟是什么梗吗":      "尊嘟假嘟",
		"我想问一下鸡你太美是啥梗":       "鸡你太美",
		"所以city不city是什么梗":    "city不city",
		"大家知道那个依托答辩是什么梗吗":    "依托答辩",
		"你知道的太多了是什么梗":        "你知道的太多了",
		"尊嘟假嘟什么梗":            "尊嘟假嘟",
		"什么是“尊嘟假嘟”这个梗":       "尊嘟假嘟",
		"什么叫绝绝子的梗":           "绝绝子",
		"什么是虎尾兰":             "",
		"最近有什么梗":             "",
		"你们在玩什么梗":            "",
		"那个是什么梗":             "",
		"这是什么梗":              "",
		"这句代码是什么意思":          "",
		"今天吃什么":              "",
	} {
		if got := asked(text); got != want {
			t.Errorf("%s：得到 %q，应为 %q", text, got, want)
		}
	}
}

func TestMeant(t *testing.T) {
	for text, want := range map[string]string{
		"依托答辩是什么意思":         "依托答辩",
		"@Mofu “那咋了”是啥意思啊？": "那咋了",
		"请问活人感什么意思":         "活人感",
		"这句代码是什么意思":         "",
		"你刚才说的是什么意思":        "",
		"你不理我是什么意思":         "",
		"他昨天突然走了，是什么意思":     "",
		"依托答辩是什么意思，还有别的吗":   "",
		"今天吃什么":             "",
	} {
		if got := meant(text); got != want {
			t.Errorf("%s：得到 %q，应为 %q", text, got, want)
		}
	}
}

// 梗 Wiki 没有收录或连不上时，用模型知道的回答，并说明来历。
func TestAnswerWithoutAnEntry(t *testing.T) {
	down := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if down {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"items":[{"slug":"other","title":"急急国王","summary":"说明"}]}`))
	}))
	t.Cleanup(server.Close)
	reply, prompt := "叫对方冷静一点", ""
	b := &memes{wiki: newWiki(server.URL), think: func(_ context.Context, p plugin.HostGenerateParams) (string, error) {
		prompt = p.Prompt
		return reply, nil
	}}
	got, err := b.answer(t.Context(), "没听过一号", plugin.Scope{})
	if err != nil || !strings.HasPrefix(got.Text, "没听过一号\n叫对方冷静一点\n") || !strings.Contains(got.Text, "没有收录") || !strings.Contains(prompt, "急急国王：说明") {
		t.Errorf("没有收录时应自己回答：%q %q %v", got.Text, prompt, err)
	}
	reply = "不知道"
	if got, _ := b.answer(t.Context(), "没听过一号", plugin.Scope{}); !strings.Contains(got.Text, "你是不是想查「急急国王」") {
		t.Errorf("也不知道时应给出相近的：%q", got.Text)
	}
	reply, down = "大概是这样", true
	if got, err := b.answer(t.Context(), "没听过二号", plugin.Scope{}); err != nil || !strings.Contains(got.Text, "现在查不了") {
		t.Errorf("连不上时也应回答：%q %v", got.Text, err)
	}
}

func TestRecent(t *testing.T) {
	asked := make(chan string, 10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- r.URL.Query().Get("q")
		_, _ = w.Write([]byte(`{"items":[{"slug":"a","title":"电子中药（养生）","summary":"听着舒服的歌"},{"slug":"b","title":"猫税","summary":"太短"},{"slug":"c","title":"不看的梗","tags":["低俗"]}]}`))
	}))
	t.Cleanup(server.Close)
	b := &memes{wiki: newWiki(server.URL), fresh: true, skip: []string{"低俗"}}
	b.recent.load(b.wiki, 0)
	b.recent.refresh(b.wiki, 0)
	if got, err := b.context(t.Context(), plugin.Scope{Text: "这首歌真是我的 电子 中药！交猫税了，不看的梗"}); err != nil || !strings.Contains(got, "听着舒服的歌") || strings.Contains(got, "太短") || strings.Contains(got, "不看的梗：") {
		t.Errorf("应认出新梗：%q %v", got, err)
	}
	if got, _ := b.context(t.Context(), plugin.Scope{Text: "今天天气不错"}); got != "" {
		t.Errorf("没有用到时不应多说：%q", got)
	}
	if len(asked) != 1 || <-asked != "" {
		t.Error("应只取一次，并且不发送聊天内容")
	}
}

func TestLookup(t *testing.T) {
	reads, busy := 0, false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if busy {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		reads++
		switch {
		case r.URL.Path == "/api/v1/public/memes/xyzz":
			_, _ = w.Write([]byte(`{"item":{"slug":"xyzz","title":"永远的神","aliases":["xyzz"],"content_html":"<h2>来源</h2><p>电竞圈 &amp; 直播</p><script>坏</script>"}}`))
		case r.URL.Query().Get("q") == "xyzz":
			_, _ = w.Write([]byte(`{"items":[{"slug":"other","title":"提到 xyzz 的"},{"slug":"xyzz","title":"永远的神","aliases":["XYZZ"]},{"slug":"bad","title":"不看的","tags":["低俗"]}]}`))
		case r.URL.Query().Get("q") == "提到":
			_, _ = w.Write([]byte(`{"items":[{"slug":"other","title":"提到 xyzz 的","summary":"说明"},{"slug":"bad","title":"不看的","tags":["低俗"]}]}`))
		default:
			_, _ = w.Write([]byte(`{"items":[]}`))
		}
	}))
	t.Cleanup(server.Close)
	b := &memes{wiki: newWiki(server.URL)}
	if err := b.init(t.Context(), nil, plugin.InitializeParams{Config: map[string]any{"ahead": true, "skip": "政治，低俗"}}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		got, err := b.context(t.Context(), plugin.Scope{Text: "xyzz是什么梗"})
		if err != nil || !strings.Contains(got, "来源\n电竞圈 & 直播") || strings.Contains(got, "坏") || !strings.Contains(got, "https://cnmeme.wiki/entry/xyzz") {
			t.Fatalf("应按别名找到词条：%q %v", got, err)
		}
	}
	if reads != 2 {
		t.Errorf("同一个词应使用缓存，请求了 %d 次", reads)
	}
	if got, _ := b.answer(t.Context(), "提到", plugin.Scope{}); !strings.Contains(got.Text, "你是不是想查「提到 xyzz 的」") || strings.Contains(got.Text, "不看的") {
		t.Errorf("没有同名词条时应列出相近的，并跳过不看的标签：%q", got.Text)
	}
	if got, _ := b.explain(t.Context(), "没有的"); !strings.Contains(got, "没有收录") {
		t.Errorf("查不到时应说明：%q", got)
	}
	if got, err := b.answer(t.Context(), "你只是怕了", plugin.Scope{}); err != nil || !strings.HasPrefix(got.Text, "你只是怕了\n") || strings.Contains(got.Text, "http") {
		t.Errorf("内置的梗不用联网：%q %v", got.Text, err)
	}
	if got, _ := b.context(t.Context(), plugin.Scope{Text: "包的是什么梗"}); !strings.Contains(got, "肯定的") {
		t.Errorf("整句才算的梗问起来也应说明：%q", got)
	}
	before := reads
	if got, err := b.context(t.Context(), plugin.Scope{Text: "真香是什么梗"}); got != "" || err != nil || reads != before {
		t.Errorf("内置的梗不用先查：%q %v", got, err)
	}
	busy = true
	for _, word := range []string{"甲", "乙"} {
		if _, err := b.explain(t.Context(), word); err != errBusy {
			t.Errorf("要求放慢时应停一会儿：%v", err)
		}
	}
}

func TestWikiErrorsAreReadable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }))
	b := &memes{wiki: newWiki(server.URL)}
	if _, err := b.answer(t.Context(), "没听过的", plugin.Scope{}); err != errDown {
		t.Errorf("服务出错时应说连不上：%v", err)
	}
	server.Close()
	if _, err := b.answer(t.Context(), "也没听过", plugin.Scope{}); err != errDown {
		t.Errorf("连不上时不应带出地址：%v", err)
	}
}

// 改了梗库却没有升版本，装过的人会一直用旧的。
func TestLibraryChangesNeedANewVersion(t *testing.T) {
	const (
		version = "1.6.1"
		library = "e918b05197a865b8fd0968446a82522c695c0d09fd65589ed5d6f8618319c722"
	)
	raw, err := os.ReadFile("../../plugin.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest plugin.Manifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	if raw, err = os.ReadFile("../library/library.txt"); err != nil {
		t.Fatal(err)
	}
	if sum := fmt.Sprintf("%x", sha256.Sum256(raw)); sum != library || manifest.Version != version {
		t.Fatalf("梗库或版本变了：先给 plugin.json 升版本，再把这里改成 %s 和 %s", manifest.Version, sum)
	}
}
