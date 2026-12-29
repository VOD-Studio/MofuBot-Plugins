## 改了什么，为什么 / What changed and why

## 怎么验证的 / How it was verified

- [ ] `make ci` 通过 / passes
- [ ] 受影响的插件都已更新独立版本与 `notes.json`（含 `details`），或本次无需发版 / Bumped affected plugin versions and `notes.json`, or no release needed
- [ ] 平台专属插件已在 `plugin.json` 声明 `channels` / Declared `channels` for channel-specific plugins
- [ ] 新增或变更的用法、配置、数据源与权限说明已写在 `plugins/<id>/README.md` / Documented usage, config, sources and limits in `plugins/<id>/README.md`
- [ ] 遵循[目录、界面与命令规范](../CONTRIBUTING.md)及 [AGENTS.md](../AGENTS.md) / Followed layout, UI and command conventions
