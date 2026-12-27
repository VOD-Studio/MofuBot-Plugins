package board

type words struct {
	sources, check, disclosure, bili, direct, rss string
	start, intro, today, week, guide              string
	ok, failed, limited, limitHelp                string
	primary, backup, delayed, empty, offline      string
	busy, invalid                                 string
	failures                                      [3]string
	days                                          [7]string
}

func labels(lang string) *words {
	if w := translations[lang]; w != nil {
		return w
	}
	return translations["en"]
}

var translations = map[string]*words{
	"zh": {
		sources: "数据源检测", check: "检测并更新周表", disclosure: "检测动态时只查询示例 UID 946974，不读取个人关注。",
		bili: "B 站番剧排期", direct: "B 站公开动态", rss: "动态 · RSSHub",
		start: "本周放送计划", intro: "点击「检测并更新周表」获取本周的公开排期。个人追番和观看进度请在私聊中查看。",
		today: "查看今天的放送计划", week: "查看一周的放送计划", guide: "查看 UP 主动态和关注命令的用法",
		ok: "正常", failed: "不可用", limited: "访问受限", limitHelp: "B 站限制了匿名访问。稍后再试，或在插件设置中配置 RSSHub。",
		primary: "Bangumi 放送计划 · 北京时间。复制条目编号，在聊天中使用 /follow_anime #ID。",
		backup:  "Bangumi 不可用，仅显示 B 站番剧和国创排期（北京时间）。不提供追番 ID。",
		delayed: "延期", empty: "当天暂无可显示的排期。", offline: "两个排期来源都不可用。检查宿主网络后可重新检测，已有追番记录不受影响。",
		busy: "正在检测，请稍候。", invalid: "此操作不可用，请重新打开页面。",
		failures: [3]string{"检查宿主到 api.bgm.tv 的连接和 HTTPS_PROXY。", "检查能否直连 api.bilibili.com。", "检查动态源是否可访问；使用 RSSHub 时请核对实例地址与路由。"},
		days:     [7]string{"周一", "周二", "周三", "周四", "周五", "周六", "周日"},
	},
	"en": {
		sources: "Source checks", check: "Check and load schedule", disclosure: "The posts check uses sample UID 946974, never a personal follow list.",
		bili: "Bilibili schedule", direct: "Bilibili posts", rss: "Posts · RSSHub",
		start: "This week", intro: "Check the sources to load the public schedule. View your watchlist and progress in a private chat.",
		today: "View today’s schedule", week: "View this week’s schedule", guide: "See how to read posts and follow creators",
		ok: "OK", failed: "Unavailable", limited: "Restricted", limitHelp: "Bilibili restricted anonymous access. Try later or configure RSSHub in plugin settings.",
		primary: "Bangumi schedule · Beijing time. Use /follow_anime #ID in chat with the ID below a title.",
		backup:  "Bangumi is unavailable. Only Bilibili releases are shown, in Beijing time and without tracking IDs.",
		delayed: "Delayed", empty: "No releases to show for this date.", offline: "Neither schedule is available. Check the host network and try again. Watchlists are unaffected.",
		busy: "A check is already running.", invalid: "Action unavailable. Reopen this page.",
		failures: [3]string{"Check host access to api.bgm.tv and HTTPS_PROXY.", "Check direct access to api.bilibili.com.", "Check access to the posts feed and the RSSHub address and route if configured."},
		days:     [7]string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"},
	},
	"ja": {
		sources: "接続テスト", check: "確認して週間予定を更新", disclosure: "投稿の確認にはサンプル UID 946974 を使います。個人のフォローは読みません。",
		bili: "Bilibili の配信予定", direct: "Bilibili の公開投稿", rss: "投稿 · RSSHub",
		start: "今週の放送予定", intro: "接続テストで公開予定を取得します。個人の視聴リストと進捗は個別チャットで確認してください。",
		today: "今日の放送予定", week: "今週の放送予定", guide: "投稿の確認とフォローの使い方",
		ok: "正常", failed: "利用不可", limited: "制限中", limitHelp: "Bilibili が匿名アクセスを制限しています。後で再試行するか、プラグイン設定で RSSHub を指定してください。",
		primary: "Bangumi の放送予定（北京時間）。タイトルの下の番号を使い、チャットで /follow_anime #ID を送信します。",
		backup:  "Bangumi が利用できないため、Bilibili の配信予定のみ表示します（北京時間、登録用 ID なし）。",
		delayed: "延期", empty: "この日の予定はありません。", offline: "どちらの予定も取得できません。ホストの接続を確認してください。視聴リストには影響しません。",
		busy: "確認中です。", invalid: "この操作は使えません。ページを開き直してください。",
		failures: [3]string{"ホストから api.bgm.tv への接続と HTTPS_PROXY を確認してください。", "api.bilibili.com への直接接続を確認してください。", "投稿元への接続と、RSSHub を使用する場合はそのアドレスとルートを確認してください。"},
		days:     [7]string{"月", "火", "水", "木", "金", "土", "日"},
	},
}
