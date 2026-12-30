package notice

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
)

const (
	// DownloadUsage 是 /download 的用法说明。
	DownloadUsage = "查看最新安装包下载：\n" +
		"· /download 同时查看正式版与测试版\n" +
		"· /download stable 只看最新正式版\n" +
		"· /download beta 只看最新测试版\n" +
		"群里绑定多个仓库时，可在前面加上仓库名，例如 /download 仓库名 stable。"
	maxDownloadAssets = 4
)

var packageExts = []string{
	".hap", ".app", ".apk", ".ipa",
	".dmg", ".pkg", ".exe", ".msi",
	".appimage", ".deb", ".rpm",
	".tar.gz", ".tgz", ".zip",
}

// DownloadCommand 处理 /download，实时拉取绑定仓库最新正式版和测试版安装包链接。
func (n *Notice) DownloadCommand(ctx context.Context, args string, s plugin.Scope) (plugin.Result, error) {
	m := s.Message
	if m == nil || !s.Room || s.Direct {
		return plugin.Result{Text: "请在群里用 /download。"}, nil
	}
	set, err := n.Desk.Settings(ctx)
	if err != nil {
		return plugin.Result{}, err
	}
	repos := set.Rooms[issue.Key(m.Room)]
	if len(repos) == 0 {
		return plugin.Result{Text: "这个群还没有选仓库，请管理员在 MofuBot 后台的 GitHub 里选好再用。"}, nil
	}
	args = strings.TrimSpace(args)
	if strings.EqualFold(args, "help") || args == "?" {
		return plugin.Result{Text: DownloadUsage}, nil
	}
	repo, rest := issue.Choice(repos, args)
	channel, ok := parseDownloadChannel(rest)
	if !ok {
		return plugin.Result{Text: DownloadUsage}, nil
	}
	stable, beta, err := n.Desk.GitHub.LatestReleases(ctx, repo)
	if err != nil {
		slog.Warn("查询 GitHub 下载版本失败", "repo", repo, "error", err)
		return plugin.Result{Text: "暂时无法获取 GitHub 版本信息：" + downloadReason(err)}, nil
	}
	text, buttons := renderDownload(repo, channel, stable, beta)
	if _, err := n.host.ChatSend(ctx, plugin.ChatSendParams{
		Room:      m.Room,
		ReplyTo:   m.ID,
		Text:      text,
		Buttons:   buttons,
		ChatStyle: plugin.ChatStyle{Markdown: true, NoPreview: true},
	}); err != nil {
		return plugin.Result{}, err
	}
	return plugin.Result{}, nil
}

func parseDownloadChannel(arg string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(arg)) {
	case "":
		return "all", true
	case "stable", "正式", "正式版":
		return "stable", true
	case "beta", "pre", "prerelease", "测试", "测试版":
		return "beta", true
	default:
		return "", false
	}
}

func downloadReason(err error) string {
	for _, e := range []error{gh.ErrToken, gh.ErrLimit, gh.ErrOffline, gh.ErrAccess} {
		if errors.Is(err, e) {
			return e.Error()
		}
	}
	return "GitHub 没有给出结果"
}

func renderDownload(repo, channel string, stable, beta gh.Release) (string, [][]plugin.ChatButton) {
	type item struct {
		label string
		rel   gh.Release
	}
	var items []item
	switch channel {
	case "stable":
		items = []item{{label: "正式版", rel: stable}}
	case "beta":
		items = []item{{label: "测试版", rel: beta}}
	default:
		items = []item{{label: "正式版", rel: stable}, {label: "测试版", rel: beta}}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "**%s 下载**", plugin.EscapeChat(repo))
	var buttons [][]plugin.ChatButton
	for _, it := range items {
		if it.rel.Tag == "" {
			fmt.Fprintf(&b, "\n> 暂无%s", it.label)
			continue
		}
		tag, link := it.rel.ForChat(repo)
		fmt.Fprintf(&b, "\n> %s `%s` · [版本说明与下载](%s)", it.label, plugin.EscapeChat(tag), link)
		if tag != it.rel.Tag {
			continue
		}
		for _, asset := range packageAssets(it.rel.Assets) {
			label := shortAssetLabel(it.label, repo, it.rel.Tag, asset.Name)
			buttons = append(buttons, []plugin.ChatButton{{Text: label, URL: asset.URL}})
		}
	}
	return b.String(), buttons
}

func packageAssets(assets []gh.ReleaseAsset) []gh.ReleaseAsset {
	var out []gh.ReleaseAsset
	for _, a := range assets {
		if a.State != "" && a.State != "uploaded" {
			continue
		}
		if !strings.HasPrefix(a.URL, "https://") || !isPackageName(a.Name) {
			continue
		}
		out = append(out, a)
		if len(out) == maxDownloadAssets {
			break
		}
	}
	return out
}

func isPackageName(name string) bool {
	if name == "" || utf8.RuneCountInString(name) > 160 || strings.ContainsAny(name, "/\\") {
		return false
	}
	lower := strings.ToLower(name)
	for _, ext := range packageExts {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

// shortAssetLabel 去掉重复的仓库名和版本号前缀，避免按钮在 Telegram 里被截断成省略号。
func shortAssetLabel(channel, repo, tag, asset string) string {
	short := asset
	repoName := path.Base(repo)
	for _, prefix := range []string{repoName + "-", repoName + "_"} {
		if len(short) > len(prefix) && strings.EqualFold(short[:len(prefix)], prefix) {
			short = short[len(prefix):]
			break
		}
	}
	trimmedTag := strings.TrimPrefix(strings.TrimPrefix(tag, "v"), "V")
	for _, ver := range []string{tag, trimmedTag} {
		if ver == "" {
			continue
		}
		for _, sep := range []string{"-", "_"} {
			prefix := ver + sep
			if len(short) > len(prefix) && strings.EqualFold(short[:len(prefix)], prefix) {
				short = short[len(prefix):]
				break
			}
		}
	}
	if strings.TrimSpace(short) == "" || strings.HasPrefix(short, ".") {
		short = asset
	}
	return issue.Clip(channel+" · "+short, 56)
}
