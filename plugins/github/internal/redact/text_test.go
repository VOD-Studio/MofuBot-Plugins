package redact

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestHides(t *testing.T) {
	sub := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("vmess://abc\n", 12)))
	for text, hidden := range map[string]string{
		"订阅 https://example.com/api/v1/client/subscribe?token=abc123": "abc123",
		"点 clash://install-config?url=https%3A%2F%2Fa.example%2Fx 导入": "a.example",
		"vmess://eyJhZGQiOiIxLjIuMy40In0=":                            "eyJhZGQ",
		"节点 trojan://pass@host.example:443#hk":                        "pass@host",
		"服务器 8.8.8.8 连不上":                                             "8.8.8.8",
		"连不上 8.8.8.8.":                                                "8.8.8.8",
		"dns 2606:4700:4700::1111 超时":                                 "2606:4700",
		"secret: hunter2":                                             "hunter2",
		`"password": "p4ss"`:                                          "p4ss",
		"Authorization: Bearer abcdef":                                "abcdef",
		"{name: 香港, server: hk1.example.net, port: 443}":              "hk1.example.net",
		"uuid 3f2b1c4d-1234-4abc-9def-0123456789ab":                   "3f2b1c4d",
		"邮箱 someone@example.com":                                      "someone@example.com",
		"电话 13812345678":                                              "13812345678",
		"key sk-proj-abcdefghijklmnopqrstuvwxyz0123":                  "sk-proj",
		"找 @some_user 问问":                                             "some_user",
		"进群 t.me/+AbCdEf":                                             "AbCdEf",
		sub:                                                           "dm1lc3M",
	} {
		got := Text(text)
		if strings.Contains(got, hidden) {
			t.Errorf("没有遮住 %q：%q", hidden, got)
		}
		if Text(got) != got {
			t.Errorf("再遮一次变了：%q", got)
		}
	}
}

func TestKeepsUsefulText(t *testing.T) {
	for _, text := range []string{
		"TUN 地址 198.18.0.1，网关 172.19.0.1，局域网 192.168.1.1，本地 127.0.0.1",
		"ArkClash 0.2.0 在 HarmonyOS 6.0.0 上，内核 1.19.2.3.4",
		"见 https://github.com/VOD-Studio/ArkClash/issues/12",
		"文档 https://wiki.metacubex.one/config/dns/",
		"@Component struct Index { @State count: number = 0 }",
		"日志 [ClashVpnAbility] start failed: code=2300028",
		"时间 12:30:45 到 19:20:00，server: 127.0.0.1",
	} {
		if got := Text(text); got != text {
			t.Errorf("不该改：%q → %q", text, got)
		}
	}
}

func TestNames(t *testing.T) {
	got := Names("小明明说 Tom 和小明都断线，a 也是", map[string]string{"小明": "用户1", "小明明": "用户2", "Tom": "用户3", "a": "用户4"})
	if got != "用户2说 用户3 和用户1都断线，a 也是" {
		t.Error(got)
	}
}
