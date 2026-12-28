package card

import (
	"strings"
	"testing"
)

func TestRenderUntrustedText(t *testing.T) {
	p, err := (card{Title: "<script>run()</script>", Text: "</p><img src=x>\r\n茶 & 咖啡"}).render()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(p.HTML, "<script>") || strings.Contains(p.HTML, "<img") || !strings.Contains(p.HTML, "&lt;img src=x&gt;\n茶 &amp; 咖啡") {
		t.Fatal("卡片的文字不能成为网页内容或外部请求")
	}
}

func TestCardLimits(t *testing.T) {
	for _, c := range []card{{Text: "  "}, {Title: strings.Repeat("字", 25), Text: "好"}, {Text: strings.Repeat("字", 241)}, {Text: strings.Repeat("行\r", 10) + "尾"}} {
		if _, err := c.render(); err == nil {
			t.Errorf("不应渲染 %+v", c)
		}
	}
	p, err := (card{Text: strings.Repeat("春", 240)}).render()
	if err != nil || strings.Count(p.HTML, "春") != 240 {
		t.Fatalf("卡片正文被截断：%v", err)
	}
}
