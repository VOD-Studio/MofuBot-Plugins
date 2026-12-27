<div align="center">

<a href="https://mofubot.xunrua.top/plugins.html"><img src="https://raw.githubusercontent.com/VOD-Studio/MofuBot/main/logo/icon-sticker.svg" width="100" alt="MofuBot"></a>

# Official MofuBot plugins

Check tomorrow’s forecast, look up an anime schedule, or count down to the weekend from chat.

[![CI](https://github.com/VOD-Studio/MofuBot-Plugins/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/VOD-Studio/MofuBot-Plugins/actions/workflows/ci.yml)
[![MIT](https://img.shields.io/github/license/VOD-Studio/MofuBot-Plugins)](LICENSE)

[简体中文](README.md) · English

[Install](#install) · [Plugins](#plugins) · [Download ZIPs](https://github.com/VOD-Studio/MofuBot-Plugins/releases) · [Contribute](CONTRIBUTING.md) · [MofuBot](https://github.com/VOD-Studio/MofuBot)

</div>

## Install

Use the admin panel of an existing MofuBot instance. Install and update each plugin independently, without redeploying MofuBot.

1. Open **Skills → Plugins → Plugin market**. Click **Add official list**, then **Save lists**.
2. Click **Install** next to a plugin. New plugins are disabled. Choose who can use the plugin and in which rooms, then enable it.
3. For example, install Calendar and send `/calendar 2027-02-06` in an allowed room. You’ll see the lunar date and holidays. Slash commands do not call a language model.

On older versions, paste this URL on its own line in **More plugin lists** and save:

```text
https://vod-studio.github.io/MofuBot-Plugins/index.json
```

> Plugins run as the same system user as MofuBot and can read its data. Only install plugins you trust. Everyone in a room can see commands and replies.

## Plugins

You can also ask in plain language if your model supports tools. Each enabled plugin exposes a read-only tool. Plugin messages and some arguments are in Chinese.

| Plugin | Try it | What you get |
| --- | --- | --- |
| [Weather](plugins/weather) | `/weather Tokyo` | Current estimates, a three-day forecast and clothing suggestions. The free API is for non-commercial use only. |
| [Anime schedule](plugins/bangumi) | `/bangumi` | [Bangumi](https://bgm.tv/calendar)’s weekly schedule, not regional streaming availability. |
| [Trending](plugins/trending) | `/trending hn` or `/trending wiki` | Up to five stories from [Hacker News](https://news.ycombinator.com/) or popular pages on [Chinese Wikipedia](https://zh.wikipedia.org/). |
| [Feeds](plugins/rss) | `/rss` or `/rss Go 博客` | List approved RSS and Atom feeds or read the five latest entries. No push notifications. |
| [Exchange rates](plugins/exchange) | `/exchange 100 USD CNY` | [Frankfurter](https://frankfurter.dev/) reference rates with the effective date, excluding fees. |
| [Calendar](plugins/calendar) | `/calendar 2027-02-06` | Lunar dates, solar terms, holidays, workdays and date differences. Works offline. |
| [Time off](plugins/slacking) | `/slacking` | A countdown to the end of the workday, weekends and holidays. Set a finish time or keep 18:00. Works offline. |
| [Daily quote](plugins/hitokoto) | `/hitokoto` | A new line at midnight. Separate custom entries with `\|`. Works offline. |

Check-ins, polls, raffles and the toolbox are [bundled with MofuBot](https://github.com/VOD-Studio/MofuBot/blob/main/docs/plugins.md#自带的插件). Install them directly in the market without adding this list.

## Configuration and data

- Weather sends the location name or ID to [Open-Meteo](https://open-meteo.com/en/terms), which uses [GeoNames](https://www.geonames.org/). Currency lookups send currency codes. Weather, exchange rates, anime schedules and trending lists respect the host’s `HTTPS_PROXY` and `NO_PROXY` settings.
- Dates use Beijing time except for local weather and Wikipedia statistics (UTC). Calendar and Time off use [lunar-go](https://github.com/6tail/lunar-go) for 1901–2099. Adjusted workdays in mainland China cover 2002–2027.
- Feeds start with the Go blog and GitHub Changelog. Connections go directly to public HTTPS addresses configured by an administrator, never through a proxy or to a URL supplied in chat.

<details>
<summary>Set up a custom feed</summary>

Edit the `sources` field in the Feeds plugin settings. Use up to 12 unique names or `[]` to clear the list. Do not include private tokens in URLs.

```json
[
  { "name": "Go blog", "url": "https://go.dev/blog/feed.atom" }
]
```

Save and send `/rss Go blog`.

</details>

## Updates and support

Click **Update** in the same market list to keep settings and data. For a manual installation, upload the plugin ZIP from [Releases](https://github.com/VOD-Studio/MofuBot-Plugins/releases), not a source archive. Each ZIP includes Linux and macOS binaries for amd64 and arm64.

[Report a problem](https://github.com/VOD-Studio/MofuBot-Plugins/issues/new/choose) with the plugin name and version, or [report a security issue privately](SECURITY.md). To add a plugin, see the [contribution guide](CONTRIBUTING.md) and [plugin SDK](https://github.com/VOD-Studio/MofuBot/blob/main/sdk/plugin/README.md).
