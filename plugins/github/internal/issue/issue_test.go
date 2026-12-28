package issue

import (
	"testing"
	"time"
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
	if got := Calm(in); got != want {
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
