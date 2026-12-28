package main

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
)

func TestIssueSeparatesModelAndPublicConsent(t *testing.T) {
	seed := said(1, "报告人", "networktoken 切换网络后断开")
	second := said(2, "补充人", "另一个设备也会断开")
	second.Attachments = []plugin.Attachment{{Ref: "screen", Kind: "image"}, {Ref: "log", Kind: "file", Name: "diagnostic.log"}}
	b := setup(t, seed, second)
	b.group.files["screen"] = picture(t)
	b.group.files["log"] = []byte("diagnostic_marker: read error")
	b.group.model = func(p plugin.HostGenerateParams) string {
		return `{"relevant":[1],"title":"networktoken 切换网络后断开","template":"bug_report.yml"}`
	}
	cmd := said(3, "发起人", "/issue")
	cmd.ReplyTo = seed.ID
	b.command(cmd)
	// 即使报告人允许模型、另一作者允许公开，日志和图片也不能先给模型。
	b.press("报告人", "model", false)
	b.press("补充人", "ok", false)
	if len(b.group.prompts) != 0 || len(b.hub.searches) != 0 {
		t.Fatalf("提前对外发送：模型 %v，搜索 %v", b.group.prompts, b.hub.searches)
	}
	b.press("补充人", "model", false)
	if len(b.group.prompts) != 1 || !strings.Contains(b.group.prompts[0], "diagnostic_marker") || len(b.group.images[0]) != 1 {
		t.Fatalf("获准后没有把日志和图片交给模型：%v / %v", b.group.prompts, len(b.group.images))
	}
	if len(b.hub.searches) != 0 {
		t.Fatalf("模型授权被当作公开授权：%v", b.hub.searches)
	}
	b.press("报告人", "ok", false)
	if !slices.ContainsFunc(b.hub.searches, func(q string) bool { return strings.Contains(q, "networktoken") }) {
		t.Fatalf("获得公开授权后没有查重：%v", b.hub.searches)
	}
	previous := b.only()
	supplement := said(4, "报告人", "supplement_marker 固件 0.2")
	supplement.ReplyTo = previous.Card
	if out, err := b.Message(t.Context(), b.room, supplement); err != nil || !out.Handled {
		t.Fatalf("没有接收补充：%+v %v", out, err)
	}
	b.desk.Wait()
	if len(b.group.prompts) != 1 || len(b.only().Silent()) != 1 {
		t.Fatal("新补充材料沿用了旧授权")
	}
	out, err := b.Press(t.Context(), b.room, previous.Card, seed.Sender, b.button(previous, "ok"))
	if err != nil || !strings.Contains(out.Toast, "材料变了") || len(b.only().Silent()) != 1 {
		t.Fatalf("旧卡授权了新补充：%+v %v", out, err)
	}
	b.press("报告人", "model", false)
	if len(b.group.prompts) != 2 || !strings.Contains(b.group.prompts[1], "supplement_marker") || len(b.only().Silent()) != 1 {
		t.Fatal("补充的模型授权没有独立生效")
	}
}

func TestIssueRejectsForwardedCommandsSeedsAndSupplements(t *testing.T) {
	forwarded := said(1, "转发人", "forwarded_marker")
	forwarded.Forward = &plugin.ChatForward{}
	seed := said(2, "报告人", "切换网络后断开")
	b := setup(t, forwarded, seed)
	cmd := said(3, "转发人", "/issue forwarded_marker")
	cmd.Forward = forwarded.Forward
	if response := b.command(cmd); !strings.Contains(response, "转发消息") {
		t.Fatal(response)
	}
	cmd.Forward, cmd.ReplyTo, cmd.Text = nil, forwarded.ID, "/issue"
	if response := b.command(cmd); !strings.Contains(response, "原作者") {
		t.Fatal(response)
	}
	cmd.ReplyTo, cmd.Text = seed.ID, "/issue o/app"
	cmd.Attachments = []plugin.Attachment{{Ref: "own-pic", Kind: "image"}}
	b.group.files["own-pic"] = picture(t)
	b.command(cmd)
	d := b.only()
	if len(d.Media) != 1 || d.Media[0].Line != cmd.ID || slices.ContainsFunc(d.Lines, func(l issue.Line) bool { return l.ID == forwarded.ID }) {
		t.Fatalf("命令自身的图片被丢弃，或转发进了草稿：%+v", d)
	}
	b.group.model = func(plugin.HostGenerateParams) string {
		return `{"relevant":[1],"template":"bug_report.yml","title":"切换网络后断开"}`
	}
	b.press("报告人", "model", false)
	b.press("转发人", "model", false)
	forwarded.ReplyTo, forwarded.ID = d.Card, "4"
	forwarded.Sender = seed.Sender
	if out, err := b.Message(t.Context(), b.room, forwarded); err != nil || !out.Handled {
		t.Fatalf("应说明为何不收补充：%+v %v", out, err)
	}
	b.desk.Wait()
	if d = b.only(); len(d.Lines) != 2 || len(d.Media) != 1 || d.Media[0].Line != cmd.ID || strings.Contains(d.Body(), "forwarded_marker") {
		t.Fatalf("转发补充进了草稿：%+v", d)
	}
}

func TestStaleIssueReviewCannotRestoreRejectedMaterial(t *testing.T) {
	b := story(t)
	b.agree()
	before := b.only()
	b.act("pick", b.review(before, map[string]any{"name": before.Media[0].Name, "value": true}), nil)
	before = b.only()
	b.press("李四四", "no", false)
	_, form := complete(b, map[string]any{"title": "rejected_marker", "target": "7", "f:steps": "rejected_marker"})
	for _, action := range []string{"save", "pick", "submit"} {
		out, err := b.request(action, b.review(before, map[string]any{"name": before.Media[0].Name, "value": true}), form)
		if err != nil || !out.Reload || out.Toast == nil || !strings.Contains(out.Toast.Text, "重新审核") {
			t.Fatalf("%s 没有拒绝旧表单：%+v %v", action, out, err)
		}
	}
	d := b.only()
	if d.Target != 0 || d.Media[0].Pick || strings.Contains(d.Title+d.Body(), "rejected_marker") || b.hub.count() != 2 || len(b.hub.uploadAttempts) > 0 {
		t.Fatalf("旧表单改了草稿或发到了 GitHub：%+v", d)
	}
}

func TestAuthorRefusalDuringIssuePreflightPreventsUpload(t *testing.T) {
	b := story(t)
	b.agree()
	d := b.only()
	b.act("pick", b.review(d, map[string]any{"name": d.Media[0].Name, "value": true}), nil)
	d = b.only()
	entered, resume := make(chan struct{}), make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(resume) }) }
	defer release()
	b.hub.beforeRepo = func() {
		close(entered)
		<-resume
		b.hub.beforeRepo = nil
	}
	_, form := complete(b, nil)
	_, err := b.Act(t.Context(), plugin.UIRequest{UI: "github", Viewer: plugin.Viewer{Audience: plugin.ForAdmin}, Action: "submit", Args: b.review(d, nil), Form: form})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("提交没有进入仓库预检")
	}
	out, err := b.Press(t.Context(), b.room, d.Card, plugin.ChatPerson{ID: "telegram:李四四"}, b.button(d, "no"))
	if err != nil || !strings.Contains(out.Toast, "不用你说的话") {
		t.Fatalf("尚未上传时没有接收作者拒绝：%+v %v", out, err)
	}
	release()
	b.desk.Wait()
	if d = b.only(); d.State != issue.Open || d.Media[0].Pick || len(b.hub.uploadAttempts) != 0 || b.hub.count() != 2 {
		t.Fatalf("预检仍用了被撤回的草稿：%+v", d)
	}
}

func TestPrivateIssueBecomingPublicNeedsPermissionBeforeUpload(t *testing.T) {
	m := said(1, "报告人", "切换网络后断开")
	m.Attachments = []plugin.Attachment{{Ref: "image", Kind: "image"}}
	b := setup(t, m)
	b.hub.private = true
	b.group.files["image"] = picture(t)
	b.act("rules", nil, map[string]any{"ask": false}) // 私有转公开，即使免问也不能提交。
	cmd := said(2, "发起人", "/issue")
	cmd.ReplyTo = m.ID
	b.command(cmd)
	d := b.only()
	b.act("local", b.review(d, nil), nil)
	d = b.only()
	b.act("pick", b.review(d, map[string]any{"name": d.Media[0].Name, "value": true}), nil)
	b.hub.private = false
	_, form := complete(b, nil)
	b.act("submit", b.review(b.only(), nil), form)
	d = b.only()
	if d.State != issue.Open || d.RepoPrivate || len(d.Silent()) != 1 || d.Media[0].Pick || len(b.hub.uploadAttempts) != 0 || b.hub.count() != 2 {
		t.Fatalf("私有草稿公开了或漏掉重审：%+v", d)
	}
	if edits := b.group.edits; !strings.Contains(edits[len(edits)-1].Text, "是否同意") {
		t.Fatal("可见性变化后没有重新询问作者")
	}
}

func TestIssuePreflightAndPartialUpload(t *testing.T) {
	m := said(1, "报告人", "切换网络后断开连接")
	m.Attachments = []plugin.Attachment{{Ref: "first", Kind: "image"}, {Ref: "second", Kind: "image"}}
	b := setup(t, m)
	b.group.files["first"], b.group.files["second"] = picture(t), picture(t)
	cmd := said(2, "发起人", "/issue")
	cmd.ReplyTo = m.ID
	b.command(cmd)
	b.act("local", b.review(b.only(), nil), nil)
	b.agree()
	for _, m := range b.only().Media {
		b.act("pick", b.review(b.only(), map[string]any{"name": m.Name, "value": true}), nil)
	}
	_, form := complete(b, map[string]any{"f:steps": strings.Repeat("长", 65000)})
	b.act("submit", b.review(b.only(), nil), form)
	if len(b.hub.uploadAttempts) != 0 || !strings.Contains(b.only().Note, "正文太长") {
		t.Fatalf("正文超限后还上传了附件：%+v", b.only())
	}
	b.hub.issues = b.hub.issues[1:] // 查重时看得到，提交时已被移除。
	_, form = complete(b, map[string]any{"target": "7"})
	b.act("submit", b.review(b.only(), nil), form)
	if len(b.hub.uploadAttempts) != 0 || len(b.hub.comments) != 0 || b.only().Note == "" {
		t.Fatalf("目标已不存在还上传了附件：%+v", b.only())
	}
	b.hub.rejectUpload = 2
	_, form = complete(b, map[string]any{"target": "0"})
	b.act("submit", b.review(b.only(), nil), form)
	d := b.only()
	if d.State != issue.Open || len(d.Uploads) != 1 || d.Uploads[0].URL == "" || !strings.Contains(d.Note, "Attachment rejected") {
		t.Fatalf("没有保留部分成功的附件：%+v", d)
	}
	page := b.page("/draft/" + d.ID)
	if !strings.Contains(page, "已上传") || !strings.Contains(page, "插件不能撤回") || !strings.Contains(page, d.Uploads[0].URL) {
		t.Fatal("后台未标明已上传附件和撤回限制")
	}
	b.act("submit", b.review(d, nil), form)
	attempts := b.hub.uploadAttempts
	if d = b.only(); d.State != issue.Posted || len(attempts) != 3 || attempts[0] == attempts[2] || attempts[1] != attempts[2] {
		t.Fatalf("重试没有跳过成功的附件：%+v / %v", d, attempts)
	}
}

func TestIssuePagesOpenOfflineAndMissingFieldSupplement(t *testing.T) {
	m := said(1, "报告人", "网页点击无效")
	b := setup(t, m)
	b.group.model = func(plugin.HostGenerateParams) string {
		return `{"relevant":[1],"template":"feature_request.yml","title":"网页点击无效"}`
	}
	cmd := said(2, "报告人", "/issue")
	cmd.ReplyTo = m.ID
	b.command(cmd)
	b.press("报告人", "model", false)
	d := b.only()
	before := b.hub.requests
	b.desk.Now = func() time.Time { return start.Add(31 * time.Minute) } // 缓存过期后打开仍不能出网。
	b.page("/settings")
	b.page("/draft/" + d.ID)
	if b.hub.requests != before {
		t.Fatal("打开设置或草稿页会主动访问 GitHub")
	}
	if len(d.Values) != 0 {
		t.Fatalf("测试要求从空表单补材料，当前：%v", d.Values)
	}
	supplement := said(3, "报告人", "补充用途：查看设备详情")
	supplement.ReplyTo = d.Card
	if out, err := b.Message(t.Context(), b.room, supplement); err != nil || !out.Handled {
		t.Fatalf("%+v %v", out, err)
	}
	b.desk.Wait()
	if d = b.only(); d.Values["problem"] != supplement.Text || len(b.group.prompts) != 1 {
		t.Fatalf("首次补材料没有在后台填入缺项：%+v", d.Values)
	}
}
