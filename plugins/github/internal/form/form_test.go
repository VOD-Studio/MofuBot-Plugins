package form

import (
	"os"
	"strings"
	"testing"
)

func load(t *testing.T, name string) Template {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	v, err := Parse(name, raw)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestIssueForm(t *testing.T) {
	v := load(t, "bug_report.yml")
	if v.Name != "问题反馈" || v.Title != "[scope] " || strings.Join(v.Labels, ",") != "bug,needs-triage" {
		t.Fatalf("模板信息不对：%+v", v)
	}
	values := map[string]string{"device": "Mate 60，HarmonyOS 6.0", "steps": "切换网络后断开", "logs": "a\n```\nb"}
	missing := v.Missing(values)
	if len(missing) != 1 || missing[0].Label != "ArkClash 版本" {
		t.Fatalf("缺的栏目不对：%+v", missing)
	}
	want := "### 设备型号与系统版本\n\nMate 60，HarmonyOS 6.0\n\n### ArkClash 版本\n\n_No response_\n\n### 复现步骤与现象\n\n切换网络后断开\n\n### 日志\n\n````text\na\n```\nb\n````"
	if got := v.Body(values); got != want {
		t.Errorf("正文：\n%s\n想要：\n%s", got, want)
	}
	if strings.Contains(v.Body(values), "请不要贴订阅链接") {
		t.Error("说明不该写进正文")
	}
}

func TestChoices(t *testing.T) {
	v, err := Parse("a.yaml", []byte(`
name: Bug
labels: bug, triage
body:
  - type: dropdown
    attributes: {label: OS, multiple: true, options: [Linux, macOS]}
  - type: checkboxes
    id: terms
    attributes:
      label: Checks
      options:
        - {label: I searched, required: true}
        - label: I can help
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Labels) != 2 || v.Fields[0].ID != "field-1" || !v.Fields[1].Required {
		t.Fatalf("%+v", v)
	}
	if n := len(v.Missing(map[string]string{"terms": "I can help"})); n != 1 {
		t.Errorf("没勾必须勾的，应当算没填：%d", n)
	}
	got := v.Body(map[string]string{"field-1": "Linux, macOS", "terms": "I searched"})
	if want := "### OS\n\nLinux, macOS\n\n### Checks\n\n- [x] I searched\n- [ ] I can help"; got != want {
		t.Errorf("%q", got)
	}
}

func TestMarkdownTemplate(t *testing.T) {
	v, err := Parse("bug.md", []byte("---\nname: Bug\nabout: Report\nlabels: bug\n---\n\n**Describe**\n\n## Steps\n<!-- 写清楚 -->\n\n## Expected ##\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Fields) != 2 || v.Fields[0].Label != "Steps" || v.Fields[0].Hint != "写清楚" || v.Fields[1].Label != "Expected" {
		t.Fatalf("%+v", v.Fields)
	}
	if v, err = Parse("x.md", []byte("---\nname: X\n---\nfree text")); err != nil || len(v.Fields) != 1 {
		t.Fatalf("%+v %v", v, err)
	}
}

func TestConfigLinks(t *testing.T) {
	raw, err := os.ReadFile("testdata/config.yml")
	if err != nil {
		t.Fatal(err)
	}
	links, err := ParseConfig(raw)
	if err != nil || len(links) != 1 || !strings.Contains(links[0].URL, "/security/advisories/new") {
		t.Fatalf("%+v %v", links, err)
	}
}

func TestRequiredCheckboxes(t *testing.T) {
	v, err := Parse("x.yml", []byte("name: X\nbody:\n  - type: checkboxes\n    id: env\n    attributes:\n      label: Env\n      options:\n        - label: A\n        - label: B\n    validations:\n      required: true\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Missing(nil)) != 1 || len(v.Missing(map[string]string{"env": "B"})) != 0 {
		t.Error("整栏必填时至少要勾一项")
	}
}
