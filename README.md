<div align="center">

<a href="https://mofubot.xunrua.top/plugins.html"><img src="https://raw.githubusercontent.com/VOD-Studio/MofuBot/main/logo/icon-sticker.svg" width="100" alt="MofuBot"></a>

# MofuBot 官方插件

给聊天室添一份放送表，查查明天的天气，或者让莫芙算算还有多久下班。

[![CI](https://github.com/VOD-Studio/MofuBot-Plugins/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/VOD-Studio/MofuBot-Plugins/actions/workflows/ci.yml)
[![MIT](https://img.shields.io/github/license/VOD-Studio/MofuBot-Plugins)](LICENSE)

简体中文 · [English](README.en.md)

[安装](#安装) · [插件列表](#插件列表) · [下载 ZIP](https://github.com/VOD-Studio/MofuBot-Plugins/releases) · [写插件](CONTRIBUTING.md) · [MofuBot 主仓库](https://github.com/VOD-Studio/MofuBot)

</div>

## 安装

在已经部署好的 MofuBot 后台里操作。每个插件单独安装、单独更新，不用重新部署主程序。

1. 打开 **能力 → 插件 → 插件市场**，点 **填入官方目录**，再点 **保存目录**。
2. 找到想用的插件，点 **安装**。安装后默认停用，选好允许使用的人和聊天室，再启用。
3. 例如装了「万年历」，在允许的聊天室里发 `/日历 2027-02-06`，就能查这一天的农历和节日。直接发命令不调用模型。

如果没有「填入官方目录」按钮，把下面的地址单独占一行，粘贴到「更多插件目录」并保存：

```text
https://vod-studio.github.io/MofuBot-Plugins/index.json
```

> 插件和 MofuBot 使用同一个系统用户运行，能读取它的数据。只安装你信任的插件。发到群里的命令和回复，群里所有人都看得见。

## 插件列表

除了发命令，也可以直接问莫芙「这周三播什么番？」。模型能调用相应的只读工具，前提是你已经安装并启用了插件。

| 插件 | 在聊天里试试 | 能查到什么 |
| --- | --- | --- |
| [天气](plugins/weather) | `/天气 杭州，浙江` | 当地实况估算、未来三天预报和穿衣建议。免费接口仅限非商业用途 |
| [今日番剧](plugins/bangumi) | `/番剧 周三` | [Bangumi](https://bgm.tv/calendar) 的周播安排，不是各平台的上架时间 |
| [热榜](plugins/trending) | `/热榜 hn`、`/热榜 wiki` | [Hacker News](https://news.ycombinator.com/) 热门帖子或[中文维基百科](https://zh.wikipedia.org/) 浏览榜，各取前五条 |
| [订阅](plugins/rss) | `/订阅`、`/订阅 Go 博客` | 列出管理员设好的 RSS / Atom 来源，按名称读最近五篇，不主动推送 |
| [汇率](plugins/exchange) | `/汇率 100 USD CNY` | 按 [Frankfurter](https://frankfurter.dev/) 最新可用日期的参考价换算，不含手续费 |
| [万年历](plugins/calendar) | `/日历`、`/日历 2027-02-06` | 农历、节气、节日、调休和日期差，离线可用 |
| [摸鱼日历](plugins/slacking) | `/摸鱼` | 离下班、周末和假期还有多久。默认 18:00 下班，可以改，离线可用 |
| [每日一言](plugins/hitokoto) | `/一言` | 每天零点换一句。可在后台用竖线 `\|` 分隔自己的句子，离线可用 |

想装签到、投票、抽奖或百宝箱？它们[随主程序镜像提供](https://github.com/VOD-Studio/MofuBot/blob/main/docs/plugins.md#自带的插件)，在插件市场里直接安装就行。

## 配置和数据来源

- **天气**会把地点名称或编号发给 [Open-Meteo](https://open-meteo.com/en/terms)，地名数据来自 [GeoNames](https://www.geonames.org/)。汇率查询会发送币种。天气、汇率、番剧和热榜使用宿主的 `HTTPS_PROXY` 和 `NO_PROXY` 设置。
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

保存后在聊天里发 `/订阅 Go 博客`。

</details>

## 更新和反馈

有新版时，在原来的市场目录里点 **更新**，保留设置和数据。也可以下载 [Releases](https://github.com/VOD-Studio/MofuBot-Plugins/releases) 中的插件 ZIP，直接上传，不要选 GitHub 自动生成的源码包。每个 ZIP 同时支持 Linux 和 macOS 的 amd64、arm64。

遇到问题请[提交反馈](https://github.com/VOD-Studio/MofuBot-Plugins/issues/new/choose)，注明插件名和版本。安全问题请[私下报告](SECURITY.md)。想添加插件，请看[贡献指南](CONTRIBUTING.md)和[插件 SDK](https://github.com/VOD-Studio/MofuBot/blob/main/sdk/plugin/README.md)。
