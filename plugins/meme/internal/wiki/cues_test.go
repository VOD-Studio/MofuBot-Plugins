package wiki

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/plugintest"
)

func TestCatchphraseIntent(t *testing.T) {
	b := memes{quick: true}
	for _, tc := range []struct{ text, reply string }{
		{"@克劳德大小姐 四川芬达", "没座！"},
		{"@克劳德大小姐 规矩立住了，下一句是什么", "路才能越走越宽"},
		{"先把规矩立住，怎么接？", "路才能越走越宽"},
		{"「天王盖地虎」下一句是啥？", "宝塔镇河妖"},
		{"<@123>奇变偶不变！", "符号看象限"},
		{"你觉得四川芬达的视频怎么样", ""},
		{"帮我搜一下四川芬达", ""},
		{"去四川芬达多少钱一瓶？", ""},
		{"@甲 四川芬达\n@甲 明天下雨吗", ""},
		{"@四川芬达 今天吃什么", ""},
		{"哪家强？", ""},
		{"/meme 四川芬达", ""},
		{"这个我真没听过，下一句是什么？", ""},
		{"真香", ""},
	} {
		got, err := b.before(t.Context(), plugin.Scope{Text: tc.text})
		if err != nil || got.Reply != tc.reply || got.Text != "" {
			t.Errorf("%s: %+v %v", tc.text, got, err)
		}
	}
	for _, text := range []string{"四川芬达是什么梗？", "四川芬达啥意思", "@Mofu 四川芬达什么意思啊"} {
		got, err := b.before(t.Context(), plugin.Scope{Text: text})
		if err != nil || !strings.Contains(got.Reply, "没错") || !strings.Contains(got.Reply, "没座") {
			t.Errorf("%s 没讲清缘由和接法：%+v %v", text, got, err)
		}
	}
	b.quick = false
	if got, err := b.before(t.Context(), plugin.Scope{Text: "天王盖地虎"}); err != nil || got.Reply != "" {
		t.Errorf("关掉后仍抢答：%+v %v", got, err)
	}
}

func TestLatestShowsMeaningWithoutHiddenEntries(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"items":[{"slug":"hidden","title":"不展示","tags":["低俗"]},{"slug":"music","title":"电子中药","summary":"听了心情放松的音乐"}]}`))
	}))
	t.Cleanup(server.Close)
	b := memes{wiki: newWiki(server.URL), skip: []string{"低俗"}}
	r, err := b.latest(t.Context(), "", plugin.Scope{})
	if err != nil || !strings.Contains(r.Text, "电子中药") || !strings.Contains(r.Text, "听了心情放松的音乐") || strings.Contains(r.Text, "不展示") {
		t.Fatalf("最近更新没有可用的摘要：%s %v", r.Text, err)
	}
}

func TestDecideOverheardRoomCue(t *testing.T) {
	sess := plugintest.Start(t, New(), plugintest.Options{
		Config: map[string]any{"quick": true, "ahead": false, "fresh": false},
	})
	roomA := plugin.Scope{SiteID: "site", Owner: "room-a", Room: true, Admin: true, Text: "记住暗号「今晚开团」接「先点奶茶」"}
	taught, err := sess.Before(t.Context(), roomA)
	if err != nil || !strings.Contains(taught.Reply, "先点奶茶") {
		t.Fatalf("teach failed: %+v %v", taught, err)
	}

	// 同群旁听命中暗号时应温和提高插话意愿并提示下句。
	advice, err := sess.Decide(t.Context(), plugin.DecideParams{
		Scope: plugin.Scope{
			SiteID:    "site",
			Owner:     "room-a",
			Room:      true,
			Scene:     plugin.SceneOverheard,
			Text:      "今晚开团！",
			CleanText: "今晚开团",
		},
	})
	if err != nil {
		t.Fatalf("decide failed: %v", err)
	}
	if advice.FrequencyFactor == nil || *advice.FrequencyFactor <= 1.0 || !strings.Contains(advice.ContextNote, "先点奶茶") {
		t.Fatalf("expected boosted advice for room cue, got %+v", advice)
	}

	// 正常提问或跨群不应命中。
	for _, sc := range []plugin.Scope{
		{SiteID: "site", Owner: "room-a", Room: true, Scene: plugin.SceneOverheard, CleanText: "今晚开团是什么梗"},
		{SiteID: "site", Owner: "room-b", Room: true, Scene: plugin.SceneOverheard, CleanText: "今晚开团"},
		{SiteID: "site", Owner: "room-a", Room: true, Scene: plugin.SceneDirect, CleanText: "今晚开团"},
	} {
		got, err := sess.Decide(t.Context(), plugin.DecideParams{Scope: sc})
		if err != nil {
			t.Fatalf("decide(%+v): %v", sc, err)
		}
		if got.FrequencyFactor != nil || got.ContextNote != "" {
			t.Fatalf("expected empty advice for %+v, got %+v", sc, got)
		}
	}
}
