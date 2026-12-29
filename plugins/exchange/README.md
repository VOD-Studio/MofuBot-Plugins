# 汇率（`exchange`）

海淘、出行或记账时快速算一笔参考汇率，同时标出汇率生效日期。

- **适用渠道**：全渠道通用
- **数据源**：[Frankfurter](https://frankfurter.dev/)

## 命令一览

| 命令 | 说明 |
| --- | --- |
| `/exchange 100 USD CNY` | 按最新可用日期的参考价换算金额（不含银行手续费） |

也支持在聊天中直接问莫芙「5000 日元大概多少人民币」。

## 数据与网络说明

- 查询只会发送币种信息给 `api.frankfurter.dev`。
- 网络请求遵循宿主的 `HTTPS_PROXY` 和 `NO_PROXY` 设置。
