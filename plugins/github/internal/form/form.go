// Package form 读取仓库的 issue 模板，并按 GitHub 网页上的样子写出正文。
package form

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// 栏目的类型，和 GitHub 表单里的写法相同。
const (
	Input      = "input"
	Textarea   = "textarea"
	Dropdown   = "dropdown"
	Checkboxes = "checkboxes"
)

// Template 是一种 issue 模板。
type Template struct {
	// File 是模板的文件名，同一个仓库里不重复。
	File  string `json:"file"`
	Name  string `json:"name"`
	About string `json:"about,omitempty"`
	// Title 是标题的写法，例如“[scope] ”。
	Title     string   `json:"title,omitempty"`
	Labels    []string `json:"labels,omitempty"`
	Assignees []string `json:"assignees,omitempty"`
	Type      string   `json:"type,omitempty"`
	Fields    []Field  `json:"fields"`
}

// Field 是模板里的一栏。
type Field struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Label string `json:"label"`
	// Hint 是给填写的人看的说明和例子。
	Hint string `json:"hint,omitempty"`
	// Render 不为空时放进这种语言的代码块。
	Render   string   `json:"render,omitempty"`
	Options  []Option `json:"options,omitempty"`
	Multiple bool     `json:"multiple,omitempty"`
	Required bool     `json:"required,omitempty"`
}

// Option 是下拉框或勾选框里的一项。
type Option struct {
	Label string `json:"label"`
	// Required 只用在勾选框，表示不勾就不能提交。
	Required bool `json:"required,omitempty"`
}

// Link 是仓库让人去别处办的事，例如私密报告安全问题。
type Link struct {
	Name  string `json:"name" yaml:"name"`
	URL   string `json:"url" yaml:"url"`
	About string `json:"about" yaml:"about"`
}

// Set 是一个仓库的全部模板。
type Set struct {
	Templates []Template `json:"templates"`
	Links     []Link     `json:"links,omitempty"`
}

// Find 按文件名找模板，没有时返回第一个。
func (s Set) Find(file string) Template {
	if i := slices.IndexFunc(s.Templates, func(t Template) bool { return t.File == file }); i >= 0 {
		return s.Templates[i]
	}
	if len(s.Templates) > 0 {
		return s.Templates[0]
	}
	return Plain()
}

// Plain 用在没有模板的仓库。
func Plain() Template {
	return Template{Name: "Issue", Fields: []Field{{ID: "body", Kind: Textarea, Label: "描述", Required: true}}}
}

// words 可以写成一列，也可以写成逗号分开的一行。
type words []string

func (w *words) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.SequenceNode {
		return n.Decode((*[]string)(w))
	}
	var line string
	if err := n.Decode(&line); err != nil {
		return err
	}
	for v := range strings.SplitSeq(line, ",") {
		if v = strings.TrimSpace(v); v != "" {
			*w = append(*w, v)
		}
	}
	return nil
}

type head struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	About       string `yaml:"about"`
	Title       string `yaml:"title"`
	Labels      words  `yaml:"labels"`
	Assignees   words  `yaml:"assignees"`
	Type        string `yaml:"type"`
	Body        []struct {
		Type       string `yaml:"type"`
		ID         string `yaml:"id"`
		Attributes struct {
			Label       string      `yaml:"label"`
			Description string      `yaml:"description"`
			Placeholder string      `yaml:"placeholder"`
			Render      string      `yaml:"render"`
			Multiple    bool        `yaml:"multiple"`
			Options     []yaml.Node `yaml:"options"`
		} `yaml:"attributes"`
		Validations struct {
			Required bool `yaml:"required"`
		} `yaml:"validations"`
	} `yaml:"body"`
}

func (h head) template(file string) Template {
	about := h.Description
	if about == "" {
		about = h.About
	}
	return Template{File: file, Name: h.Name, About: about, Title: h.Title, Labels: h.Labels, Assignees: h.Assignees, Type: h.Type}
}

// Parse 读取一个模板文件，支持 YAML 表单和旧的 Markdown 模板。
func Parse(file string, raw []byte) (Template, error) {
	switch strings.ToLower(path.Ext(file)) {
	case ".yml", ".yaml":
		return parseForm(file, raw)
	case ".md":
		return parseMarkdown(file, raw)
	}
	return Template{}, errors.New("不认识的模板格式：" + file)
}

func parseForm(file string, raw []byte) (Template, error) {
	var h head
	if err := yaml.Unmarshal(raw, &h); err != nil {
		return Template{}, fmt.Errorf("%s：%w", file, err)
	}
	t := h.template(file)
	for i, b := range h.Body {
		if !slices.Contains([]string{Input, Textarea, Dropdown, Checkboxes}, b.Type) {
			continue // markdown 只是说明，不进正文；以后新增的类型也不认识
		}
		a := b.Attributes
		f := Field{ID: b.ID, Kind: b.Type, Label: a.Label, Render: a.Render, Multiple: a.Multiple, Required: b.Validations.Required}
		if f.ID == "" {
			f.ID = fmt.Sprintf("field-%d", i+1)
		}
		f.Hint = strings.TrimSpace(strings.TrimSpace(a.Description) + "\n" + example(a.Placeholder))
		for _, n := range a.Options {
			var o Option
			if n.Kind == yaml.ScalarNode {
				o.Label = n.Value
			} else {
				var v struct {
					Label    string `yaml:"label"`
					Required bool   `yaml:"required"`
				}
				if err := n.Decode(&v); err != nil {
					return Template{}, fmt.Errorf("%s：%w", file, err)
				}
				o = Option{v.Label, v.Required}
				f.Required = f.Required || v.Required
			}
			f.Options = append(f.Options, o)
		}
		t.Fields = append(t.Fields, f)
	}
	if t.Name == "" || len(t.Fields) == 0 {
		return Template{}, errors.New(file + " 里没有可以填的栏目")
	}
	return t, nil
}

func example(s string) string {
	if s = strings.TrimSpace(s); s != "" {
		return "例如：" + s
	}
	return ""
}

var (
	heading = regexp.MustCompile(`(?m)^#{1,6}[ \t]+(.+?)[ \t]*#*[ \t]*$`)
	remark  = regexp.MustCompile(`(?s)<!--.*?-->`)
)

// parseMarkdown 把正文里的每个小标题当作一栏。
func parseMarkdown(file string, raw []byte) (Template, error) {
	raw = bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
	front, body, ok := bytes.Cut(bytes.TrimPrefix(bytes.TrimSpace(raw), []byte("---\n")), []byte("\n---"))
	if !ok {
		return Template{}, errors.New(file + " 缺少开头的名称")
	}
	var h head
	if err := yaml.Unmarshal(front, &h); err != nil {
		return Template{}, fmt.Errorf("%s：%w", file, err)
	}
	t := h.template(file)
	if t.Name == "" {
		return Template{}, errors.New(file + " 没有名称")
	}
	text := string(body)
	at := heading.FindAllStringSubmatchIndex(text, -1)
	for i, m := range at {
		end := len(text)
		if i+1 < len(at) {
			end = at[i+1][0]
		}
		hint := strings.NewReplacer("<!--", "", "-->", "").Replace(text[m[1]:end])
		t.Fields = append(t.Fields, Field{
			ID: fmt.Sprintf("field-%d", i+1), Kind: Textarea, Label: strings.Trim(text[m[2]:m[3]], "* "), Hint: strings.TrimSpace(hint),
		})
	}
	if len(t.Fields) == 0 {
		t.Fields = Plain().Fields
		t.Fields[0].Hint = strings.TrimSpace(remark.ReplaceAllString(text, ""))
	}
	return t, nil
}

// ParseConfig 读取 config.yml 里的外部链接。
func ParseConfig(raw []byte) ([]Link, error) {
	var v struct {
		Links []Link `yaml:"contact_links"`
	}
	err := yaml.Unmarshal(raw, &v)
	return v.Links, err
}

// Ticked 是勾选框里勾上的几项。勾选框的值是一行一项。
func Ticked(value string) []string {
	var out []string
	for v := range strings.SplitSeq(value, "\n") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// Missing 列出还没有填的必填栏目。
func (t Template) Missing(values map[string]string) []Field {
	var out []Field
	for _, f := range t.Fields {
		if !f.Required {
			continue
		}
		v := strings.TrimSpace(values[f.ID])
		if f.Kind == Checkboxes {
			ticked := Ticked(v)
			// 整栏必填时至少要勾一项，哪怕没有单独标出必须勾的。
			ok := slices.ContainsFunc(f.Options, func(o Option) bool { return slices.Contains(ticked, o.Label) })
			for _, o := range f.Options {
				ok = ok && (!o.Required || slices.Contains(ticked, o.Label))
			}
			if ok {
				continue
			}
		} else if v != "" {
			continue
		}
		out = append(out, f)
	}
	return out
}

// Body 写出正文，和在 GitHub 网页上填表单得到的一样。
func (t Template) Body(values map[string]string) string {
	var b strings.Builder
	for _, f := range t.Fields {
		v := strings.TrimSpace(values[f.ID])
		fmt.Fprintf(&b, "### %s\n\n", f.Label)
		switch {
		case f.Kind == Checkboxes:
			ticked := Ticked(v)
			for _, o := range f.Options {
				mark := " "
				if slices.Contains(ticked, o.Label) {
					mark = "x"
				}
				fmt.Fprintf(&b, "- [%s] %s\n", mark, o.Label)
			}
			b.WriteByte('\n')
		case v == "":
			b.WriteString("_No response_\n\n")
		case f.Render != "":
			fence := Fence(v)
			fmt.Fprintf(&b, "%s%s\n%s\n%s\n\n", fence, f.Render, v, fence)
		default:
			b.WriteString(v + "\n\n")
		}
	}
	return strings.TrimSpace(b.String())
}

var ticks = regexp.MustCompile("`{3,}")

// Fence 返回比内容里的都长的代码块标记，内容不能提前结束代码块。
func Fence(s string) string {
	n := 3
	for _, m := range ticks.FindAllString(s, -1) {
		n = max(n, len(m)+1)
	}
	return strings.Repeat("`", n)
}
