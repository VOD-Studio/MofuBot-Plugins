package rules

import (
	"strings"
	"testing"
)

var usual = Config{Level: Normal, Allow: Allowed}

func TestAds(t *testing.T) {
	for _, c := range []struct {
		name string
		m    Message
	}{
		{"兼职", Message{Text: "招聘兼职，日结 300-500，在家可做，加V：abc12345"}},
		{"没有联系方式的兼职", Message{Text: "手机兼职 日入500 无需押金 有意者私聊"}},
		{"拆字", Message{Text: "兼 职 日 结，加 薇 信 abc123456"}},
		{"夹着符号", Message{Text: "兼💰职 稳·赚 联系@money_boss888"}},
		{"全角和花体", Message{Text: "𝐄𝐚𝐫𝐧 $𝟓𝟎𝟎 𝐝𝐚𝐢𝐥𝐲, guaranteed profit, dm me"}},
		{"俄文字母冒充", Message{Text: "guаrаnteed prоfit, dоuble your BTC, inbox me now"}},
		{"出 U", Message{Text: "长期出U 收U，联系 @usdt_king01", New: true}},
		{"换汇新人", Message{Text: "USDT承兑，跑分车队招人"}},
		{"博彩", Message{Text: "百家乐 首充送88 彩金秒到账 https://bet.example"}},
		{"色情", Message{Text: "同城约 上门服务 t.me/+abcdefg", Links: []string{"https://t.me/+abcdefg"}}},
		{"新人的邀请网址", Message{Text: "免费领红包 点这里", Links: []string{"https://t.me/+AbCdEf"}, New: true}},
		{"新人转发频道", Message{Text: "快来看", Forward: true, Links: []string{"https://t.me/some_channel"}, New: true}},
		{"拆开的网址", Message{Text: "进群 t . m e / joinus888", New: true}},
		{"名字是广告", Message{Text: "大家好，加我一起搞钱", Name: "出U收U加V信", New: true}},
		{"图片里的字", Message{Seen: "招代理 日赚1000\n微信号: wx888999", New: true}},
		{"图片里的微信二维码", Message{QR: []string{"https://u.wechat.com/abcdef"}, New: true}},
		{"引用别处的话", Message{Text: "👍", Quote: "带你赚钱，日入过万", New: true}},
		{"新人的名片", Message{Card: true, Text: "找我兼职", New: true}},
		{"刷屏", Message{Text: "优质副业了解一下 https://a.example", Links: []string{"https://a.example"}, Repeats: 3, New: true}},
	} {
		if v := Check(usual, c.m); !v.Ad {
			t.Errorf("%s：应判为广告，只有 %d 分：%+v", c.name, v.Score, v.Hits)
		}
	}
}

// 群里正常会说的话，宁可放过也不能误伤，新人说也一样。
func TestOrdinary(t *testing.T) {
	for _, text := range []string{
		"大家好，请问怎么导入订阅？",
		"增加 V2ray 协议支持吗",
		"请增加 v 模式",
		"微信登录不了怎么办",
		"能不能加微信支付功能",
		"这个导出 URL 不对，点了没反应",
		"私聊我，把日志发给我看看",
		"加我一个",
		"我也遇到了，求加急修一下",
		"退出后再进就闪退",
		"有没有机场推荐，便宜点的",
		"开了 TUN 以后上不了网，日志如下：\nE/Clash: dial tcp 1.1.1.1:443: i/o timeout",
		"C++ v8 引擎编译报错",
		"我把 QQ 音乐加到白名单里了",
		"红包插件不生效",
		"贷款买房好累",
		"今天工资发了，日入五百的一天",
		"菠菜和生菜怎么种",
		"这部电影无码是什么意思",
		"谢谢大佬！翻倍的快乐",
		"how do I import a subscription? the app crashes on start",
		"dm me the log file please",
		"I make about 3 releases a week",
		"version 1.2.3 works, 1.2.4 is broken",
		"a b c d e f g",
		"我 的 天 啊 又 更 新 了",
		"收到，u 盘里有备份",
		"出 u 盘启动的教程吗",
		"联系开发者 @arkclash_dev 就行",
		"咨询一下，规则怎么写",
	} {
		for _, fresh := range []bool{false, true} {
			if v := Check(usual, Message{Text: text, Name: "小明", New: fresh}); v.Ad {
				t.Errorf("误伤了 %q（新人 %v）：%d 分 %+v", text, fresh, v.Score, v.Hits)
			}
		}
	}
	for _, m := range []Message{
		{Text: "看这个 issue", Links: []string{"https://github.com/a/b/issues/1"}, New: true},
		{Text: "原文在这", Links: []string{"https://blog.example/post"}, New: true},
		{Text: "转一条", Forward: true, New: true},
		{Text: "我的频道", Links: []string{"https://t.me/mychannel"}},
		{Text: "截图", QR: []string{"https://github.com/a/b"}, New: true},
		{Text: "同样的话说了很多遍但没有问题", Repeats: 9},
	} {
		if v := Check(usual, m); v.Ad {
			t.Errorf("误伤了 %+v：%+v", m, v.Hits)
		}
	}
}

func TestConfig(t *testing.T) {
	c := usual
	c.Words = []string{"机场推荐", `/便宜.{0,3}节点/`, "/(/"}
	for text, want := range map[string]bool{"机 场 推 荐 找我": true, "便宜的节点来啦": true, "节点不便宜": false} {
		if v := Check(c, Message{Text: text}); v.Ad != want {
			t.Errorf("%s：%v %+v", text, v.Ad, v.Hits)
		}
	}
	c = usual
	c.NewLinks = true
	link := Message{Text: "看看", Links: []string{"https://blog.example"}}
	if Check(c, link).Ad {
		t.Error("老成员可以发网址")
	}
	if link.New = true; !Check(c, link).Ad {
		t.Error("打开以后新人不能发网址")
	}
	if Check(c, Message{Links: []string{"https://github.com/a"}, New: true}).Ad {
		t.Error("放行的网址新人也能发")
	}
	for code, want := range map[string]bool{"https://blog.example": true, "blog.example.com/a": true, "tg://join?invite=a": true, "https://github.com/a": false, "WIFI:S:home;T:WPA;P:123;;": false, "就是一句话": false, "看 https://github.com/a": false, "看 https://blog.example/a": true} {
		if v := Check(c, Message{QR: []string{code}, New: true}); v.Ad != want {
			t.Errorf("新人发二维码 %s 应 %v：%+v", code, want, v.Hits)
		}
		if v := Check(c, Message{QR: []string{code}}); v.Ad {
			t.Errorf("老成员可以发二维码 %s", code)
		}
	}
	m := Message{Text: "兼职找我，私聊"}
	strict, loose := usual, usual
	strict.Level, loose.Level = Strict, Loose
	if !Check(strict, m).Ad || Check(loose, m).Ad || !Check(usual, m).Suspect {
		t.Errorf("松紧不对：%+v", Check(usual, m))
	}
	for word, ok := range map[string]bool{"广告": true, "a": false, "/x*/": false, "/x+y/": true, "/(/": false, strings.Repeat("长", 101): false} {
		if (CheckWord(word) == nil) != ok {
			t.Errorf("%s 应 %v", word, ok)
		}
	}
	allow := []string{"https://t.me/arkclash", "example.com/docs"}
	for address, want := range map[string]bool{"https://t.me/arkclash/12": true, "https://t.me/arkclash_fake": false, "https://sub.example.com/docs/a": true, "https://example.com/other": false, "https://notexample.com/docs": false} {
		if _, score := place(Config{Allow: allow}, address, true); (score == 0) != want {
			t.Errorf("%s 应放行 %v", address, want)
		}
	}
}

func TestAdName(t *testing.T) {
	for name, want := range map[string]bool{"小明": false, "Alex V": false, "加V领福利": true, "日 结 兼 职": true, "进群t.me/abc": true, "收U出U": true, "V2EX 用户": false, "QQ小冰": false, "TG老司机": false} {
		if AdName(usual, name) != want {
			t.Errorf("%s 应 %v", name, want)
		}
	}
}

func BenchmarkCheck(b *testing.B) {
	m := Message{Text: strings.Repeat("今 天 天气 不错 加 v 2 ray 支持 https://example.com/a?b=c ", 60), New: true, Links: []string{"https://example.com"}}
	for b.Loop() {
		Check(usual, m)
	}
}
