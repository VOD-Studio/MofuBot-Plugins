# MofuBot 官方扩展

[MofuBot](https://github.com/VOD-Studio/MofuBot) 是可以自己部署的网站智能助手。这个仓库维护按需安装的扩展。各插件单独发版，更新插件不需要重新部署 MofuBot。随主程序镜像提供的插件仍在[主仓库](https://github.com/VOD-Studio/MofuBot/tree/main/plugins)维护。

[![CI](https://github.com/VOD-Studio/MofuBot-Plugins/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/VOD-Studio/MofuBot-Plugins/actions/workflows/ci.yml) · [安装包](https://github.com/VOD-Studio/MofuBot-Plugins/releases) · [编写插件](https://github.com/VOD-Studio/MofuBot/blob/main/sdk/plugin/README.md) · [报告安全问题](SECURITY.md)

## 安装

在 MofuBot 的「能力 → 插件 → 插件市场」里，把下面的地址填到「更多插件目录」，保存后选择插件安装。安装后默认停用，设置好允许使用的人和聊天室再启用。可以随时在市场里更新，也可以从 Releases 下载 zip 上传。

```text
https://vod-studio.github.io/MofuBot-Plugins/index.json
```

插件与宿主使用同一个系统用户，不是沙箱。只安装可信的包。使用插件协议 1，按 MofuBot v0.2.7 验证；每个 zip 同时支持 Linux 和 macOS 的 amd64、arm64。聊天室里的命令和回复对全群可见。

## 有哪些插件

每个插件都能直接发命令，也可以让模型调用只读工具。命令本身不需要生成模型。所有时间均按北京时间计算，天气按查询地点，维基榜的统计日期按 UTC。

| 插件 | 试一试 | 数据来源和限制 |
| --- | --- | --- |
| [天气](plugins/weather) | `/天气 杭州，浙江`、`/weather 北京` | 城市名或地点编号会发给 [Open-Meteo](https://open-meteo.com/) 查询，地名来自 [GeoNames](https://www.geonames.org/)。实况为模型估算。免费接口[限非商业用途并有调用额度](https://open-meteo.com/en/terms) |
| [万年历](plugins/calendar) | `/日历`、`/calendar 2027-02-06` | 离线查询公历、农历、节气、节日、调休与日期差。支持 1901–2099 年 |
| [订阅](plugins/rss) | `/订阅` 列出来源，`/rss Go 博客` 看最近五篇 | 访问管理员填写的公开 RSS 或 Atom 地址，不接受用户临时网址，不主动推送 |
| [今日番剧](plugins/bangumi) | `/番剧`、`/bangumi 周三` | 使用 [Bangumi 放送日历](https://bgm.tv/calendar)；日期为周播安排，不代表各地区实际上架时间 |
| [热榜](plugins/trending) | `/热榜`、`/trending hn`、`/trending wiki` | [Hacker News](https://news.ycombinator.com/) 和[中文维基百科](https://zh.wikipedia.org/)浏览榜分别列出，各取最多五条 |
| [汇率](plugins/exchange) | `/汇率 100 USD CNY` | 币种发给 [Frankfurter](https://frankfurter.dev/)，按最新可用日期换算。参考价不含手续费，不是实时成交价 |
| [摸鱼日历](plugins/slacking) | `/摸鱼`、`/slacking` | 离线计算下班、周末和假期倒计时。下班时间默认 18:00，可在后台调整 |
| [每日一言](plugins/hitokoto) | `/一言`、`/hitokoto` | 本地短句，北京时间零点换一句。可用竖线分隔自定义内容 |

天气、汇率、番剧和热榜的固定接口遵循 MofuBot 进程的 `HTTPS_PROXY` 和 `NO_PROXY`。订阅源地址可由管理员填写，因此只允许直连，初次连接和重定向都会检查目标是否为公网地址。

日历与摸鱼日历使用 [lunar-go](https://github.com/6tail/lunar-go)，目前中国大陆调休数据覆盖 2002–2027 年。节假日安排以正式公告为准。

订阅默认提供 Go 博客和 GitHub 更新日志。要更换，编辑「订阅源白名单」，最多 12 个名称不重复的公开 HTTPS 地址。不要填写含私人令牌的地址，列表对获准使用插件的人开放。例如：

```json
[{"name":"Go 博客","url":"https://go.dev/blog/feed.atom"}]
```

## 开发与发版

使用 `go.mod` 指定的 Go 版本、Git、Bash、jq、ShellCheck、unzip 和 shasum。只依赖发布的 [Go 插件 SDK](https://github.com/VOD-Studio/MofuBot/tree/main/sdk/plugin)，无需在旁边检出宿主。

```sh
make test     # 运行测试和竞态检查
make package  # 构建全部 zip、SHA256SUMS 和本地目录预览，输出到 dist/
make ci       # 检查代码和测试，只打包未发布版本，预览中也只列本次构建的包
```

新增插件放在 `plugins/<id>/`，目录名与 `plugin.json` 的 `id` 相同。提交前提高所改插件的三段数字版本号。修改公共包或依赖时，也要给受影响的插件升版。不要复用已发布的版本。

从 `main` 拉分支，按 `feat(weather): 支持按地区查天气` 的形式写提交和 PR 标题。PR 与 `main` 同步、通过 `CI OK`、解决评审讨论后用合并提交合入。CI 用相同的命令构建安装包，并在本机架构启动每个插件验证初始化。

合并后由 GitHub Actions 从已验证的产物创建 `<id>/v<版本>` 的 Release 草稿，核对 GitHub 收到的 SHA-256 后发布。所有上架版本都有可用安装包时，才将完整目录发布到 GitHub Pages。发布中断可重跑原工作流，不要移动标签或替换已发布的包。

管理员可以运行 `sh scripts/github-settings.sh` 恢复分支和发布标签保护、合并方式、Actions 权限与安全扫描。脚本仅用于本仓库。GitHub 的不可变发布只保护启用后新发布的版本，不追溯首批 1.0.0 安装包。发现问题请发新版本，不替换历史附件。
