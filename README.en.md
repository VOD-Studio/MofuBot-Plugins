<div align="center">

<a href="https://mofubot.xunrua.top/plugins"><img src="https://raw.githubusercontent.com/VOD-Studio/MofuBot/main/logo/icon-sticker.svg" width="108" alt="MofuBot"></a>

# Official MofuBot Plugins

**Give Mofu fresh skills, integrations, and mini-apps!**

Chat utilities, community games, anime trackers, group moderation, and interactive Mini-Apps you can play right inside a room—install and update each plugin on its own without redeploying MofuBot.

[![CI](https://github.com/VOD-Studio/MofuBot-Plugins/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/VOD-Studio/MofuBot-Plugins/actions/workflows/ci.yml)
[![Catalog](https://img.shields.io/badge/catalog-index.json-5fb2fb)](https://vod-studio.github.io/MofuBot-Plugins/index.json)
[![MIT](https://img.shields.io/github/license/VOD-Studio/MofuBot-Plugins)](LICENSE)

[简体中文](README.md) · English

[Browse Plugin Store](https://mofubot.xunrua.top/plugins) · [Quick Install](#30-second-setup) · [What Plugins Can Do](#what-you-can-add) · [Build a Plugin](#build-plugins--mini-games) · [MofuBot Core](https://github.com/VOD-Studio/MofuBot)

</div>

## Where to Browse Plugins

Instead of maintaining a sprawling hardcoded list here as the ecosystem grows, browse live catalogs directly:

- **[MofuBot Plugin Store](https://mofubot.xunrua.top/plugins)**: Filter by category, search by keyword, and copy commands—always synced with the official catalog.
- **MofuBot Admin → Skills → Plugins → Market**: Preview permissions, channel badges, release notes, and version history, then install or roll back with one click.
- **[`plugins/`](plugins/) directory**: Each plugin lives in its own folder with its own `README.md` covering setup, commands, and data sources. Clicking **Homepage** in the market takes you straight there.

## What You Can Add

| Category | What it brings |
| --- | --- |
| **Commands & Tools** | Instant `/slash` commands with zero LLM cost, plus tools the model can call naturally in conversation |
| **Interactive Apps & Mini-Games** | Declarative component-tree UI (`ui.tree/1`) for admin boards and settings, or standalone web frontends (`ui.app/1`) for games, drawing pads, and shared room Mini-Apps |
| **Channel-Aware Isolation** | Plugins declare supported `channels` (e.g. `telegram` or `site` only) so unsupported channels skip them automatically |
| **State, Schedules & Alerts** | Daily character rhythms, scheduled checks, and opt-in proactive updates to your chats |

> Starting in **2.0.0**, official plugins register lowercase English slash commands; you can still ask Mofu in plain language whenever your model supports tools.

## 30-Second Setup

Everything happens in your MofuBot Admin panel—each plugin installs and updates independently:

1. Open **Skills → Plugins → Market**, click **Manage** under **Plugin lists**, then **Add official list** and **Save**.
2. Pick any plugin, review its permissions and channel scope, and click **Install**.
3. Newly installed plugins start disabled—configure required fields and audience scope under **Settings**, then toggle it on.

On older MofuBot builds, paste this URL on its own line in plugin lists and save:

```text
https://vod-studio.github.io/MofuBot-Plugins/index.json
```

> **Security note**: Plugins run under the same OS user as MofuBot (not an OS sandbox). Only install plugins you trust. Commands and replies in a group chat are visible to everyone in that room.

## Build Plugins & Mini-Games

Keep responsibilities clean between the two repositories:

| Repository | Belongs here |
| --- | --- |
| **[MofuBot-Plugins](.) (this repo)** | All official installable plugins—tools, platform integrations, admin boards, and interactive Mini-Apps / **mini-games**—organized under `plugins/<id>/` with independent releases |
| **[MofuBot](https://github.com/VOD-Studio/MofuBot)** | Core server, protocol, plugin SDK, Admin/Widget runtimes, and minimal SDK reference examples (`examples/plugin-toolbox`, `examples/plugin-screens`) |

Ready to build? Start here:

- Directory layout, naming, `channels`, `ui.tree/1` & `ui.app/1` packaging, and release flow: [**Contributing Guide**](CONTRIBUTING.md) and [**Repository Rules (AGENTS.md)**](AGENTS.md)
- Full plugin protocol, Go SDK, SDUI tree, and standalone Mini-App bridge: [**MofuBot Plugin SDK Docs**](https://github.com/VOD-Studio/MofuBot/blob/main/sdk/plugin/README.md)
- IDE autocomplete & AI-friendly validation: reference [**plugin.schema.json**](https://github.com/VOD-Studio/MofuBot/blob/main/sdk/plugin/plugin.schema.json) in `plugin.json`

## Updates, Verification & Feedback

- **Updates & Rollbacks**: Upgrade or switch back to an earlier version from the plugin's **Versions** tab while keeping settings and data. For manual installs, download the plugin ZIP from [Releases](https://github.com/VOD-Studio/MofuBot-Plugins/releases) (bundles Linux & macOS amd64/arm64 binaries)—not GitHub's source archive.
- **Provenance**: Official catalogs and release ZIPs carry GitHub build attestations verifiable via `gh attestation verify` (see [CONTRIBUTING.md](CONTRIBUTING.md#发布与恢复)).
- **Feedback**: Open an [Issue](https://github.com/VOD-Studio/MofuBot-Plugins/issues/new/choose) with the plugin name and version, or report vulnerabilities privately via [SECURITY.md](SECURITY.md).
