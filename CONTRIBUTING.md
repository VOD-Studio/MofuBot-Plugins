# 参与开发

这里维护所有可以从市场独立安装的官方插件（包括聊天工具、平台集成、管理面板以及互动应用 / 小游戏）。修改宿主、插件协议、SDK 或随镜像提供的参考样例，请到 [MofuBot](https://github.com/VOD-Studio/MofuBot) 提交。

## 开发一个插件

1. 从 `main` 拉分支。使用 `go.mod` 指定的 Go 版本，准备 Git、Make、Bash、jq、ShellCheck、unzip 和 shasum。仓库依赖已发布的 [Go 插件 SDK](https://github.com/VOD-Studio/MofuBot/blob/main/sdk/plugin/README.md)，无需检出主程序。
2. 按下方规范在 `plugins/<id>/` 内开发。目录名和清单的 `id` 必须一致。在 `plugins/<id>/README.md` 写清用法、命令、配置、联网时会发送的数据和数据源的使用条件（**无需修改仓库根 README**）。
3. 提高受影响插件的 `major.minor.patch` 版本。例如修改 `internal/dates` 时，万年历和摸鱼日历都要升版。升级 `go.mod` 中的外部模块（包括 MofuBot 插件 SDK）时，只有功能变化或安全修复确实影响到的插件才需要升版，不要给未改动插件批量刷补丁版本。只改测试、文档或交付流程不需要给插件升版。
4. 提交和 PR 标题采用 Conventional Commits 格式，例如 `feat(weather): 支持分区域天气预报`。同步最新 `main`、通过 `CI OK` 并解决评审讨论后，普通 PR 使用 **Create a merge commit** 合入，保留各次提交。只有下方的发布清单 PR 使用压缩合并。

## 目录规范与依赖

**按用户安装什么来划分插件，按哪些代码会一起变化来划分 Go 包。** 同一套工作流用一个插件 ID、一份清单和一个版本；仅在用户需要独立安装、授权或更新时才另建插件。所有官方互动应用和小游戏插件也都放在 `plugins/<id>/` 下，不放进 MofuBot 主仓库。

```text
plugins/<id>/
├── plugin.json             # 清单：含 locales(zh/ja)、icon、network、channels、ui、permissions
├── capabilities.json       # 由 make capabilities 生成
├── notes.json              # 每个版本改了什么（含 en/zh/ja 摘要与 details）
├── README.md               # 该插件自己的说明文档（市场「主页」直达此目录）
├── main.go                 # 进程入口，装配依赖、初始化、Serve
├── internal/
│   ├── <业务包>/           # 命令和工具、业务规则、数据源、同包测试
│   └── <另一业务包>/       # 有独立职责时再拆
└── web/                    # 可选：ui.app/1 独立前端（如小游戏、画板）的静态资源，自动打包进 ZIP
```

- **单一功能**：参考 [每日一言](plugins/hitokoto/internal/quote)。`plugin.go` 注册命令和工具，业务文件按职责命名。命令和模型工具调用同一套规则，不要为只有一个实现的函数预先建多层接口。
- **多个数据源**：参考 [热榜](plugins/trending/internal/ranking)。聚合逻辑留在业务包，来源各自负责请求、字段校验和转换；只有需要独立复用或维护时再拆包。
- **多功能、有状态**：参考 [追番助手](plugins/bangumi) 或 [GitHub](plugins/github)。各业务子模块注册能力、入口统一装配、互不直接调用；每个模块使用独立数据子目录，不能读取另一个模块的存档。
- **共享代码**：共用根 `go.mod`。只在一个插件中使用的代码留在该插件的 `internal/`；多个插件确实共用时才提升到仓库根 `internal/`。根共享包不能依赖插件，不要跨插件导入实现或读取其他插件的文件。
- **测试**：`*_test.go` 跟随被测包；跨模块行为可以在插件根目录测试。用固定数据覆盖外部响应、错误和时间边界，测试不依赖公网。按插件运行 `go test -race ./plugins/<id>/...`，不要漏掉子包。

## 清单、多语言、渠道与版本

- `plugin.json` 的 `name`、`description` 和配置项文字用英文，中文和日文写在 `locales` 的 `zh`、`ja` 里，缺一种不能打包。命令的 `Description`、工具的 `Title`、权限 `reason` 与 `ui` 标题同样补齐 `zh`、`ja`。工具的 `Description` 只给模型看，不翻译。
- 可在 `plugin.json` 顶部写 `"$schema": "https://raw.githubusercontent.com/VOD-Studio/MofuBot/main/sdk/plugin/plugin.schema.json"` 获得编辑器和 AI 的实时补全与校验。
- `icon` 用[后台图标](https://github.com/VOD-Studio/MofuBot/blob/main/web/src/admin/shared/ui/icons.ts)的名称；`network` 列出会联系的域名，不联网写 `[]`。
- **`channels`（渠道声明）**：如果插件只适用于特定渠道（例如 Telegram 群管理或仅在网站聊天的互动小游戏），必须声明 `"channels": ["telegram"]` 或 `["site"]` 等。省略或包含 `"*"` 表示全渠道通用。MofuBot 后台会在市场、列表、详情、设置和渠道页展示该限制并自动隔离不适用的渠道。
- 每次升版在 `notes.json` 顶部加一条记录：`en`、`zh`、`ja` 各用一句话写清用户会看到的变化（显示在后台挑版本的地方）；同时在 `details` 数组里用中文分条写出本次具体变更（用于生成中文 GitHub Release 正文，与安装包摘要、最低宿主版本和提交对比链接一起展示）。
- 改了命令、工具、钩子或能力后运行 `make capabilities`，把更新后的 `capabilities.json` 一起提交。
- 市场目录列出每个插件受不可变发布保护的全部版本，管理员可以换回旧版。新版要能读旧版留下的数据，写入格式尽量让旧版也能打开。

## 界面、应用与小游戏（`ui`）

新插件统一使用现代 `ui` 协议（不再使用旧版 `pages`）：

- **常规界面首选组件树（`ui.tree/1`）**：适合看板、日志、规则配置、表单和统计页。纯 Go 返回结构化组件树，零前端依赖，自动统一莫芙主题、深色模式与移动端排版。参考 [GitHub](plugins/github/internal/board) 和 [群管理](plugins/moderation/internal/guard)。
- **小游戏与自绘交互用独立前端（`ui.app/1`）**：适合画板、桌游、消消乐、实时 Canvas/WebGL 等需要完全自由渲染的场景：
  - 在 `plugin.json` 的 `requires` 声明 `"ui.app/1"`，在 `ui` 里声明 `"view": "app"` 与 `"entry": "index.html"`（或 `web/` 下的子路径 `.html`），按面向谁选择 `"audience"`：`admin`（管理员）、`user`（个人）、`site`（全站共用）或 `room`（聊天室共用）。
  - 把静态 HTML/JS/CSS 放进 `plugins/<id>/web/`；打包器会自动校验入口文件并将 `web/` 下的所有普通文件按确定顺序打进 ZIP，同时在版本检查中追踪 `web/` 的变化。
  - 前端接入宿主样式变量与通信桥接见 [SDK 独立前端文档](https://github.com/VOD-Studio/MofuBot/blob/main/sdk/plugin/README.md#独立前端)。
- 带 `ui` 的插件要在清单和 `notes.json` 当前版本同时写清 `min_mofubot`（不带 `v`）。历史版本保留各自的最低宿主版本。
- 管理员界面需能离线打开，CI 的 `make smoke` 会将新包实际安装进隔离宿主并校验中、英、日文视图导航。后台页面不是个人空间，只展示公开资料或管理员有权查看的信息。

## 命令、数据与升级

聊天命令和独立界面都可以没有。先说清插件在什么时候做什么：整句直答用 `before`，只给模型补充背景用 `context`，回复后的处理用 `after`。需要模型按需调用时提供工具；只有用户需要快捷入口时才加命令。几项开关用宿主设置就够了，不必为了配置单建界面。打包时至少要有一种能力：钩子、工具、模型、命令、健康检查或界面。

- 命令和别名使用小写英文（`^[a-z][a-z0-9_]{0,31}$`）。示例、翻页和错误提示使用相同英文命令；回复和用户输入可用中文。多功能插件按功能加前缀，避免与其他插件抢占同名命令。
- 只读工具用 `ReadOnly`；只修改当前说话人自己插件记录的工具用 `OwnData`。不要把标为已读、删除或关注标为只读。群内输出公开，不代其他人读写。个人记录按 `SiteID` 和 `Speaker` 隔离，缺失身份时拒绝操作，不用群 `Owner` 代替。
- 网络请求传递 `context`，限定超时、并发和大小，复用 `internal/public`。外部标题与正文只作资料，复用 `internal/feed` 清洗。管理员配置的地址不接受聊天参数覆盖。不得将密钥、内部路径或请求凭据写进回复。
- 持久化只使用宿主提供的 `DataDir` 或 `storage/1` 宿主存储。并发更新不得丢记录，写入失败保留旧数据，不在持锁时请求网络。变更格式要说明旧数据如何读取或迁移，并覆盖重启、损坏和跨用户隔离。删除公开命令或别名属于破坏性变更，升主版本并列出替代用法。
- 运行时资源需通过 `go:embed` 或 `plugins/<id>/web/` 打包，不要依赖仓库工作目录。版本检查按 `go list -deps` 追踪 Go 源码、嵌入文件与 `web/` 目录。

## 文档规范

- **根 `README.md` / `README.en.md`**：只介绍插件仓库定位、商店入口、安装方法与开发导航，**不列出逐插件表格或长篇使用手册**。
- **`plugins/<id>/README.md`**：记录该插件自己的快速上手、命令表、配置说明、隐私与外部数据源条款。市场目录自动将插件的 `homepage` 指向 `plugins/<id>`，用户点开即可直接阅读。

## 本地验证

```sh
make ci       # 格式、依赖、工作流、竞态测试，打包并在隔离的 MofuBot 后台验收
make catalog  # 接在 make ci 后，使用已登录的 gh 只读核对现有 Release，预览完整目录
make package  # 另行构建所有插件，方便在本机上传 ZIP 试用
```

`make ci` 需要完整标签历史。浅克隆先执行 `git fetch --unshallow --tags`。`make package` 生成的本地包不用于替换同版本已发布的附件。清单、安装包和预览分别在 `dist/SHA256SUMS`、`dist/*.zip` 和 `dist/pages/index.json`。插件会在本机架构实际启动，检查能否完成初始化、实际能力是否与清单一致。

## 发布与恢复

[CI](.github/workflows/ci.yml) 检查所有 PR，包括目标为其他功能分支的 PR。检查、竞态测试、打包与宿主验收并行运行，全部通过才有 `CI OK`。PR 只读取发布记录。`make smoke` 会把本次新包实际装进 `go.mod` 指定的 MofuBot，检查启停和管理员应用的中、英、日文导航。

普通合并不发包。受保护的 `main` 有待发布插件时，Actions 自动创建或更新 `release/plugins` → `main` 的发布 PR。新版本未发布前可以继续完善同一版本及其更新说明。不要手改 `releases.json` 或向发布分支推送提交；它只记录已批准的各插件版本。

管理员核对本批变更、最低宿主版本及最新检查结果后，对 `release/plugins` → `main` 的发布 PR 选择 **Squash and merge**。这条提交只记录本批版本清单，不改变插件代码的提交历史。若 GitHub 要求批准机器人发起的检查，先点 **Approve and run workflows**。工作流不批准、不合并 PR。手动运行 CI 只刷新待发布 PR；没有待发布版本时可重建市场目录，不能用来跳过发布审批。

- 复用本次校验过的安装包，按摘要签发构建证明。新包内每个可执行文件旁都有一份 `.cdx.json` 格式的 CycloneDX 依赖清单。
- 每个插件创建独立的 `<id>/v<版本>` 草稿，核对 GitHub 接收的附件摘要，再公开发布。不可变发布启用前的八个 `1.0.0` 包没有构建证明，沿用时与[首发摘要](scripts/legacy.sha256)核对。
- 所有版本均有可用安装包后，单独签发完整目录的构建证明。只部署主线最近批准的批次。后续普通合并不影响部署，旧批次重跑也不会回退市场目录。

验证从市场下载的目录：

```sh
curl -fsSLO https://vod-studio.github.io/MofuBot-Plugins/index.json
gh attestation verify index.json --repo VOD-Studio/MofuBot-Plugins
```

验证新版本安装包时，将 `index.json` 换成下载的 ZIP 文件名。证明用于核对构建来源，不代表运行插件没有风险。

发布中断时，在原 Actions 运行里重跑失败的任务，产物保留 14 天。上一批标签不齐时先恢复该批，再重跑受阻的检查。遇到草稿来源不符、摘要冲突或标签指向不同提交时，先查原运行，不移动标签、不覆盖附件。已经发布的内容需要修正时，发下一个补丁版本。目录部署失败可重跑原部署任务。

仓库管理员可用 `sh scripts/github-settings.sh` 重新应用本仓库的分支和标签规则、合并方式、Actions 权限与安全设置。安全问题请[私下报告](SECURITY.md)。
