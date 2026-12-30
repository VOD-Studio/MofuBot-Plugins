package main

import (
	"strings"
	"testing"
	"time"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
)

func TestDownloadCommand(t *testing.T) {
	b := setup(t)
	b.hub.releases = []gh.Release{
		{
			Tag:       "v0.7.1",
			Draft:     true,
			Published: b.now,
			URL:       "https://github.com/o/app/releases/tag/v0.7.1",
			Assets:    []gh.ReleaseAsset{{Name: "app-0.7.1-draft.hap", State: "uploaded", URL: "https://github.com/o/app/releases/download/v0.7.1/app-0.7.1-draft.hap"}},
		},
		{
			Tag:        "v0.7.5-beta.1",
			Prerelease: true,
			Published:  b.now.Add(-time.Hour),
			URL:        "https://github.com/o/app/releases/tag/v0.7.5-beta.1",
			Assets: []gh.ReleaseAsset{
				{Name: "app-0.7.5-beta.1-ohos-arm64-unsigned.hap", State: "uploaded", URL: "https://github.com/o/app/releases/download/v0.7.5-beta.1/app-0.7.5-beta.1-ohos-arm64-unsigned.hap"},
				{Name: "app-0.7.5-beta.1-ohos-tablet-2in1-arm64-unsigned.hap", State: "uploaded", URL: "https://github.com/o/app/releases/download/v0.7.5-beta.1/app-0.7.5-beta.1-ohos-tablet-2in1-arm64-unsigned.hap"},
				{Name: "SHA256SUMS", State: "uploaded", URL: "https://github.com/o/app/releases/download/v0.7.5-beta.1/SHA256SUMS"},
			},
		},
		{
			Tag:       "v0.7.4",
			Published: b.now.Add(-2 * time.Hour),
			URL:       "https://github.com/o/app/releases/tag/v0.7.4",
			Assets: []gh.ReleaseAsset{
				{Name: "app-0.7.4-ohos-arm64-unsigned.hap", State: "uploaded", URL: "https://github.com/o/app/releases/download/v0.7.4/app-0.7.4-ohos-arm64-unsigned.hap"},
				{Name: "app-0.7.4-ohos-tablet-2in1-arm64-unsigned.hap", State: "uploaded", URL: "https://github.com/o/app/releases/download/v0.7.4/app-0.7.4-ohos-tablet-2in1-arm64-unsigned.hap"},
				{Name: "app-0.7.4-pending.hap", State: "starter", URL: "https://github.com/o/app/releases/download/v0.7.4/app-0.7.4-pending.hap"},
			},
		},
		{
			Tag:       "v0.7.3",
			Published: b.now.Add(-24 * time.Hour),
			URL:       "https://github.com/o/app/releases/tag/v0.7.3",
		},
	}

	if got := b.command(said(1, "张三三", "/download")); got != "" {
		t.Fatalf("带按钮卡片应通过 ChatSend 发送，不直接返回纯文本：%q", got)
	}
	msg := b.last()
	if !msg.Markdown || !msg.NoPreview {
		t.Fatalf("下载卡片应开启 Markdown 并关闭预览：%+v", msg)
	}
	if !strings.Contains(msg.Text, "正式版 `v0.7.4`") || !strings.Contains(msg.Text, "测试版 `v0.7.5-beta.1`") || strings.Contains(msg.Text, "v0.7.1") {
		t.Fatalf("应展示最新正式版和测试版并跳过草稿：\n%s", msg.Text)
	}
	if len(msg.Buttons) != 4 {
		t.Fatalf("应生成 4 个安装包按钮（跳过 SHA256SUMS 和未上传完成文件），实际 %d：%+v", len(msg.Buttons), msg.Buttons)
	}
	if got := msg.Buttons[0][0].Text; got != "正式版 · ohos-arm64-unsigned.hap" {
		t.Fatalf("按钮应去掉重复的仓库名和版本号前缀：%q", got)
	}
	if got := msg.Buttons[3][0].Text; got != "测试版 · ohos-tablet-2in1-arm64-unsigned.hap" {
		t.Fatalf("测试版长文件名按钮不对：%q", got)
	}

	// 按渠道筛选：只查正式版。
	if got := b.command(said(2, "张三三", "/download stable")); got != "" {
		t.Fatal(got)
	}
	stableMsg := b.last()
	if !strings.Contains(stableMsg.Text, "v0.7.4") || strings.Contains(stableMsg.Text, "v0.7.5-beta.1") || len(stableMsg.Buttons) != 2 {
		t.Fatalf("stable 应只返回正式版：%+v", stableMsg)
	}

	// 按渠道筛选：只查测试版。
	if got := b.command(said(3, "张三三", "/download beta")); got != "" {
		t.Fatal(got)
	}
	betaMsg := b.last()
	if !strings.Contains(betaMsg.Text, "v0.7.5-beta.1") || strings.Contains(betaMsg.Text, "v0.7.4") || len(betaMsg.Buttons) != 2 {
		t.Fatalf("beta 应只返回测试版：%+v", betaMsg)
	}

	// 非法参数返回用法。
	if out := b.command(said(4, "张三三", "/download unknown")); !strings.Contains(out, "/download stable") {
		t.Fatalf("非法参数应返回用法提示：%q", out)
	}
}
