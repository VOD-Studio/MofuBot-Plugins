// Package board 是后台页面：待提交的草稿、仓库和群的设置。
package board

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/VOD-Studio/mofubot/sdk/plugin"

	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/gh"
	"github.com/VOD-Studio/mofubot-plugins/plugins/github/internal/issue"
)

// lang 是界面的语言。
type lang string

// t 按语言挑一种写法。
func (l lang) t(zh, en, ja string) string {
	switch l {
	case "en":
		return en
	case "ja":
		return ja
	}
	return zh
}

func (l lang) when(at time.Time, zone *time.Location) string {
	return at.In(zone).Format(l.t("1 月 2 日 15:04", "Jan 2, 15:04", "1月2日 15:04"))
}

// fail 把错误写成看的人知道怎么办的一句话。
func (l lang) fail(err error) string {
	var e *gh.Error
	switch {
	case errors.Is(err, gh.ErrToken):
		return l.t("GitHub 令牌无效或已过期，请到插件设置里换一个", "The GitHub token is invalid or has expired. Replace it in the plugin settings", "GitHub のトークンが無効か期限切れです。プラグインの設定で入れ直してください")
	case errors.Is(err, gh.ErrAccess):
		return l.t("找不到仓库，或令牌没有权限", "The repository was not found, or the token has no access to it", "リポジトリが見つからないか、トークンに権限がありません")
	case errors.Is(err, gh.ErrLimit):
		return l.t("GitHub 限制了请求次数，请稍后再试", "GitHub is limiting requests. Try again later", "GitHub のリクエスト制限中です。しばらくしてから試してください")
	case errors.Is(err, gh.ErrOffline):
		return l.t("暂时连不上 GitHub", "Can't reach GitHub right now", "GitHub に接続できません")
	case errors.Is(err, issue.ErrToken):
		return l.t("还没有填 GitHub 令牌，请先到插件设置里填写", "No GitHub token yet. Add one in the plugin settings first", "GitHub のトークンが未設定です。先にプラグインの設定で入力してください")
	case errors.Is(err, issue.ErrMissing):
		return l.t("还有必填的栏目没填", "Some required fields are empty", "必須の項目が残っています")
	case errors.Is(err, issue.ErrPrivate):
		return l.t("这像是安全问题，先确认能不能公开", "This looks like a security problem. Check whether it can be public first", "セキュリティの問題のようです。公開してよいか先に確認してください")
	case errors.Is(err, issue.ErrConsent):
		return l.t("还有人没同意公开，等他回答，或去掉他说的话", "Someone hasn't agreed yet. Wait for them, or remove what they said", "まだ同意していない人がいます。返事を待つか、その人の発言を外してください")
	case errors.Is(err, issue.ErrStale):
		return l.t("草稿变了，请查看最新内容并重新审核", "The draft changed. Review the latest version before trying again", "下書きが変更されました。最新版を確認してからやり直してください")
	case errors.Is(err, issue.ErrLegacy):
		return l.t("旧草稿无法验证材料来源和授权，请在群里重新发 /issue", "The source and permissions of an older draft can't be verified. Use /issue again in the chat", "以前の下書きは資料の出所と同意を確認できません。グループで /issue を使い直してください")
	case errors.Is(err, issue.ErrBusy):
		return l.t("正在处理，稍等一下", "Still working on it. Wait a moment", "処理中です。少しお待ちください")
	case errors.Is(err, issue.ErrGone):
		return l.t("这份草稿已经不在了", "This draft no longer exists", "この下書きはもうありません")
	case errors.Is(err, issue.ErrClosed):
		return l.t("这份草稿已经提交或放弃了", "This draft was already posted or dropped", "この下書きは送信済みか破棄済みです")
	case errors.As(err, &e):
		return l.t("GitHub 拒绝了：", "GitHub refused: ", "GitHub に拒否されました：") + e.Message
	}
	return err.Error()
}

func size(n int) string {
	if n >= 1<<20 {
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%d KB", max(n>>10, 1))
}

// original 是群里那条消息的网址，现在只认 Telegram 的超级群，群里的人才打得开。
func original(r plugin.RoomRef, message string) string {
	id := r.RoomID[strings.LastIndex(r.RoomID, ":")+1:]
	chat, _, _ := strings.Cut(id, "/")
	chat, ok := strings.CutPrefix(chat, "-100")
	if !ok || strings.Trim(chat, "0123456789") != "" || strings.Trim(message, "0123456789") != "" {
		return ""
	}
	return "https://t.me/c/" + chat + "/" + message
}
