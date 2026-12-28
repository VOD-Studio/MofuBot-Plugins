package issue

import (
	"strings"
	"testing"
	"time"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/form"
)

func TestPeriod(t *testing.T) {
	zone := time.FixedZone("", 8*3600)
	now := time.Date(2026, 12, 28, 0, 20, 0, 0, zone)
	at := func(day, h, m, s int) time.Time { return time.Date(2026, 12, day, h, m, s, 0, zone) }
	for text, want := range map[string][2]time.Time{
		"30m":         {now.Add(-30 * time.Minute), now},
		"2 小时":        {now.Add(-2 * time.Hour), now},
		"99h":         {now.Add(-24 * time.Hour), now},
		"0:05":        {at(28, 0, 5, 0), now},
		"23:50-00:10": {at(27, 23, 50, 0), at(28, 0, 10, 59)},
		"14:00-14:30": {at(27, 14, 0, 0), at(27, 14, 30, 59)},
		"14：00":       {at(27, 14, 0, 0), now},
	} {
		from, to, ok := period(text, now)
		if !ok || !from.Equal(want[0]) || !to.Equal(want[1]) {
			t.Errorf("%q：%v 到 %v（%v）", text, from, to, ok)
		}
	}
	for _, text := range []string{"", "闪退", "25:00", "12:61-13:00", "0m", "v2.0", "30m 闪退"} {
		if _, _, ok := period(text, now); ok {
			t.Errorf("%q 不是时间", text)
		}
	}
}

func TestCalm(t *testing.T) {
	in := "@State 和 a@b.c，`@x`\n```\n@Entry\n```\n(@me) @a"
	want := "@<!-- -->State 和 a@b.c，`@x`\n```\n@Entry\n```\n(@<!-- -->me) @<!-- -->a"
	if got := calm(in); got != want {
		t.Errorf("%q", got)
	}
}

func TestSimilarTitles(t *testing.T) {
	score := func(a, b string) float64 { return dice(pairs(a), pairs(b)) }
	if s := score("[vpn] 切换网络后断开连接", "[core] 切换到其他网络后会断开连接"); s < 0.4 {
		t.Error("说的是同一件事", s)
	}
	if s := score("[vpn] 切换网络后断开连接", "[ui] 深色模式看不清"); s >= 0.4 {
		t.Error("不是一件事", s)
	}
	if got := anchors("fix(ui): Crash on HarmonyOS 6 后台"); len(got) != 2 || got[0] != "HarmonyOS" {
		t.Error(got)
	}
}

func TestReadsModelAnswer(t *testing.T) {
	for _, bad := range []string{"", "不行", "{", `{"title":}`} {
		if _, err := parse(bad); err == nil {
			t.Errorf("接受了 %q", bad)
		}
	}
	v, err := parse("```json\n{\"title\":\"x\",\"fields\":{\"a\":null,\"b\":[\"1\",2]}}\n```")
	if err != nil || v.Title != "x" || plainText(v.Fields["b"]) != "1, 2" {
		t.Error(v, err)
	}
}

// 和问题无关的消息带的日志，不能留在草稿里，也不能写进正文。
func TestUnrelatedLogIsDropped(t *testing.T) {
	v := Draft{
		Lines: []Line{{ID: "1", Text: "闪退了"}, {ID: "2", By: 1, Text: "我这个是别的事"}, {ID: "3", Text: "日志"}},
		Files: []File{{Line: "2", By: 1, Text: "别人的日志"}, {Line: "3", Text: "闪退的日志"}},
		Form:  form.Template{Fields: []form.Field{{ID: "logs", Kind: form.Textarea}}}, Values: map[string]string{},
	}
	out := answer{Relevant: []int{1, 3}, Reporter: 1, Fields: map[string]any{"logs": "{{文件1}}{{文件2}}"}}
	files := v.Files
	v.choose(out, 0)
	v.fill(out, files)
	if len(v.Files) != 1 || v.Files[0].Line != "3" || v.Values["logs"] != "闪退的日志" || strings.Contains(v.words(), "别人的") {
		t.Errorf("%+v", v)
	}
}
