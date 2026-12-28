package issue

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"
	"github.com/VOD-Studio/mofubot/sdk/plugin/plugintest"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/form"
)

func materialDesk(t *testing.T, downloads map[string]string, model string) *Desk {
	t.Helper()
	d := &Desk{}
	plugintest.Start(t, &plugin.Plugin{
		Init: func(_ context.Context, h *plugin.Host, p plugin.InitializeParams) error {
			return d.Init(h, p.DataDir, time.UTC)
		},
	}, plugintest.Options{Host: func(_ context.Context, method string, raw json.RawMessage) (any, error) {
		switch method {
		case plugin.MethodHostChatMedia:
			var p plugin.ChatMediaParams
			if err := json.Unmarshal(raw, &p); err != nil {
				return nil, err
			}
			if path, ok := downloads[p.Ref]; ok {
				return plugin.Upload{Path: path}, nil
			}
			t.Errorf("请求了不应下载的附件 %q", p.Ref)
		case plugin.MethodHostGenerate:
			return plugin.Result{Text: model}, nil
		}
		return nil, fmt.Errorf("测试不支持 %s", method)
	}})
	return d
}

func materialPNG(t *testing.T, c color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, c)
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func materialPath(t *testing.T, path string, data []byte) string {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func assertMaterial(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, want) {
		t.Errorf("%s 的内容不对：%v", filepath.Base(path), err)
	}
}

func TestForwardedMaterialIsNotCollected(t *testing.T) {
	dir := t.TempDir()
	own := materialPath(t, filepath.Join(dir, "own.log"), []byte("自己的诊断日志"))
	d := materialDesk(t, map[string]string{"own": own}, "")
	sender := plugin.ChatPerson{ID: "forwarder", Name: "张三"}
	list := []plugin.ChatMessage{
		{ID: "1", Sender: sender, Text: "自己遇到闪退", Attachments: []plugin.Attachment{{Kind: "file", Ref: "own", Name: "own.log"}}},
		{ID: "2", Sender: sender, Text: "第三方的对话", Forward: &plugin.ChatForward{ID: "original", Name: "李四"}, Attachments: []plugin.Attachment{{Kind: "file", Ref: "forwarded-log", Name: "other.log"}}},
		{ID: "3", Sender: sender, Forward: &plugin.ChatForward{Name: "隐藏身份"}, Attachments: []plugin.Attachment{{Kind: "video", Ref: "forwarded-video", ThumbRef: "forwarded-cover"}}},
	}
	if got := tidy(list, "3"); len(got) != 1 || got[0].ID != "1" {
		t.Fatalf("历史记录不该保留转发：%+v", got)
	}
	v := Draft{ID: "draft", People: []Party{{ID: sender.ID, Consent: Agreed}}}
	v.take(list)
	d.fetch(t.Context(), &v, list)
	if len(v.Lines) != 1 || v.Lines[0].Text != "自己遇到闪退" || len(v.Files) != 1 || v.Files[0].Text != "自己的诊断日志" || len(v.Media) != 0 {
		t.Fatalf("转发者同意不代表原作者同意：%+v", v)
	}
}

func TestSupplementKeepsPickedLegacyAttachment(t *testing.T) {
	old := materialPNG(t, color.RGBA{R: 255, A: 255})
	fresh := materialPNG(t, color.RGBA{B: 255, A: 255})
	path := materialPath(t, filepath.Join(t.TempDir(), "new.png"), fresh)
	d := materialDesk(t, map[string]string{"new": path}, "")
	v := Draft{ID: "draft", People: []Party{{ID: "sender"}}, Media: []Media{{Name: "2.png", MIME: "image/png", Pick: true}}}
	dir := d.folder(v.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// 旧草稿的 1.png 已被筛掉，只留下勾选过的 2.png。
	original := map[string][]byte{"2.png": old, "2.png.thumb": []byte("旧缩略图"), "2.png.view": []byte("旧预览")}
	for name, raw := range original {
		materialPath(t, filepath.Join(dir, name), raw)
	}
	m := plugin.ChatMessage{ID: "new", Sender: plugin.ChatPerson{ID: "sender"}, Attachments: []plugin.Attachment{{Kind: "image", Ref: "new"}}}
	d.fetch(t.Context(), &v, []plugin.ChatMessage{m})
	if len(v.Media) != 2 || v.Media[0].Name != "2.png" || !v.Media[0].Pick || v.Media[1].Pick || slices.Contains([]string{"1.png", "2.png"}, v.Media[1].Name) {
		t.Fatalf("补图不能复用旧图的勾选：%+v", v.Media)
	}
	for name, raw := range original {
		assertMaterial(t, filepath.Join(dir, name), raw)
	}
	assertMaterial(t, filepath.Join(dir, v.Media[1].Name), fresh)
}

func TestMediaWriteRollsBackOnPreviewCollision(t *testing.T) {
	dir := t.TempDir()
	name := "cycle.png"
	old := []byte("必须保留的旧缩略图")
	thumb := materialPath(t, filepath.Join(dir, name+".thumb"), old)
	raw := materialPNG(t, color.Black)
	if err := storeMedia(dir, name, raw, raw); !errors.Is(err, os.ErrExist) {
		t.Fatalf("预览文件冲突时应拒绝写入：%v", err)
	}
	assertMaterial(t, thumb, old)
	for _, suffix := range []string{"", ".view"} {
		if _, err := os.Stat(filepath.Join(dir, name+suffix)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("写入失败后残留 %q：%v", name+suffix, err)
		}
	}
}

func TestWebMIsUnpickedAndExcludedFromModel(t *testing.T) {
	dir := t.TempDir()
	video := []byte("\x1a\x45\xdf\xa3\x87\x42\x82\x84webm\x12\x54\xc3\x67\x88GPS=home")
	cover := materialPNG(t, color.White)
	d := materialDesk(t, map[string]string{
		"webm":  materialPath(t, filepath.Join(dir, "clip.webm"), video),
		"cover": materialPath(t, filepath.Join(dir, "cover.png"), cover),
		"photo": materialPath(t, filepath.Join(dir, "photo.png"), materialPNG(t, color.Black)),
	}, "")
	m := plugin.ChatMessage{ID: "video", Sender: plugin.ChatPerson{ID: "sender"}, Attachments: []plugin.Attachment{
		{Kind: "video", Ref: "webm", ThumbRef: "cover"}, {Kind: "image", Ref: "photo"},
	}}
	v := Draft{ID: "draft"}
	v.take([]plugin.ChatMessage{m})
	d.fetch(t.Context(), &v, []plugin.ChatMessage{m})
	if len(v.Media) != 2 || v.Media[0].MIME != "video/webm" || v.Media[0].Pick || !strings.Contains(v.Note, "WebM 保留原文件") || !strings.Contains(v.Note, "元数据") {
		t.Fatalf("WebM 应保留原格式，不勾选，并警示元数据：%+v", v)
	}
	assertMaterial(t, filepath.Join(d.folder(v.ID), v.Media[0].Name), video)
	photo := d.Picture(v.ID, v.Media[1].Name, true)
	want := []string{"data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(photo)}
	if len(d.Picture(v.ID, v.Media[0].Name, true)) == 0 || !slices.Equal(d.pictures(&v), want) {
		t.Fatal("WebM 封面应留给审核者，模型只看普通图片")
	}
}

func TestRangedIssueTitleAndLogReferencesUseRetainedMaterial(t *testing.T) {
	for _, title := range []string{"", "{{文件1}}"} {
		t.Run(title, func(t *testing.T) {
			d := materialDesk(t, nil, fmt.Sprintf(`{"relevant":[2],"reporter":2,"title":%q,"fields":{"body":"{{文件1}} {{文件2}}","version":"{{文件1}}"}}`, title))
			v := Draft{
				People: []Party{{Alias: "用户1"}, {Alias: "用户2"}},
				Lines:  []Line{{ID: "unrelated", Text: "中午点什么外卖"}, {ID: "chosen", By: 1, Text: "版本 1 无法连接"}},
				Files:  []File{{Line: "unrelated", Text: "不应公开的日志"}, {Line: "chosen", By: 1, Text: "connection refused"}},
			}
			info := Info{Set: form.Set{Templates: []form.Template{{Title: "[Bug] {{文件1}}", Fields: []form.Field{
				{ID: "version", Kind: form.Input}, {ID: "body", Kind: form.Textarea},
			}}}}}
			d.write(t.Context(), &v, info)
			if v.Title != "[Bug] 版本 1 无法连接" || v.Values["body"] != "connection refused" || v.Values["version"] != "" || len(v.Files) != 1 {
				t.Fatalf("不相关的首句及已筛掉的日志不能进入草稿：%+v", v)
			}
		})
	}
}

func TestReplyFillsOmittedValues(t *testing.T) {
	fields := []form.Field{{ID: "steps", Kind: form.Textarea, Required: true}, {ID: "version", Kind: form.Input, Required: true}}
	d := materialDesk(t, nil, `{"fields":{"steps":"打开应用后闪退 {{文件1}}"}}`)
	for _, f := range [][]form.Field{fields[:1], fields} {
		v := Draft{Form: form.Template{Fields: f}, Files: []File{{Text: "未向追问模型提供的日志"}}}
		d.reply(t.Context(), &v, "打开应用后闪退")
		if got := v.Values["steps"]; got != "打开应用后闪退" {
			t.Errorf("空表单中补充的内容有误：%q", got)
		}
	}
}
