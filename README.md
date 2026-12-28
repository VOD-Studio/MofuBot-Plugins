<div align="center">

<a href="https://mofubot.xunrua.top/plugins.html"><img src="https://raw.githubusercontent.com/VOD-Studio/MofuBot/main/logo/icon-sticker.svg" width="100" alt="MofuBot"></a>

# MofuBot 官方插件

查看本周放送表，记下自己看到第几集，或看看关注的 B 站 UP 主发了什么。

[![CI](https://github.com/VOD-Studio/MofuBot-Plugins/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/VOD-Studio/MofuBot-Plugins/actions/workflows/ci.yml)
[![MIT](https://img.shields.io/github/license/VOD-Studio/MofuBot-Plugins)](LICENSE)

简体中文 · [English](README.en.md)

[安装](#安装) · [插件列表](#插件列表) · [下载 ZIP](https://github.com/VOD-Studio/MofuBot-Plugins/releases) · [写插件](CONTRIBUTING.md) · [MofuBot 主仓库](https://github.com/VOD-Studio/MofuBot)

</div>

## 安装

在已经部署好的 MofuBot 后台里操作。每个插件单独安装、单独更新，不用重新部署主程序。

1. 打开 **能力 → 插件 → 插件市场**，点 **填入官方目录**，再点 **保存目录**。
2. 找到想用的插件，点 **安装**。安装后默认停用，选好允许使用的人和聊天室，再启用。
3. 例如装了「万年历」，在允许的聊天室里发 `/calendar 2027-02-06`，就能查这一天的农历和节日。直接发命令不调用模型。

如果没有「填入官方目录」按钮，把下面的地址单独占一行，粘贴到「更多插件目录」并保存：

```text
https://vod-studio.github.io/MofuBot-Plugins/index.json
```

> 插件和 MofuBot 使用同一个系统用户运行，能读取它的数据。只安装你信任的插件。发到群里的命令和回复，群里所有人都看得见。

## 插件列表

从 **2.0.0** 开始，官方扩展只注册英文命令，旧的中文命令别名已移除。表中列出了对应的新用法。仍可以用中文直接问莫芙「这周三播什么番？」或让它记下自己的观看进度。

| 插件 | 在聊天里试试 | 能做什么 |
| --- | --- | --- |
| [角色日常](plugins/rhythm) | 早上问「今天有什么打算？」，晚上问「后来怎么样了？」 | 让角色按当地作息、睡眠与感冒恢复阶段生活；在 MofuBot 0.2.27+ 联动群聊主动发言频率与动态语气。无需命令 |
| [GitHub](#github) | 回复一条消息发 `/issue` | 把群里的反馈连同图片和视频整理成 GitHub issue，套用仓库的模板，遮住隐私，在后台确认后提交。需要 MofuBot 0.2.35+ 和 Telegram 群 |
| [追番助手](#追番助手) | `/bangumi wed`、`/watchlist`、`/bili 946974` | 查看番剧放送表、管理我的追番、关注 B 站公开动态，并可在授权后定时主动推送新动态 |
| [梗百科](plugins/meme) | 直接说「奇变偶不变」或 `/meme 四川芬达` | 直接接常见暗号、分聊天室记住管理员教的本群暗号、群聊旁听自然感知暗号，也可查梗百科解释 |
| [每日签到](plugins/checkin) | `/checkin`、`/rank`、`/stamps` | 每日签到攒积分、查群内积分榜与月度签到日历，离线可用 |
| [群管理](#群管理) | `/report`、`/ban`、`/mute 2h`、`/kick`、`/pardon` | 管 Telegram 群：拦广告、验证新人、收举报，处罚都有记录，可以撤销。刚装上时只记录，不动手。需要 MofuBot 0.2.35+ |
| [聊天室投票](plugins/poll) | `/poll`、`/vote`、`/endpoll` | 在聊天室里发起选项投票、计票并公布结果，离线可用 |
| [群内抽奖](plugins/raffle) | `/raffle`、`/join`、`/pickwinner` | 发起群内抽奖活动、登记领号并随机抽出中奖者，离线可用 |
| [猜标题问答](plugins/quiz) | `/quiz`、`/answer` | 从本站公开内容出题猜标题并抢答 |
| [图文卡片](plugins/cards) | `/card 标题 \| 正文` | 把一段文字生成适合分享的卡片图片，离线可用 |
| [站内内容发现](plugins/discover) | `/latest`、`/random`、`/discover` | 查看本站最近更新、随机挑一条或按主题查找公开内容 |
| [天气](plugins/weather) | `/weather 杭州，浙江` | 当地实况估算、未来三天预报和穿衣建议。免费接口仅限非商业用途 |
| [热榜](plugins/trending) | `/trending hn`、`/trending wiki` | [Hacker News](https://news.ycombinator.com/) 热门帖子或[中文维基百科](https://zh.wikipedia.org/) 浏览榜，各取前五条 |
| [订阅](plugins/rss) | `/rss`、`/rss Go 博客` | 列出管理员设好的 RSS / Atom 来源，按名称读最近五篇，不主动推送 |
| [汇率](plugins/exchange) | `/exchange 100 USD CNY` | 按 [Frankfurter](https://frankfurter.dev/) 最新可用日期的参考价换算，不含手续费 |
| [万年历](plugins/calendar) | `/calendar`、`/calendar 2027-02-06` | 农历、节气、节日、调休和日期差，离线可用 |
| [摸鱼日历](plugins/slacking) | `/slacking` | 离下班、周末和假期还有多久。默认 18:00 下班，可以改，离线可用 |
| [每日一言](plugins/hitokoto) | `/hitokoto` | 每天零点换一句。可在后台用竖线 `\|` 分隔自己的句子，离线可用 |

示例插件「百宝箱」（`toolbox`）仍[随主程序镜像提供](https://github.com/VOD-Studio/MofuBot/blob/main/docs/plugins.md#自带的插件)；此前通过自带插件安装的签到、投票、抽奖、问答、抽签、发现和梗百科，在 MofuBot 0.2.31+ 中可以直接从官方目录无损升级并保留原有数据。

## GitHub

群友说的问题，回复一下就能整理成 issue，不用再去 GitHub 上重新填一遍。需要 MofuBot 0.2.35 或更新版本，机器人要能看到群里的消息（在 @BotFather 里关掉隐私模式，或把它设为群管理员）。

**第一次使用**

1. 在插件的“设置”里填 GitHub 令牌。经典令牌勾 `public_repo`，私有仓库勾 `repo`；细粒度令牌给要用的仓库开 Issues 和 Contents 的读写。issue 会以这个账号的名义发出，建议用专门的机器人账号。
2. 打开“插件应用 → GitHub → 仓库和群”，添加仓库，再选哪个群用哪个仓库。没有选仓库的群不能用。

**在群里**

| 想做什么 | 怎么做 |
| --- | --- |
| 整理一条反馈 | 回复那条消息发 `/issue`，会带上前后 10 分钟里有关的话、图片、视频和日志文件 |
| 整理一段时间 | `/issue 30m`、`/issue 2h` 或 `/issue 14:00-14:30`，最长 24 小时 |
| 直接写 | `/issue 切换网络后断开`，也可以写在图片的说明里 |
| 群里有几个仓库 | `/issue 仓库名`，不写时用第一个 |
| 补充缺的信息 | 直接回复机器人那条消息，文字和图片都收 |
| 看 issue | `/issues` 列出开放中的，`/issues 关键词` 按标题找，`/issues 12` 看 #12。也可以直接问机器人“这个问题有人反馈过吗” |
| 问文档 | `/docs 怎么导入订阅`，或回复一条提问发 `/docs`，也可以直接问机器人。回答会附上出处 |
| 评论、关闭、重新打开 | 群管理员回复 #12 那条消息来评论，确认后发表；关闭和重新打开点按钮。可以在后台关掉 |

**提交之前**

- 读取仓库的 issue 表单或 Markdown 模板，按栏目填好，贴上模板的标签。缺必填项时在群里问反馈的人，最多问 3 次。没有人说过的版本号和型号不会填。
- 不收转发消息。是否交给模型整理、是否愿意公开分开询问。可以跳过模型，由管理员手动整理。补充材料要重新确认；拒绝公开的内容会移除。仓库从私有转为公开时必须重新授权和审核，旧草稿不能确认授权来源时要重新发 `/issue`。
- 文字中的订阅链接、节点、密钥、公网 IP、邮箱、手机号和名字会先遮住。画面里的字和二维码不会打码，视频只预览封面，WebM 会保留原文件及可能的定位等元数据。图片、视频默认不上传，由管理员看过原件后逐件勾选。
- 标题相近的 issue 会列出来，可以补充到已有的那个下面。
- 像安全漏洞的会先拦住，并给出仓库里私下报告的地方。
- 管理员确认后先上传附件，再发表 issue 或评论。即使发表失败，已上传的附件也可能留在 GitHub，插件不能撤回。重试前先看每个附件的状态；网络中断后会先核对提交结果。

**有进展时**：允许“定时任务”后，每 10 分钟查看已提交的 issue。维护者回复、关闭或重新打开时提醒反馈人。只有 issue 已标为完成、之后的正式版说明明确写到修复该问题时，才推送修复版本。反馈人可以点“不再提醒”。解除群绑定、反馈人退群或提交满 180 天后停止提醒。

**群更新日志**：以 ArkClash 为例，在「仓库和群」添加 `VOD-Studio/ArkClash`，授予插件定时任务权限，进入「通知」选择目标群和仓库，勾选「正式版更新日志」并保存。测试版可按群单独订阅。插件每 5 分钟检查一次 GitHub Releases，仅推送订阅后发布的版本，消息包含版本号、更新内容、升级说明和发布页链接，不含草稿和折叠的技术明细。如果同一群已启用仓库的 Telegram 发布通知，请只保留一种推送方式。

**其他通知**：每个群或私聊可分别订阅新 issue、新 PR、主分支检查失败和恢复。只有已收到提交回执的原群会跳过同一条新 issue。每日简报汇总前一天的动态。发送失败后只补发未送达的部分，取消订阅会清除待发通知。检查持续失败时只提醒一次，恢复后再提醒。私有仓库需要 Actions 只读权限；没有该权限时其他通知照常发送。

**文档问答**：资料来自仓库的 Markdown 文件、Wiki 和最近 20 个版本的发布说明。答不出依据时只列出最接近的几处。一小时后有人再问时在后台更新，只下载变过的文件。公开仓库默认开启。私有仓库要在“文档问答”页按群授权，群内所有成员都能提问。仓库从公开转为私有、升级前只有整仓授权，或群解绑后重新绑定，都要重新授权。Wiki 只读公开仓库里从首页或侧栏可达的页面。

**会发送什么**：整理 issue 时，经本人同意后，模型可收到遮过的文字、日志片段和最多 4 张预览图。问文档时，问题和有权查阅的相关片段可能发给模型。获得公开授权后才会用草稿标题关键词在 GitHub 搜索相似问题。确认提交的标题、正文和勾选的附件会发到 GitHub。草稿保存在本机，提交或放弃后清理原话和媒体，未提交的草稿 30 天后删除。

**限制**：Telegram 只让机器人下载 20 MB 以内的文件。GitHub 的图片最大 10 MB；视频最大 10 MB，付费方案的仓库 100 MB。上传图片用的是 [GitHub CLI `--attach`](https://docs.github.com/en/github-cli/github-cli/attaching-files-with-github-cli) 的同一个接口，GitHub 没有公开它的文档，也不能删除传上去的文件。不支持 GitHub Enterprise Server。

## 追番助手

已经装过「今日番剧」的用户直接更新 [bangumi](plugins/bangumi)，不需要再装其他插件。个人记录按网站和说话人保存在本机，不修改 Bangumi 或 B 站账号。群内查询的结果所有成员都能看到。

**后台放送表与健康检查**：追番助手 2.2.0 需要 MofuBot 0.2.16 或更新版本。启用后在侧栏「插件带来的页面 → 番剧放送表」（手机在「更多」）点「检测并更新周表」，即可切换星期；在 MofuBot 0.2.30+ 还会向后台诊断报告数据源健康状态。检测会访问 Bangumi 和 B 站排期，并用示例 UID `946974` 检查当前动态源（B 站或配置的 RSSHub）。页面显示上次检测的时间和结果，不读取个人追番、关注或未读记录。仅打开页面或切换星期不联网。

| 想做什么 | 命令 |
| --- | --- |
| 查看[放送计划](https://bgm.tv/calendar) | `/bangumi` 默认今天；可用 `today`、`tomorrow`、`yesterday`、`mon` 到 `sun` 或 `week`。例如 `/bangumi week 2` 看第二页。日期按北京时间，计划不代表平台已上线 |
| 找番、加入追番 | `/bangumi_search 葬送的芙莉莲`，再发 `/follow_anime #400602`。也可用 `/follow_anime 片名`，同名时按提示选择 ID |
| 记录进度 | `/watch_progress #400602 8` 记为已看 8 集；只有一部在追时可省略 ID。`/watch_detail #400602` 查看后续正片排期 |
| 看个人列表 | `/watchlist`，可加 `watching`、`paused`、`finished`、`dropped` 和页码。每人最多保存 100 部 |
| 只查在追番剧的放送日 | `/watch_calendar` 默认本周，也可以用 `/watch_calendar today`、`/watch_calendar fri` |
| 管理状态 | `/watch_pause #400602` 暂停，`/watch_resume #400602` 继续，`/watch_finish #400602` 看完，`/watch_drop #400602` 弃番保留记录，`/watch_remove #400602` 删除记录 |
| 看 UP 主的近期公开动态 | `/bili` 看用法，`/bili 946974` 按发布时间显示最近五条 |
| 在插件内关注 UP 主 | `/bili_follow 946974`、`/bili_list`、`/bili_unfollow 946974`。每人最多关注 8 位，首次关注不把历史动态当作新增；在 MofuBot 0.2.28+ 授予可选的定时与通知权限后，会自动订阅新动态推送 |
| 查看新增动态 | `/bili_updates` 查全部关注，或 `/bili_updates 946974` 查一位。每位每次最多显示 3 条并标为已读，重复查询可继续看。未开启主动推送时可随时手动拉取 |

Bangumi 无法访问时，`/bangumi` 会注明原因，改为直连 B 站的公开番剧和国创时间表。它只涵盖 B 站排期，不提供 Bangumi 条目 ID，也不用于匹配个人追番。若需恢复完整周表和搜索，请在运行 MofuBot 的机器或容器内检查 `https://api.bgm.tv/calendar` 能否访问，必要时为 MofuBot 设置 `HTTPS_PROXY` 并重启。

搜索和追番会把关键词或条目 ID 发给 Bangumi；查看分集时还会发送已看集数作为偏移量。B 站动态只直连公开 HTTPS 接口，发送 UP 主 UID，不使用登录凭据。匿名访问可能被限流；管理员可选填受信任的公网 `rsshub_base_url`，改为向该实例请求 `/bilibili/user/dynamic/<UID>`。仅使用有权访问的公开数据源，不在地址里放密钥。两种动态来源均不走代理。

## 群管理

只管 Telegram 群，需要 MofuBot 0.2.35 或更新版本。

1. 在 Telegram 里把机器人设为群管理员，打开「删除消息」和「封禁用户」。在 MofuBot 后台打开这个账号的「在群里说话」，不然看不到群里的消息。
2. 安装并启用插件，使用范围要包括这个群。每个管理员先私聊机器人说一句话，才收得到举报。
3. 打开「插件应用 → 群管理」看几天记录。**试运行**只记录自动规则会如何处理，不因广告或验证超时处罚成员。没有误伤，再到「规则」里点「正式开始」。

| 功能 | 怎么做 |
| --- | --- |
| 认广告 | 看消息、名字、转发、引用、网址、按钮、投票和名片，也认得拆开写的词、长得像的字母、图片里的二维码和改成广告的消息。几处都可疑才算，只提到一个词的不算 |
| 不检查谁 | 群主、管理员、你放行的人，以及来了 7 天、说过 20 句的老成员。GitHub 等常用网址默认放行 |
| 怎么罚 | 第一次删消息，第二次禁言 1 天，第三次一直禁言，等管理员决定要不要封禁。都可以改 |
| 验证新人 | 默认关闭。打开后，新人 5 分钟内点一下按钮才能说话，没点的移出群，还能再进来 |
| 举报 | 回复一条消息发 `/report`，机器人会告诉你是否送到管理员私聊；同一条消息不会反复通知 |
| 管理员的命令 | 回复一条消息，或写上 `@用户名`：`/mute 2h`、`/ban`、`/ban 7d`、`/kick`、`/pardon`（解除禁言和封禁） |

用户名无法核实时，请回复原消息。解除处罚还可以用回执或后台记录中的编号，例如 `/pardon telegram:123456`。解除禁言和解除封禁分别确认；只成功一项时，按提示重试未完成的操作。

**封禁会让对方在群里说过的话全部消失，撤销以后也回不来**，这是 Telegram 的规则，所以默认不自动封禁。删掉的消息也找不回来，撤销只能解除禁言和封禁。

记录里保存对方的名字和消息的前 300 字，90 天后删掉。插件不联网。授予「用模型」权限后，才会把不熟的人发的图片交给后台配置的看图模型读字，每个群每天最多 50 张，会花钱；没有这个权限时只在本机认二维码。二维码用 [gozxing](https://github.com/makiuchi-d/gozxing) 识别。

## 配置和数据来源

**角色日常**默认用上海时区和普通作息，可切换早睡或夜猫子；感冒选 `auto` 偶尔发生，`off` 关闭，或填当地起始日期（如 `2026-12-01`）：第一天嗓子不舒服，第二天休息，第三天恢复，第四天照常。在 MofuBot 0.2.27+ 上通过状态协议在睡眠和感冒期间向宿主提供低活跃建议和语音演绎线索（不拦截私聊、明确 @ 或管理员操作）；在旧版宿主上自动退化为纯对话背景。按站点和人设 ID 惰性推算，不读取聊天历史，不联网，不需要独立页面。

- **天气**会把地点名称或编号发给 [Open-Meteo](https://open-meteo.com/en/terms)，地名数据来自 [GeoNames](https://www.geonames.org/)。汇率查询会发送币种。天气、汇率、Bangumi 和热榜使用宿主的 `HTTPS_PROXY` 和 `NO_PROXY` 设置。B 站排期和动态源始终直连。
- **日期**按北京时间计算，天气按查询地时间，维基榜按 UTC 统计。万年历和摸鱼日历使用 [lunar-go](https://github.com/6tail/lunar-go)，支持 1901–2099 年，中国大陆调休数据覆盖 2002–2027 年。
- **订阅**默认有 Go 博客和 GitHub 更新日志。只直连管理员指定的公开 HTTPS 地址，不走代理，也不接受聊天里临时发来的网址。

<details>
<summary>如何换成自己的订阅源？</summary>

在「订阅」的设置里编辑「订阅源白名单」。最多 12 个来源，名称不能重复；填 `[]` 可以清空。不要在地址里放私人令牌。

```json
[
  { "name": "Go 博客", "url": "https://go.dev/blog/feed.atom" }
]
```

保存后在聊天里发 `/rss Go 博客`。

</details>

## 更新和反馈

插件名称用英文，说明跟着后台的语言走。有新版时，在插件的“版本”里更新，也可以换回旧版，设置和数据都保留。也可以下载 [Releases](https://github.com/VOD-Studio/MofuBot-Plugins/releases) 中的插件 ZIP，直接上传，不要选 GitHub 自动生成的源码包。每个 ZIP 同时支持 Linux 和 macOS 的 amd64、arm64。

遇到问题请[提交反馈](https://github.com/VOD-Studio/MofuBot-Plugins/issues/new/choose)，注明插件名和版本。安全问题请[私下报告](SECURITY.md)。想添加插件，请看[贡献指南](CONTRIBUTING.md)和[插件 SDK](https://github.com/VOD-Studio/MofuBot/blob/main/sdk/plugin/README.md)。
