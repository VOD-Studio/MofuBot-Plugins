# MofuBot-Plugins

MofuBot 官方插件与扩展仓库。所有面向用户独立安装、独立发版的官方插件（包括命令工具、平台集成、管理面板以及互动应用 / 小游戏）都维护在这里。

## 仓库边界

- **放这里**：所有官方可安装插件，统一放在 `plugins/<id>/`，各自维护版本、说明与发布标签 `<id>/v<版本>`。
- **不放这里**：MofuBot 宿主服务端、通信协议、插件 SDK、后台/挂件运行时及 SDK 样例（`examples/plugin-toolbox`、`examples/plugin-screens`）均在 [MofuBot](https://github.com/VOD-Studio/MofuBot) 维护。
- **根 README 不堆插件清单**：不要在根 `README.md` / `README.en.md` 维护逐插件列表或长篇使用手册；每个插件的详细用法、配置、数据源与隐私说明写在各自的 `plugins/<id>/README.md`。

## 目录规范

```text
plugins/<id>/
├── plugin.json           # 清单：id 与目录名一致，含 locales(zh/ja)、icon、network、channels、ui、permissions
├── capabilities.json     # 由 make capabilities 生成，改命令/工具/钩子后同步更新
├── notes.json            # 每个版本的 en/zh/ja 摘要与 details 中文变更条目
├── README.md             # 插件自己的使用说明（市场「主页」直达此目录）
├── main.go               # 进程入口，仅做装配与 Serve
├── internal/<pkg>/       # 业务实现与测试；业务 .go 文件不直接平铺在插件根目录
└── web/                  # 可选：ui.app/1 独立前端（如小游戏、画板）的静态资源，构建时自动打入 ZIP 的 web/
```

- 所有插件共用仓库根 `go.mod`，插件目录下禁止新建 `go.mod`。
- 只在单个插件用到的代码留在 `plugins/<id>/internal/`；多插件共用的基础包放在根 `internal/`，且根 `internal/` 不得反向依赖任何插件。

## 关键约定

- **多语言**：`plugin.json` 的 `name`、`description`、配置项、权限原因、`ui` 标题及命令/工具说明一律英文为主，并补齐 `zh` 与 `ja`（缺一不可，打包校验会拦截）。
- **命令命名**：统一小写英文（`^[a-z][a-z0-9_]{0,31}$`），不注册中文别名；多功能插件加统一前缀防冲突。
- **渠道声明（`channels`）**：只适用于特定渠道的插件（如 Telegram 群管或网站小游戏）必须在 `plugin.json` 明确声明 `channels`（如 `["telegram"]`、`["site"]`）；全渠道通用可省略。
- **界面选型（`ui`）**：
  - 常规后台/配置/看板优先用组件树 `ui.tree/1`（无前端构建成本、样式与深色模式自动统一）。
  - 小游戏、画板等高自由度自绘场景使用独立前端 `ui.app/1`（`view: "app"` + `entry`，静态资源放在 `plugins/<id>/web/`，`entry` 须为 `web/` 内的 `.html` 文件）。
  - 新插件不再使用旧版 `pages` 接口。
- **版本与发布**：
  - 仅在插件实际功能、前端资源或影响该插件的依赖发生变化时升版；纯文档、测试、CI 或仓库脚本改动**不要**给未改动插件刷版本号。
  - 新版本必须在 `notes.json` 顶部同时写全 `en`、`zh`、`ja` 与 `details`（中文条目），且 `min_mofubot` 与 `plugin.json` 一致。
  - 不要手改 `releases.json` 或直接往 `release/plugins` 分支推送提交。

## 本地验证与提交

- 提交信息采用 Conventional Commits，例如 `feat(bundle): 支持打包独立前端静态资源` 或 `docs(readme): 精简仓库首页并拆分插件说明`。
- 提交前按改动范围运行：
  - `make check`（格式、`go mod tidy -diff`、`go vet`、`shellcheck`、脚本测试、`actionlint`）
  - `make test`（`go test -race ./...`）
  - 涉及插件打包或发版流程时运行 `make ci`（含 `make audit`、`make preview` 与隔离宿主 `make smoke`）。
