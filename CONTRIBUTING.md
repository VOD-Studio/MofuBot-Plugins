# 参与开发

这里维护可以从市场独立安装的插件。修改宿主、插件协议或随镜像提供的插件，请到 [MofuBot](https://github.com/VOD-Studio/MofuBot) 提交。

## 开发一个插件

1. 从 `main` 拉分支。使用 `go.mod` 指定的 Go 版本，准备 Git、Make、Bash、jq、ShellCheck、unzip 和 shasum。仓库依赖已发布的 [Go 插件 SDK](https://github.com/VOD-Studio/MofuBot/blob/main/sdk/plugin/README.md)，无需检出主程序。
2. 在 `plugins/<id>/` 中放 `main.go`、`plugin.json` 和测试。目录名和清单的 `id` 必须一致。可以从只读本地数据的 [每日一言](plugins/hitokoto) 看起。写明命令、配置、联网时会发送的数据和数据源的使用条件，更新[中文](README.md)和[英文](README.en.md)列表。
3. 提高受影响插件的 `major.minor.patch` 版本。例如修改 `internal/dates` 时，万年历和摸鱼日历都要升版。外部模块升级也要检查使用者。只改测试、文档或交付流程不需要给插件升版。
4. 提交和 PR 标题用 `feat(weather): 支持按地区查天气` 这样的格式。PR 同步最新 `main`，通过 `CI OK`，解决评审讨论后用合并提交合入。

## 本地验证

```sh
make ci       # 格式、依赖、工作流、竞态测试，打包并预览待发布版本
make catalog  # 接在 make ci 后，使用已登录的 gh 只读核对现有 Release，预览完整目录
make package  # 另行构建所有插件，方便在本机上传 ZIP 试用
```

`make ci` 需要完整标签历史。浅克隆先执行 `git fetch --unshallow --tags`。`make package` 生成的本地包不用于替换同版本已发布的附件。清单、安装包和预览分别在 `dist/SHA256SUMS`、`dist/*.zip` 和 `dist/pages/index.json`。插件会在本机架构实际启动，检查能否完成初始化并提供命令。

## 发布与恢复

[CI](.github/workflows/ci.yml) 在 PR 中只读取发布记录。合并后，只有受保护的 `main` 可以发布：

- 复用本次校验过的安装包，按摘要签发构建证明。新包内每个可执行文件旁都有一份 `.cdx.json` 格式的 CycloneDX 依赖清单。
- 逐个创建 `<id>/v<版本>` 草稿，核对 GitHub 接收的附件摘要，再公开发布。不可变发布启用前的八个 `1.0.0` 包没有构建证明，沿用时与[首发摘要](scripts/legacy.sha256)核对。
- 所有版本均有可用安装包后，单独签发完整目录的构建证明。只有当前 `main` 的任务能更新 Pages，旧任务补发插件不会回退市场目录。

验证从市场下载的目录：

```sh
curl -fsSLO https://vod-studio.github.io/MofuBot-Plugins/index.json
gh attestation verify index.json --repo VOD-Studio/MofuBot-Plugins
```

验证新版本安装包时，将 `index.json` 换成下载的 ZIP 文件名。证明用于核对构建来源，不代表运行插件没有风险。

发布中断时，在原 Actions 运行里重跑失败的任务，产物保留 14 天。遇到草稿来源不符、摘要冲突或标签指向不同提交时，先查原运行，不移动标签、不覆盖附件。已经发布的内容需要修正时，发下一个补丁版本。目录部署失败可重跑部署任务；如果主分支已经前进，改在最新的 `main` 上手动运行 CI。

仓库管理员可用 `sh scripts/github-settings.sh` 重新应用本仓库的分支和标签规则、合并方式、Actions 权限与安全设置。安全问题请[私下报告](SECURITY.md)。
