package docs

import (
	"slices"
	"strings"
	"testing"
)

func TestSplit(t *testing.T) {
	list := split(Page{Kind: File, Title: "a.md", URL: "https://x/a.md", Text: "---\nlayout: x\n---\n开头<!-- 藏着的 --> <b>粗</b>\n\n# 安装\n![图](x.png)\n## Windows\n双击\n# 安装\n再装\n### `config.yaml` 的写法？\n" + strings.Repeat("字", 1300)})
	var got []string
	for _, p := range list {
		got = append(got, p.Title+"|"+strings.TrimPrefix(p.URL, "https://x/a.md"))
	}
	want := []string{"a.md|", "a.md › 安装|#安装", "a.md › 安装 › Windows|#windows", "a.md › 安装|#安装-1", "a.md › 安装 › config.yaml 的写法？|#configyaml-的写法", "a.md › 安装 › config.yaml 的写法？|#configyaml-的写法"}
	if !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
	if list[0].Text != "开头 粗" || list[1].Text != "图" {
		t.Errorf("%+v", list[:2])
	}
}

func TestWords(t *testing.T) {
	got := words("How to 导入订阅 with sub-store v1.2，好")
	for _, w := range []string{"导入", "入订", "订阅", "sub-store", "sub", "store", "v1.2", "好"} {
		if !slices.Contains(got, w) {
			t.Errorf("没有 %s：%q", w, got)
		}
	}
	if slices.Contains(got, "how") || slices.Contains(got, "with") {
		t.Errorf("%q", got)
	}
}

func TestLinks(t *testing.T) {
	got := links("[[A Page]] [[名字|B]] [c](C-Page#x) [d](../wiki/D) [e](https://github.com/O/App/wiki/E%20F) [f](https://github.com/o/other/wiki/G) [g](#h) ![i](img/i.png)", "o/app")
	if want := []string{"A-Page", "B", "C-Page", "D", "E-F"}; !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}

func TestFrontMatterAndInner(t *testing.T) {
	list := split(Page{Kind: File, Title: "docs/adr/1.mdx", URL: "https://x/1.mdx", Text: "---\ntitle: \"订阅与配置\"\nother: y\n---\nimport { A } from 'b';\n\n正文"})
	if len(list) != 1 || list[0].Title != "docs/adr/1.mdx › 订阅与配置" || list[0].Text != "正文" || !list[0].Inner {
		t.Errorf("%+v", list)
	}
}
