<div align="center">

<a href="https://mofubot.xunrua.top/plugins"><img src="https://raw.githubusercontent.com/VOD-Studio/MofuBot/main/logo/icon-sticker.svg" width="108" alt="MofuBot"></a>

# MofuBot 官方插件

**给莫芙装上更多好玩又趁手的新技能！**

从聊天工具、社区互动、番剧追踪、群管理，到能在群里一起开局的小游戏与交互应用——装什么、什么时候更新，都不用重装主程序。

[![CI](https://github.com/VOD-Studio/MofuBot-Plugins/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/VOD-Studio/MofuBot-Plugins/actions/workflows/ci.yml)
[![官方目录](https://img.shields.io/badge/catalog-index.json-5fb2fb)](https://vod-studio.github.io/MofuBot-Plugins/index.json)
[![MIT](https://img.shields.io/github/license/VOD-Studio/MofuBot-Plugins)](LICENSE)

简体中文 · [English](README.en.md)

[逛逛插件商店](https://mofubot.xunrua.top/plugins) · [30 秒接入](#30-秒接入官方目录) · [能装什么](#能给莫芙装什么) · [写插件 / 小游戏](#开发插件与小游戏) · [MofuBot 主仓库](https://github.com/VOD-Studio/MofuBot)

</div>

## 去哪儿挑插件？

插件数量一直在长，这份主页不再手工堆砌长清单，去最顺手的地方挑就好：

- **[官网插件商店](https://mofubot.xunrua.top/plugins)**：按分类逛、关键词直搜、复制示例命令，实时同步官方目录。
- **MofuBot 后台「能力 → 插件 → 市场」**：一眼看清权限说明、适用渠道标签、历史版本与更新日志，一键安装或无损回退。
- **[`plugins/`](plugins/) 目录**：每个插件独立成文件夹，详细玩法、配置项和数据来源都留在各自目录下的 `README.md`；在市场里点「主页」即可直达。

## 能给莫芙装什么

| 玩法方向 | 装上之后能做什么 |
| --- | --- |
| **命令与工具** | 发 `/命令` 零模型开销直接拿结果，也能在自然聊天里让莫芙自己判断何时调用工具 |
| **互动应用与小游戏** | 常规看板与配置用原生组件树（`ui.tree/1`），小游戏、画板等自绘互动应用用独立前端（`ui.app/1`），支持在网站聊天室与挂件里一起玩 |
| **渠道精准适配** | 通过 `channels` 声明限定适用渠道（如仅限 Telegram 或网站），不匹配的渠道自动跳过、互不打扰 |
| **状态、定时与提醒** | 给角色加上作息与日常节奏，或在授予可选权限后按计划巡检并主动推送新动态 |

> 从 **2.0.0** 起，官方插件统一注册小写英文斜杠命令；平时聊天仍然可以直接用中文吩咐莫芙去调用。

## 30 秒接入官方目录

在已经部署好的 MofuBot 后台里完成，每个插件独立安装、独立升级：

1. 打开 **能力 → 插件 → 市场**，在「插件目录」里点 **管理 → 填入官方目录 → 保存**。
2. 挑一个想用的插件点 **安装**，先核对权限说明与适用渠道。
3. 新装插件默认停用——在「设置」里配好参数和「谁可以用」，再打开开关就能开工。

如果使用的是较早版本的后台，把下面这行地址粘贴到插件目录里保存即可：

```text
https://vod-studio.github.io/MofuBot-Plugins/index.json
```

> **安全提醒**：插件与 MofuBot 使用同一个系统用户运行，不是操作系统沙箱，只安装你信任的来源。群聊中的命令与回复对群内所有成员可见。

## 开发插件与小游戏

本仓库与主仓库分工明确，放对地方开发和发版才省心：

| 仓库 | 放什么 |
| --- | --- |
| **[MofuBot-Plugins](.)（本仓库）** | 所有官方可安装插件——包括聊天工具、平台集成、管理面板以及互动应用 / **小游戏**，统一按 `plugins/<id>/` 规范组织并独立发版 |
| **[MofuBot 主仓库](https://github.com/VOD-Studio/MofuBot)** | 宿主服务端、接入协议、插件 SDK、后台/挂件运行时，以及极简参考样例（`examples/plugin-toolbox` 与 `examples/plugin-screens`） |

准备动手？顺着这几份文档很快就能跑起来：

- 目录结构、命名、渠道声明、`ui.tree/1` / `ui.app/1` 打包与发版流程：看 [**贡献指南**](CONTRIBUTING.md) 与 [**仓库约定 (AGENTS.md)**](AGENTS.md)
- 完整通信协议、Go SDK、组件树与独立前端接口：看 [**MofuBot 插件 SDK 文档**](https://github.com/VOD-Studio/MofuBot/blob/main/sdk/plugin/README.md)
- 编辑器自动补全与 AI 辅助校验：在 `plugin.json` 里引用 [**plugin.schema.json**](https://github.com/VOD-Studio/MofuBot/blob/main/sdk/plugin/plugin.schema.json)

## 更新、校验与反馈

- **版本与回退**：在后台插件的「版本」页即可一键升级或换回旧版，配置与数据自动保留。离线安装请从 [Releases](https://github.com/VOD-Studio/MofuBot-Plugins/releases) 下载插件 ZIP（内含 Linux / macOS 的 amd64 与 arm64 可执行文件），不要选 GitHub 自动生成的源码包。
- **验证来源**：官方目录与新版本安装包均带 GitHub 构建证明，可用 `gh attestation verify` 核验来源（详见 [CONTRIBUTING.md](CONTRIBUTING.md#发布与恢复)）。
- **提建议或报 Bug**：欢迎开 [Issue](https://github.com/VOD-Studio/MofuBot-Plugins/issues/new/choose) 注明插件名与版本号；安全漏洞请走 [私密报告](SECURITY.md)。
