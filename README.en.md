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
3. For example, install Chinese Calendar and send `/calendar 2027-02-06` in an allowed room. You’ll see the lunar date and holidays. Slash commands do not call a language model.

On older versions, paste this URL on its own line in **More plugin lists** and save:

```text
https://vod-studio.github.io/MofuBot-Plugins/index.json
```

> Plugins run as the same system user as MofuBot and can read its data. Only install plugins you trust. Everyone in a room can see commands and replies.

## Plugins

As of **2.0.0**, official extensions only register English slash commands. Chinese command aliases were removed. You can still ask in plain language if your model supports tools. Replies are in Chinese.

| Plugin | Try it | What you get |
| --- | --- | --- |
| Daily Rhythm | Ask about today's plans in the morning, then check in that evening | A consistent day for the character, including sleep and occasional colds. No command needed |
| [Weather](plugins/weather) | `/weather Tokyo` | Current estimates, a three-day forecast and clothing suggestions. The free API is for non-commercial use only. |
| [Anime Tracker](#anime-tracker) | `/bangumi wed`, `/watchlist`, `/bili 946974` | [Bangumi](https://bgm.tv/calendar) schedules, personal progress and public Bilibili posts in a single plugin. |
| [Trending](plugins/trending) | `/trending hn` or `/trending wiki` | Up to five stories from [Hacker News](https://news.ycombinator.com/) or popular pages on [Chinese Wikipedia](https://zh.wikipedia.org/). |
| [Feeds](plugins/rss) | `/rss` or `/rss Go 博客` | List approved RSS and Atom feeds or read the five latest entries. No push notifications. |
| [Exchange Rates](plugins/exchange) | `/exchange 100 USD CNY` | [Frankfurter](https://frankfurter.dev/) reference rates with the effective date, excluding fees. |
| [Chinese Calendar](plugins/calendar) | `/calendar 2027-02-06` | Lunar dates, solar terms, holidays, workdays and date differences. Works offline. |
| [Time Off Countdown](plugins/slacking) | `/slacking` | A countdown to the end of the workday, weekends and holidays. Set a finish time or keep 18:00. Works offline. |
| [Daily Line](plugins/hitokoto) | `/hitokoto` | A new line at midnight. Separate custom entries with `\|`. Works offline. |

Check-ins, polls, raffles and the toolbox are [bundled with MofuBot](https://github.com/VOD-Studio/MofuBot/blob/main/docs/plugins.md#自带的插件). Install them directly in the market without adding this list.

## Anime Tracker

Update the existing [bangumi](plugins/bangumi) plugin. Personal records are local to the site and speaker. They do not change accounts on either platform. Replies in a room are public.

**Admin schedule:** Anime Tracker 2.1.0 requires MofuBot 0.2.16 or later. Enable it and open **Anime schedule** in the sidebar (under **More** on mobile). **Check and load schedule** checks Bangumi, the Bilibili schedule and the configured posts source (Bilibili or RSSHub) using sample UID `946974` for posts. The page shows the last check time and lets you browse the week without any new upstream requests. It never reads personal watchlists, follows or unread posts.

- `/bangumi` defaults to today in Beijing. Use `today`, `tomorrow`, `yesterday`, `mon` through `sun` or `week`, optionally followed by a page number. `/bangumi week 2` shows page two. A scheduled broadcast does not guarantee availability.
- `/bangumi_search Cowboy Bebop` finds anime IDs. Use `/follow_anime #400602` or an exact title to start tracking. `/watch_progress #400602 8` records eight episodes watched. `/watch_detail #400602` shows upcoming episodes in sequence.
- `/watchlist` takes an optional filter (`watching`, `paused`, `finished`, `dropped`) and page. `/watch_calendar` defaults to the week; `/watch_calendar today` filters by day. Keep up to 100 shows. Use `/watch_pause`, `/watch_resume`, `/watch_finish`, `/watch_drop` (retain progress) or `/watch_remove` (delete), followed by the ID.
- `/bili` shows usage. `/bili 946974` shows up to five recent posts. `/bili_follow 946974` starts tracking without replaying past posts. Use `/bili_list` or `/bili_unfollow 946974` to manage up to eight creators. `/bili_updates [UID]` checks for new posts and marks up to three displayed posts per creator as read. Repeat to read pending posts. There are no push notifications; older posts may leave the source feed between checks.

If Bangumi is unavailable, `/bangumi` reports why and connects directly to Bilibili's public anime schedule. This covers only Bilibili releases and cannot supply Bangumi IDs or match personal watchlists. For the full schedule and search, check access to `https://api.bgm.tv/calendar` from the MofuBot host or container. If needed, set `HTTPS_PROXY` for MofuBot and restart it.

Search terms and subject IDs go to Bangumi. Episode lookup also sends the number watched as an offset. Bilibili receives the public creator UID without login credentials and may rate-limit anonymous access. An administrator may instead set `rsshub_base_url` to a trusted public HTTPS instance serving `/bilibili/user/dynamic/<UID>`. Use only authorized public sources, without credentials in the URL. Both Bilibili modes use direct connections without a proxy.

## Configuration and data

**Daily Rhythm** adds fictional background to a conversation. It never sends or blocks messages or changes how often the bot joins in. Choose a time zone (default `Asia/Shanghai`) and an early, standard or late schedule. Set colds to `auto` for occasional episodes, `off` to disable them, or a local start date such as `2026-12-01`. The character has a sore throat, rests the following day, feels better on day three and is back to normal on day four. It works locally per site and character, without reading chat history or adding an admin page.

- Weather sends the location name or ID to [Open-Meteo](https://open-meteo.com/en/terms), which uses [GeoNames](https://www.geonames.org/). Currency lookups send currency codes. Weather, exchange rates, Bangumi and trending lists respect the host’s `HTTPS_PROXY` and `NO_PROXY` settings. Bilibili schedules and posts sources use direct connections.
- Dates use Beijing time except for local weather and Wikipedia statistics (UTC). Chinese Calendar and Time Off Countdown use [lunar-go](https://github.com/6tail/lunar-go) for 1901–2099. Adjusted workdays in mainland China cover 2002–2027.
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

Update from the **Versions** tab of a plugin, or go back to an earlier version there. Settings and data are kept. For a manual installation, upload the plugin ZIP from [Releases](https://github.com/VOD-Studio/MofuBot-Plugins/releases), not a source archive. Each ZIP includes Linux and macOS binaries for amd64 and arm64.

[Report a problem](https://github.com/VOD-Studio/MofuBot-Plugins/issues/new/choose) with the plugin name and version, or [report a security issue privately](SECURITY.md). To add a plugin, see the [contribution guide](CONTRIBUTING.md) and [plugin SDK](https://github.com/VOD-Studio/MofuBot/blob/main/sdk/plugin/README.md).
