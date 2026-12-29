# 追番助手（`bangumi`）

查本周番剧放送计划、记下自己看到第几集，还能顺手关注 B 站 UP 主的公开动态并在授权后接收更新提醒。

- **适用渠道**：全渠道通用
- **最低宿主版本**：MofuBot `0.2.16`（定时推送 B 站动态需 `0.2.28+`，数据源诊断上报需 `0.2.30+`）

已经装过旧版「今日番剧」的用户直接更新 `bangumi` 即可，无需重装。个人追番记录按网站和说话人保存在本机，不修改 Bangumi 或 B 站账号；群内查询结果群成员都能看到。

## 后台放送表与健康检查

启用后在侧栏 **插件带来的页面 → 番剧放送表**（手机端在「更多」）点击「检测并更新周表」即可切换星期；在 MofuBot `0.2.30+` 还会向后台诊断报告数据源健康状态。

检测会访问 Bangumi 与 B 站排期，并用示例 UID `946974` 检查当前动态源（B 站或配置的 RSSHub）。页面仅显示上次检测时间与结果，不读取个人追番、关注或未读记录；仅打开页面或切换星期不联网。

## 命令一览

| 想做什么 | 命令 |
| --- | --- |
| 查看[放送计划](https://bgm.tv/calendar) | `/bangumi` 默认今天；支持 `today`、`tomorrow`、`yesterday`、`mon`–`sun` 或 `week`（如 `/bangumi week 2`）。日期按北京时间，计划不代表平台已上线 |
| 找番、加入追番 | `/bangumi_search 葬送的芙莉莲`，再发 `/follow_anime #400602`；也可 `/follow_anime 片名`，同名时按提示选 ID |
| 记录进度与排期 | `/watch_progress #400602 8` 记为已看 8 集（仅在追一部时可省 ID）；`/watch_detail #400602` 查看后续正片排期 |
| 看个人列表 | `/watchlist`，可加 `watching`、`paused`、`finished`、`dropped` 与页码；每人最多保存 100 部 |
| 只看在追番的放送日 | `/watch_calendar` 默认本周，也可 `/watch_calendar today`、`/watch_calendar fri` |
| 管理追番状态 | `/watch_pause #400602`、`/watch_resume #400602`、`/watch_finish #400602`、`/watch_drop #400602`（保留记录）、`/watch_remove #400602`（删除记录） |
| 查 UP 主近期公开动态 | `/bili` 看用法，`/bili 946974` 按发布时间看最近 5 条 |
| 在插件内关注 UP 主 | `/bili_follow 946974`、`/bili_list`、`/bili_unfollow 946974`。每人最多关注 8 位，首次关注不把历史动态当作新增；在 MofuBot `0.2.28+` 授予可选定时与通知权限后自动推送新动态 |
| 查看新增动态 | `/bili_updates` 查全部关注，或 `/bili_updates 946974` 查一位；每位每次最多显示 3 条并标为已读 |

## 数据源与网络说明

- **Bangumi 回退机制**：Bangumi 无法访问时，`/bangumi` 会注明原因并改为直连 B 站公开番剧与国创时间表（仅含 B 站排期，不提供 Bangumi ID，不匹配个人追番）。如需恢复完整周表与搜索，请在 MofuBot 宿主机/容器检查 `https://api.bgm.tv/calendar` 连通性，必要时配置 `HTTPS_PROXY` 并重启。
- **会发送的数据**：搜索与追番会把关键词或条目 ID 发给 Bangumi，查分集时还会发送已看集数作为偏移量。B 站动态仅直连公开 HTTPS 接口发送 UP 主 UID，不使用登录凭据。
- **可选 RSSHub 配置**：B 站匿名访问可能被限流，管理员可在设置中选填受信任的公网 `rsshub_base_url`，改为向该实例请求 `/bilibili/user/dynamic/<UID>`。请仅填写公开数据源，勿在地址中放入密钥。Bangumi 使用宿主的 `HTTPS_PROXY` / `NO_PROXY`，B 站排期与动态源始终直连。
