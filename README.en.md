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
| [Daily Rhythm](plugins/rhythm) | Ask about today's plans in the morning, then check in that evening | A consistent day for the character, including sleep and occasional colds; integrates with behavior decisions and dynamic voice cues on MofuBot 0.2.27+. No command needed. |
| [GitHub](#github) | Reply to a message with `/issue` | Turn what people report in a chat into GitHub issues, with pictures and videos. Follows the repository's templates, masks private details and posts after you confirm in the admin panel. Needs MofuBot 0.2.35+ and a Telegram group. |
| [Anime Tracker](#anime-tracker) | `/bangumi wed`, `/watchlist`, `/bili 946974` | [Bangumi](https://bgm.tv/calendar) schedules, personal progress, public Bilibili posts and optional scheduled push alerts in a single plugin. |
| [Meme Wiki](plugins/meme) | Say "奇变偶不变" directly or `/meme 四川芬达` | Direct call-and-response replies, room-isolated custom catchphrases taught by site admins, natural overheard boosts on MofuBot 0.2.27+ and Chinese slang lookups. |
| [Daily Check-in](plugins/checkin) | `/checkin`, `/rank`, `/stamps` | Daily check-in points, room leaderboard and monthly stamp calendar. Works offline. |
| [Group moderation](#group-moderation) | `/report`, `/ban`, `/mute 2h`, `/kick`, `/pardon` | For Telegram groups: stops ads, checks newcomers and takes reports, with a log you can undo from. Only takes notes at first. Needs MofuBot 0.2.35+ |
| [Room Polls](plugins/poll) | `/poll`, `/vote`, `/endpoll` | Start multi-option polls, tally votes and announce results in chat rooms. Works offline. |
| [Room Raffles](plugins/raffle) | `/raffle`, `/join`, `/pickwinner` | Run room giveaways with ticket numbers and random winner draws. Works offline. |
| [Title Quiz](plugins/quiz) | `/quiz`, `/answer` | Guess-the-title quiz generated from public content on the connected site. |
| [Quote Cards](plugins/cards) | `/card Title \| Body` | Render a short passage into a shareable card image. Works offline. |
| [Site Discovery](plugins/discover) | `/latest`, `/random`, `/discover` | Browse recent updates, pick a random item or search public site content by topic. |
| [Weather](plugins/weather) | `/weather Tokyo` | Current estimates, a three-day forecast and clothing suggestions. The free API is for non-commercial use only. |
| [Trending](plugins/trending) | `/trending hn` or `/trending wiki` | Up to five stories from [Hacker News](https://news.ycombinator.com/) or popular pages on [Chinese Wikipedia](https://zh.wikipedia.org/). |
| [Feeds](plugins/rss) | `/rss` or `/rss Go 博客` | List approved RSS and Atom feeds or read the five latest entries. No push notifications. |
| [Exchange Rates](plugins/exchange) | `/exchange 100 USD CNY` | [Frankfurter](https://frankfurter.dev/) reference rates with the effective date, excluding fees. |
| [Chinese Calendar](plugins/calendar) | `/calendar 2027-02-06` | Lunar dates, solar terms, holidays, workdays and date differences. Works offline. |
| [Time Off Countdown](plugins/slacking) | `/slacking` | A countdown to the end of the workday, weekends and holidays. Set a finish time or keep 18:00. Works offline. |
| [Daily Line](plugins/hitokoto) | `/hitokoto` | A new line at midnight. Separate custom entries with `\|`. Works offline. |

The sample `toolbox` plugin remains [bundled with MofuBot](https://github.com/VOD-Studio/MofuBot/blob/main/docs/plugins.md#自带的插件). On MofuBot 0.2.31+, existing installations of `cards`, `checkin`, `discover`, `meme`, `poll`, `quiz` and `raffle` upgrade seamlessly from this official list while keeping all settings and data.

## GitHub

Reply to a report in a chat and it becomes an issue draft, so nobody has to fill in the form again. Needs MofuBot 0.2.35 or later. The bot must be able to see group messages: turn off its privacy mode in @BotFather, or make it a group admin.

**Setup**

1. Add a GitHub token in the plugin settings. For a classic token choose `public_repo`, or `repo` for private repositories. For a fine-grained token allow read and write access to Issues and Contents. Issues are posted as this account, so a bot account is best.
2. Open **Plugin apps → GitHub → Repositories and chats**, add a repository, then choose which chats use it. Other chats can't use `/issue`.

**In the chat**

| To | Do this |
| --- | --- |
| Draft from one message | Reply to it with `/issue`. Related messages, pictures, videos and log files within 10 minutes are included |
| Draft from a period | `/issue 30m`, `/issue 2h` or `/issue 14:00-14:30`, up to 24 hours |
| Write it yourself | `/issue Disconnects after switching networks`, also as a picture caption |
| Pick a repository | `/issue name` when the chat has several. The first is the default |
| Add missing details | Reply to the bot's message with text or pictures |
| Read issues | `/issues` lists open ones, `/issues word` searches titles, `/issues 12` opens #12. You can also just ask the bot whether something was reported |
| Ask the docs | `/docs How do I import a subscription`, reply to a question with `/docs`, or just ask the bot. Answers name their sources |
| Comment, close, reopen | Chat admins reply to the message about #12 to comment, after a confirmation, and use the buttons to close or reopen it. This can be turned off in the admin panel |

**Before anything is posted**

- Issue forms and Markdown templates are filled in field by field, with their labels. The person who reported it is asked for missing required fields, up to three times. Version numbers and models nobody mentioned are left empty.
- Forwarded messages are excluded. Consent for model processing is separate from consent to publish. Admins can skip the model and edit by hand. New material requires fresh consent. Declined content is removed. A private repository going public requires renewed consent and review. Start a new `/issue` if an old draft has no verifiable consent history.
- Subscription links, proxy nodes, keys, public IP addresses, emails, phone numbers and names in text are masked. Text and QR codes in pictures are not. Videos show only a cover image. WebM files retain their original metadata, possibly including location. Review originals before ticking individual attachments; none are selected by default.
- Issues with similar titles are listed, and you can add to one of them instead.
- Possible vulnerabilities are held back, with a link to the repository's private reporting page.
- After admin confirmation, attachments are uploaded before the issue or comment is posted. Uploaded files can remain on GitHub even if posting fails. The plugin cannot retract them. Check each upload status before retrying. After a lost connection the plugin checks whether the issue was posted.

**Follow-up**: with the scheduled tasks permission, posted issues are checked every 10 minutes. The reporter is notified about maintainer replies, closures and reopenings. A fix notice requires an issue closed as completed and a later stable release whose notes explicitly say it fixes that issue. Notifications stop when the reporter opts out, leaves the chat, the repository is unlinked, or 180 days have passed.

**Release notes in group chats**: for ArkClash, add `VOD-Studio/ArkClash` under Repositories and chats, grant the scheduling permission, then open Notices, select the group and repository, enable Stable release notes and save. Pre-release notes are an independent subscription. The plugin checks GitHub Releases every five minutes. It sends the version, changes, upgrade instructions and release link for new publications only, excluding drafts and collapsed technical details. Use only one notification source if the group already receives Telegram announcements from the repository.

**Other notices**: choose issues, pull requests and default-branch checks separately for each group or private chat. Only the original chat skips a new issue if it already received the posting confirmation. Daily digests cover the previous day and skip quiet days. Failed deliveries retry only unsent parts; unsubscribing clears pending notices. A failing check is reported once, then again on recovery. Private checks require read access to Actions; other notices continue without it.

**Docs**: answers come from Markdown files, the wiki and the last 20 releases. When an answer cannot cite its sources, only the closest sections are listed. The first question after an hour starts a background refresh of changed files. Public repositories are on by default. Enable private repositories for each chat on the Docs page: everyone in that chat can ask. Grant access again after a public repository goes private, when migrating a repository-wide grant or after unlinking and relinking a chat. Only public wiki pages reachable from the home page or sidebar are read.

**What is sent**: for issues, with consent, the model may receive masked text, log excerpts and up to four previews. For docs, it may receive the question and matching excerpts available to that chat. Draft title keywords are sent to GitHub for duplicate searches only after consent to publish. The confirmed title, body and selected files go to GitHub. Drafts stay on your server. Original messages and media are removed after posting or dropping a draft. Unsubmitted drafts expire after 30 days.

**Limits**: Telegram lets bots download files up to 20 MB. GitHub accepts images up to 10 MB, and videos up to 10 MB or 100 MB on paid plans. Uploads use the same endpoint as [GitHub CLI `--attach`](https://docs.github.com/en/github-cli/github-cli/attaching-files-with-github-cli). GitHub has not documented it, and uploaded files can't be deleted. GitHub Enterprise Server is not supported.

## Anime Tracker

Update the existing [bangumi](plugins/bangumi) plugin. Personal records are local to the site and speaker. They do not change accounts on either platform. Replies in a room are public.

**Admin schedule and health checks:** Anime Tracker 2.2.0 requires MofuBot 0.2.16 or later. Enable it and open **Anime schedule** in the sidebar (under **More** on mobile); on MofuBot 0.2.30+ it also reports source health to plugin diagnostics. **Check and load schedule** checks Bangumi, the Bilibili schedule and the configured posts source (Bilibili or RSSHub) using sample UID `946974` for posts. The page shows the last check time and lets you browse the week without any new upstream requests. It never reads personal watchlists, follows or unread posts.

- `/bangumi` defaults to today in Beijing. Use `today`, `tomorrow`, `yesterday`, `mon` through `sun` or `week`, optionally followed by a page number. `/bangumi week 2` shows page two. A scheduled broadcast does not guarantee availability.
- `/bangumi_search Cowboy Bebop` finds anime IDs. Use `/follow_anime #400602` or an exact title to start tracking. `/watch_progress #400602 8` records eight episodes watched. `/watch_detail #400602` shows upcoming episodes in sequence.
- `/watchlist` takes an optional filter (`watching`, `paused`, `finished`, `dropped`) and page. `/watch_calendar` defaults to the week; `/watch_calendar today` filters by day. Keep up to 100 shows. Use `/watch_pause`, `/watch_resume`, `/watch_finish`, `/watch_drop` (retain progress) or `/watch_remove` (delete), followed by the ID.
- `/bili` shows usage. `/bili 946974` shows up to five recent posts. `/bili_follow 946974` starts tracking without replaying past posts; on MofuBot 0.2.28+ with the optional `schedule` and `notify` permissions granted, new posts are also pushed automatically. Use `/bili_list` or `/bili_unfollow 946974` to manage up to eight creators. `/bili_updates [UID]` checks for new posts manually and marks up to three displayed posts per creator as read.

If Bangumi is unavailable, `/bangumi` reports why and connects directly to Bilibili's public anime schedule. This covers only Bilibili releases and cannot supply Bangumi IDs or match personal watchlists. For the full schedule and search, check access to `https://api.bgm.tv/calendar` from the MofuBot host or container. If needed, set `HTTPS_PROXY` for MofuBot and restart it.

Search terms and subject IDs go to Bangumi. Episode lookup also sends the number watched as an offset. Bilibili receives the public creator UID without login credentials and may rate-limit anonymous access. An administrator may instead set `rsshub_base_url` to a trusted public HTTPS instance serving `/bilibili/user/dynamic/<UID>`. Use only authorized public sources, without credentials in the URL. Both Bilibili modes use direct connections without a proxy.

## Group moderation

For Telegram groups only. Needs MofuBot 0.2.35 or later.

1. In Telegram, make the bot an admin who can delete messages and ban users. In MofuBot, turn on speaking in groups for that account, or it can't see group messages.
2. Install and enable the plugin for that group. Each admin has to message the bot once before it can send them reports.
3. Open **Group moderation** and watch the log for a few days. During a **trial run**, automatic rules only log what they would do. Ads and join timeouts do not trigger penalties. When nothing is flagged by mistake, choose **Start for real** under **Rules**.

| What | How |
| --- | --- |
| Spotting ads | Looks at text, names, forwards, quotes, links, buttons, polls and contact cards, including split-up words, look-alike letters, QR codes in pictures and messages edited into ads. One suspicious word is never enough |
| Who is left alone | Owners, admins, people you trust, and members who have been around for 7 days and 20 messages. GitHub and other common links are allowed |
| What happens | First time: delete. Second: mute for a day. Third: mute until an admin decides on a ban. All of it can be changed |
| Join check | Off by default. Newcomers press a button within 5 minutes before they can talk. Those who don't are removed and may rejoin |
| Reports | Reply to a message with `/report`. The bot tells you whether an admin received the report. Repeated reports of the same message do not trigger repeated alerts |
| Admin commands | Reply to a message or add `@username`: `/mute 2h`, `/ban`, `/ban 7d`, `/kick`, and `/pardon` to lift mutes and bans |

If a username cannot be verified, reply to the original message. You can also lift a restriction with the ID from the receipt or log, e.g. `/pardon telegram:123456`. If only one restriction was lifted, retry the remaining action.

**A ban makes everything the person said in the group disappear, and lifting it doesn't bring it back.** That's how Telegram works, so nobody is banned automatically by default. Deleted messages can't be restored either. Undo only lifts mutes and bans.

The log keeps names and the first 300 characters of a message for 90 days. The plugin makes no network requests of its own. With the optional model permission, pictures from people who aren't long-time members go to your configured vision model, up to 50 per group per day, which costs money. Without it, only QR codes are read, on your own machine, using [gozxing](https://github.com/makiuchi-d/gozxing). Replies in chat are in Chinese.
## Configuration and data

**Daily Rhythm** defaults to `Asia/Shanghai` and a standard schedule, with early and late options. Set colds to `auto` for occasional episodes, `off` to disable them, or a local start date such as `2026-12-01` (sore throat on day one, rest on day two, recovering on day three, back to normal on day four). On MofuBot 0.2.27+ it exposes lazy state snapshots that lower unsolicited group chat during sleep and feed energy and voice cues into dynamic speech while keeping DMs, mentions and admin actions responsive; older hosts automatically receive the conversation context fallback. It runs locally per site and persona ID without reading chat history or adding an admin page.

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
