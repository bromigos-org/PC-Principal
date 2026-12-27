# PC-Principal

[![CI](https://github.com/bromigos-org/PC-Principal/actions/workflows/ci-tests.yml/badge.svg?branch=main)](https://github.com/bromigos-org/PC-Principal/actions/workflows/ci-tests.yml)
[![Go 1.27](https://img.shields.io/badge/go-1.27-00ADD8?logo=go&logoColor=white)](go.mod)
[![License: Apache 2.0](https://img.shields.io/badge/license-Apache%202.0-blue)](LICENSE)

PC-Principal is the Bromigos Discord bot. It is written in Go on top of
[discordgo](https://github.com/bwmarrin/discordgo).

It chats with members through an OpenAI-compatible LLM endpoint. It remembers
conversations through [ECHOMANCER](https://github.com/bromigos-org/echomancer),
the Bromigos memory service, an open-source project of its own. It also runs
a few community helpers, such as temporary voice channels and an anonymous
vent channel.

The same program can run in BRODEC rooms instead of on Discord. There it
keeps far less: see [BRODEC](#brodec).

> **Status: active.** The bot ships continuously from `main`. Every push to
> `main` builds a new container image, and the running bot picks it up. See
> [Build and deploy](#build-and-deploy).

## What it does

- **Conversations.** Mention the bot to talk to it. It replies with help from
  an LLM, recent channel history and recalled memory.
- **Threaded chats.** `chat <topic>` opens a thread. The bot answers every
  message in it for 24 hours after the last one. This needs Dragonfly.
- **Commands.** A small set of mention commands, listed below.
- **Temporary voice channels.** Joining the `=Join To Start Game` voice channel
  creates a personal voice channel. The bot deletes it when it empties.
- **Anonymous venting.** A post in the `vent-anonymously` forum is deleted
  and reposted by the bot. Replies in that post are reposted as "Anonymous".
  Reposts ping nobody. The bot tells its anonymous posts by their owner (it
  owns the posts it made), so this holds across restarts. Nothing in the
  forum is ever sent to ECHOMANCER: no message, reaction, attachment, link or
  post, live, in the startup snapshot or in backfill, and the bot does not
  answer there. A message in a channel the bot cannot look up is treated the
  same way, since it may be in the forum.
- **Ambient replies.** The bot can join a conversation without being
  mentioned. This is off by default and rate-limited when on.
- **Event ingestion.** The bot sends Discord activity to ECHOMANCER as structured
  events. This covers messages, reactions, channels, threads, roles, members,
  links and attachments. It does this whether or not it replies. The
  `vent-anonymously` forum's posts are left out (see above).
- **History backfill.** On startup the bot can import older channel history
  into ECHOMANCER. This is off by default.

### Commands

Every command starts with a mention of the bot.

| Command | What it does |
|---|---|
| `@PC-Principal help` | Lists the commands. |
| `@PC-Principal ping` | Replies "Pong!". |
| `@PC-Principal hey <message>` | Asks the bot something. Same as a plain mention. |
| `@PC-Principal chat <topic>` | Starts a threaded conversation on a topic. |
| `@PC-Principal memory` | DMs you what the bot remembers about you. Off unless `DISCORD_MEMORY_COMMANDS_ENABLED=true`. |
| `@PC-Principal forget` | Erases what the bot remembers about you, after you confirm with `forget confirm`. Off unless `DISCORD_MEMORY_COMMANDS_ENABLED=true`. |
| `@PC-Principal mpost #channel <message>` | Posts a message to a channel of the same server as the bot. Moderators only. |
| `@PC-Principal mdelete <n>` | Deletes the last `n` messages in the channel, at most 100, and says how many it deleted. Moderators only. |

A mention with no recognized command is treated as a conversation.

If `ALLOWED_ROLES` is set, only members with one of those roles get a reply
from mentions and threads. If it is empty, everyone does.

`mpost` and `mdelete` are for moderators, whatever `ALLOWED_ROLES` says. A
moderator is a member who has Discord's Manage Messages permission in the
channel the command acts on (for `mpost`, the channel it posts to; in a
thread, the channel the thread belongs to). No role replaces that
permission, and none is needed besides it (`MODERATOR_ROLES` is no longer
read). The server owner always qualifies. Everyone else gets a short
refusal. Neither command works from a direct message or into another
server. A post by `mpost` never pings @everyone, @here or roles, whoever
wrote it; it pings only people it names.

### What the bot remembers about you

`memory` and `forget` let a member see and erase what ECHOMANCER keeps under
their Discord user ID. Both are off unless `DISCORD_MEMORY_COMMANDS_ENABLED`
is `true`; while off, they are not listed and a mention of them is a
conversation. Both answer only by DM, and the DM pings no one. If the bot
cannot DM you, it says so in the channel and nothing else. Like every
command, they pass the `ALLOWED_ROLES` gate first.

- **`memory`** lists up to 25 of your records, and how many there are, from
  the place you asked in: the server, or your DMs with the bot when you ask
  there. It calls `POST /v1/memories/list` with the service token, scoped to
  your user ID, so it never shows anyone else's records.
- **`forget`** first asks ECHOMANCER what would go (a dry run) and tells you,
  in every server and in your DMs. **`forget confirm`** erases it. It calls
  `POST /v1/scope/purge` with your own user ID only, never one named in the
  message. This cannot be undone.

Erasing needs two things besides the switch. The bot needs ECHOMANCER's admin
operator token in `ECHOMANCER_ADMIN_OPERATOR_TOKEN`, and the ECHOMANCER
service must have `ECHOMANCER_SCOPE_PURGE_ENABLED=true`. Without them,
`forget` erases nothing and says it is not set up, or that the service
refused. The admin operator token can do more than erase on ECHOMANCER (for
example apply dedup), so set it only where the bot runs. `forget` does not
touch the short chat history kept in Dragonfly.

## How it works

```mermaid
flowchart LR
    Discord[Discord gateway and API]
    Bot[PC-Principal]
    Dragonfly[(Dragonfly or Redis)]
    LLM[LLM endpoint]
    Echomancer[ECHOMANCER HTTP API]
    Neo4j[(Neo4j)]

    Discord --> Bot
    Bot --> Dragonfly
    Bot --> LLM
    Bot --> Echomancer
    Echomancer --> Neo4j
```

- **Discord** delivers messages and server events to the bot.
- **The LLM endpoint** generates replies. The bot calls
  `POST <LITELLM_BASE_URL>/chat/completions` with the model `gemma4`. Any
  OpenAI-compatible endpoint works. The project uses
  [LiteLLM](https://github.com/BerriAI/litellm).
- **Dragonfly** keeps short-term state. That covers the last 40 messages of
  each channel and thread, ambient reply state and backfill cursors. History
  expires after 24 hours idle. Any Redis-compatible server works.
- **ECHOMANCER** stores and recalls long-term memory. The bot only talks to it
  over HTTP. It never connects to Neo4j itself.

### Memory boundary

The bot captures Discord context and assembles prompts. ECHOMANCER owns memory
policy. That means ECHOMANCER decides scope, redaction and what is safe to recall.

For each conversation turn the bot does the following.

1. It builds a memory scope. The scope names the tenant, agent, session, user,
   guild and channel.
2. It sends one `POST /v1/memory/context` request with that scope and the
   user's message.
3. ECHOMANCER returns labeled sections such as `short_term`, `long_term` and
   `reasoning`. The bot renders them in the order ECHOMANCER returns them, under
   `Relevant reviewed memory context:`.
4. If ECHOMANCER returns no `short_term` section, the bot adds recent history from
   Dragonfly instead.
5. After it replies, the bot writes the user turn and its own turn back to
   ECHOMANCER.

```mermaid
sequenceDiagram
    participant U as Discord user
    participant B as PC-Principal
    participant D as Dragonfly
    participant G as ECHOMANCER
    participant L as LLM

    U->>B: Mention or thread message
    B->>D: Read recent history
    B->>G: POST /v1/memory/context
    G-->>B: Labeled memory sections
    B->>L: Prompt with history, memory and skills
    L-->>B: Reply
    B->>G: Write both turns and the reasoning trace
    B-->>U: Reply in Discord
```

Guild conversations recall with guild scope. That lets the bot answer
questions about activity in other channels of the same server. Direct messages
stay scoped to the one user.

Reviewed skills are a separate prompt section. They are never mixed into
memory recall.

The bot also records reasoning traces through ECHOMANCER. A trace is a lifecycle
record of start, steps, tool calls and completion. ECHOMANCER keeps raw reasoning
text out of recall.

### When something is down

The bot degrades instead of crashing.

| Missing piece | What happens |
|---|---|
| ECHOMANCER | Replies go out without long-term memory. Writes are logged and skipped. |
| Dragonfly | History does not persist, and `chat` threads get no follow-ups. Ambient replies and backfill are skipped. |
| LLM endpoint | The bot replies with an error message in the channel. |
| `DISCORD_BOT_TOKEN` | The bot logs a warning and exits. |
| Discord gateway | The library reconnects on its own. If the gateway stays silent for 5 minutes, `/health` fails; after 7 minutes the bot exits so it gets restarted. |

## Run it locally

You need:

- Go 1.27 or later. With an older Go, prefix commands with
  `GOTOOLCHAIN=go1.27.3` to fetch the right toolchain.
- A Discord bot token. In the Discord developer portal, turn on the Message
  Content, Server Members and Presence intents.
- An OpenAI-compatible chat endpoint and its API key.
- Optionally, a Dragonfly or Redis server, and an ECHOMANCER instance.

Put your settings in a `.env` file at the repo root. The bot loads it on
startup, and git ignores it.

```bash
DISCORD_BOT_TOKEN=your-bot-token
LITELLM_BASE_URL=http://localhost:4000
LITELLM_API_KEY=your-llm-key
DRAGONFLY_ADDR=localhost:6379
```

Then start the bot.

```bash
go run ./cmd/pc-principal/
```

The bot connects to Discord and logs `Bot is now running. Press CTRL-C to
exit.` A health server also starts on port 8080. See
[Health checks](#health-checks).

## Configuration

All settings are environment variables. Booleans are on only when set to
`true`.

`ALLOWED_ROLES` is read before `.env` loads. Set it in the real environment,
not in `.env`.

### Core

| Variable | Default | Purpose |
|---|---|---|
| `DISCORD_BOT_TOKEN` | none | Discord bot token. Required. |
| `LITELLM_BASE_URL` | none | Base URL of the chat completions endpoint. |
| `LITELLM_API_KEY` | none | API key for that endpoint. |
| `DRAGONFLY_ADDR` | none | `host:port` of Dragonfly or Redis. |
| `ALLOWED_ROLES` | empty | Comma-separated role IDs allowed to talk to the bot. |

### Memory

| Variable | Default | Purpose |
|---|---|---|
| `ECHOMANCER_ENABLED` | `false` | Turns on ECHOMANCER recall, write-back and event ingestion. |
| `ECHOMANCER_SERVICE_URL` | none | Base URL of the ECHOMANCER API. |
| `ECHOMANCER_SERVICE_TOKEN` | none | Bearer token for ECHOMANCER. |
| `ECHOMANCER_TENANT_ID` | `bromigos` | Tenant the bot reads and writes under. |
| `ECHOMANCER_ADMIN_OPERATOR_TOKEN` | none | ECHOMANCER's admin operator token. Only `forget` uses it, to erase a member's records. |

Memory stays off unless the enable flag is `true` and a service URL and
token are set. Each of the three can come from its new `ECHOMANCER` name or
from its old name below.

The names these settings had before the memory service was renamed,
`GNOSIS_ENABLED`, `GNOSIS_SERVICE_URL`, `GNOSIS_SERVICE_TOKEN`,
`GNOSIS_TENANT_ID` and `DISCORD_HISTORY_BACKFILL_GNOSIS_BATCH_SIZE`, still
work. Each is read only when its new `ECHOMANCER` name is unset or empty.

### Optional features

| Variable | Default | Purpose |
|---|---|---|
| `DISCORD_AMBIENT_REPLIES_ENABLED` | `false` | Lets the bot reply without a mention. Needs Dragonfly. |
| `DISCORD_HISTORY_BACKFILL_ENABLED` | `false` | Imports channel history into ECHOMANCER on startup. Needs Dragonfly. |
| `DISCORD_ATTACHMENT_COPY_ENABLED` | `false` | Copies attachment files to S3 storage, not just their metadata. |
| `DISCORD_MEMORY_COMMANDS_ENABLED` | `false` | Turns on the `memory` and `forget` commands. See [What the bot remembers about you](#what-the-bot-remembers-about-you). |

### History backfill tuning

| Variable | Default |
|---|---|
| `DISCORD_HISTORY_BACKFILL_AGENT_ID` | `pc-principal` |
| `DISCORD_HISTORY_BACKFILL_MAX_CHANNELS` | `25` |
| `DISCORD_HISTORY_BACKFILL_MAX_MESSAGES_PER_CHANNEL` | `500` |
| `DISCORD_HISTORY_BACKFILL_ECHOMANCER_BATCH_SIZE` | `25` (at most `100`) |
| `DISCORD_HISTORY_BACKFILL_REQUEST_DELAY` | `250ms` |
| `DISCORD_HISTORY_BACKFILL_BACKOFF` | `1s` |
| `DISCORD_HISTORY_BACKFILL_MAX_ATTEMPTS` | `3` |

### Discord release watcher

Set `DISCORD_RELEASE_WATCH_ENABLED=true` to check public GitHub releases at
startup and every 15 minutes. The default projects are `bromigos` and
`echomancer`. Set `DISCORD_RELEASE_WATCH_REPOS` to a comma-separated list of
repository names under `bromigos-org` to watch a different set. Requests use
GitHub's anonymous public API.

The watcher needs `DRAGONFLY_ADDR`. On its first poll, it records existing
published releases, including prereleases. It keeps each release ID in the
Redis-compatible store without expiration, so a bot restart using the same
store remembers them.

To announce releases, set `DISCORD_RELEASE_WATCH_CHANNEL_ID` to the ID of
the server text channel the admins choose, give the bot View Channel and
Send Messages there, and restart the bot. Each previously unseen release
gets a short post with the version, an excerpt of the release notes and the
GitHub link. Discord mentions are disabled for these posts. With an empty
store, existing releases are also new to the watcher. With no channel ID it
only tracks releases. The watcher defaults to off, which makes no release
API requests or announcements.

Discord rejections such as missing permissions are retried on a later poll.
The watcher records the release ID before sending to prevent duplicate
announcements. If the bot stops during sending or Discord's response is lost,
the release can be missed because the watcher keeps the ID.

A project GitHub cannot find, or an answer such as the anonymous rate limit,
is logged and records nothing for that project; the other projects are still
read, and the next poll picks up where it left off. The watcher reads every
page of a project before recording any of it, so a page that fails records
nothing for that project. It does not follow GitHub's redirect for a renamed or
transferred repository; that read fails until the name in
`DISCORD_RELEASE_WATCH_REPOS` is updated.

### How events reach ECHOMANCER

Events go to `POST /v1/events/batch`, at most 100 per request. ECHOMANCER handles
the events of a batch one after another, so a larger batch needs longer.

- **Live events** (a message, a reaction, a channel or member change) are
  sent once, with the same 5 second timeout as every other ECHOMANCER call. A slow
  ECHOMANCER never holds up a reply.
- **The startup snapshot and the history backfill** send batches of 25. A
  batch is allowed 5 seconds plus 1 second for every event after the first.
  A batch that times out or hits a server error is sent again, up to 3
  times, with a growing wait in between. If it still fails, the rest of that
  snapshot or backfill run is dropped and picked up on the next start.

Sending a batch again is safe. Every event carries an idempotency key, and
ECHOMANCER answers `duplicate` for the events it already has, including those of
a request the bot had stopped waiting for.

### Attachment copy

These apply only when `DISCORD_ATTACHMENT_COPY_ENABLED=true`. The endpoint and
both keys are required. Without them, attachment events keep metadata only.

| Variable | Default |
|---|---|
| `DISCORD_ATTACHMENT_S3_ENDPOINT` | none |
| `DISCORD_ATTACHMENT_S3_ACCESS_KEY_ID` | falls back to `AWS_ACCESS_KEY_ID` |
| `DISCORD_ATTACHMENT_S3_SECRET_ACCESS_KEY` | falls back to `AWS_SECRET_ACCESS_KEY` |
| `DISCORD_ATTACHMENT_S3_REGION` | falls back to `AWS_REGION` |
| `DISCORD_ATTACHMENT_S3_PATH_STYLE` | `true` |
| `DISCORD_ATTACHMENT_STORAGE_PROVIDER` | `rustfs` |
| `DISCORD_ATTACHMENT_COPY_BUCKET` | `pc-principal-discord-media` |
| `DISCORD_ATTACHMENT_COPY_MAX_SIZE_BYTES` | `25000000` |
| `DISCORD_ATTACHMENT_COPY_CONTENT_TYPES` | common image, video, PDF and text types |
| `DISCORD_ATTACHMENT_COPY_TIMEOUT` | `10s` |

Keep tokens and keys in a secret manager. Never commit them.

## BRODEC

With `PCP_PLATFORM=brodec` the program runs PC Principal in
[BRODEC](https://brodec.ai) rooms instead of on Discord. It is the same
character and the same brain (`internal/core`) behind a second front end
(`internal/brodec`). One process serves one platform. To be on both, run
two.

BRODEC rooms are end-to-end encrypted, so the bot does not connect to BRODEC
itself. BRODEC's bot gateway runs beside it, holds the bot's keys, and does
the decrypting and encrypting. This program holds no keys. The gateway POSTs
each event meant for the bot to an HTTP endpoint here, signed, and carries
out the actions the bot answers with.

### What it does there

- **Conversations.** Mention him or reply to him in a group, or write to him
  in a direct message. He answers in character, as a reply to your message.
- **`/help`.** A card that lists the commands, with two buttons: PRIVACY and
  WHAT I SEE. Only the person who taps one sees its answer.
- **`/ping`.** Replies "Pong!".
- **`/poll Question | A | B ...`.** A card with a bar and a button for each
  of 2 to 10 choices. A tap is confirmed privately and the card updates for
  everyone. Each person has one vote and can change it. Nobody can see who
  voted for what. A poll runs for 7 days and survives a restart.

Nothing else from Discord is there: no threads, no voice channels, no vent
channel, no ambient replies, no event ingestion, no backfill.

`brodec/commands.json` is the commands manifest. Paste it into the bot's
COMMANDS tab at the BRODEC developer portal (MANIFEST, USE THIS, SAVE), so
that the apps offer the commands after `/`. A test keeps it in step with the
commands in the code.

### Privacy

This is what the code does. The PRIVACY button says the same in the room.

- **He only gets what is addressed to him.** In a group that is a message
  that mentions him or replies to him, one of his commands, or a tap on one
  of his buttons. In a direct message it is every message. A group message
  that does not address him is dropped unread if the gateway ever hands one
  over.
- **Short context only.** For each room he keeps what was said to him and
  what he answered: at most 12 messages, erased 2 hours after the last one.
  Discord keeps 40 messages for 24 hours. A message you replied to is shown
  to the model for that one answer and is not kept.
- **No long-term memory.** ECHOMANCER is never called in this mode. The memory
  settings are not even read, so nothing here knows where ECHOMANCER is or holds
  a token for it. Nothing is ingested,
  nothing is backfilled, and nothing crosses between rooms or between BRODEC
  and Discord. The store keys differ too: `conversation:brodec:...` and
  `brodec:...` here, against `conversation:guild:...`, `conversation:dm:...`
  and `ambient:discord:...` on Discord.
- **The model.** What is said to him goes to the chat endpoint at
  `LITELLM_BASE_URL`, with the sender's Matrix ID as the speaker's label. The
  gateway gives him no names. Set `BRODEC_AI_WHERE` so that the PRIVACY text
  says truthfully where that model runs.
- **Polls.** A poll keeps its question, its choices, the command that
  started it, and one keyed hash per voter in place of the voter's ID, so a
  vote can be changed. All of it is erased after 7 days.
- **Logs.** This front end writes no message text and no sender ID to its
  logs. An error from the chat endpoint is logged as the endpoint worded it.

### Where he answers

The gateway joins every room the bot is invited to, and anyone can message
him. So he answers only where he has been allowed:

- in the groups listed in `BRODEC_ALLOWED_ROOMS`
- in direct messages from the people in `BRODEC_ALLOWED_DM_USERS` and
  `BRODEC_ADMINS`

Anywhere else he says one fixed line, at most once a day per room, and the
model is never called. With all three lists empty he answers nobody.

### BRODEC settings

| Variable | Default | Purpose |
|---|---|---|
| `PCP_PLATFORM` | `discord` | `brodec` starts the BRODEC front end instead of Discord. Any other value stops the program. |
| `BRODEC_GATEWAY_DATA` | none | The gateway's data directory, shared read-only with the bot. Required. The bot reads `webhook-public-key` and `local-api-token` there. |
| `BRODEC_GATEWAY_URL` | `http://127.0.0.1:8788` | The gateway's local API. |
| `BRODEC_LISTEN` | `127.0.0.1:8081` | Where the event endpoint listens. The path is `/brodec/events`. |
| `BRODEC_GATEWAY_PUBLIC_KEY` | none | The gateway's public key itself (base64). When set, the key file is not read. |
| `BRODEC_ALLOWED_ROOMS` | empty | Room IDs he answers in, separated by commas or spaces. |
| `BRODEC_ALLOWED_DM_USERS` | empty | Matrix IDs he answers in direct messages. |
| `BRODEC_ADMINS` | empty | Matrix IDs of the people who run him. They are answered in direct messages too. |
| `BRODEC_BOT_HANDLE` | `pc_principal` | His handle. A mention of it is cut out of what goes to the model. |
| `BRODEC_BOT_NAME` | `PC Principal` | His name, cut out the same way. |
| `BRODEC_BOT_USER_ID` | none | His Matrix ID, cut out the same way. Optional. |
| `BRODEC_AI_WHERE` | `an AI model on Bromigos' own servers` | Finishes "What you say to me goes to ..." in the PRIVACY text. Change it if your model runs elsewhere. |

`LITELLM_BASE_URL`, `LITELLM_API_KEY` and `DRAGONFLY_ADDR` mean what they
mean on Discord. `DRAGONFLY_ADDR` is required here: the short context, the
polls and the once-a-day line are kept there. `DISCORD_BOT_TOKEN`,
`ALLOWED_ROLES` and every memory (`ECHOMANCER_*`, or the old `GNOSIS_*`) and
`DISCORD_*` setting are ignored.

The token of the gateway's local API is a secret. It stays in the gateway's
data directory and is never put in the environment.

### Run it beside the gateway

1. Run BRODEC's bot gateway with its webhook URL set to
   `http://127.0.0.1:8081/brodec/events` and a data directory that persists.
2. Run this program on the same host or in the same pod, so that both reach
   each other over loopback. Give it the gateway's data directory read-only,
   as the same user: the token file is readable by its owner only.

```bash
PCP_PLATFORM=brodec
BRODEC_GATEWAY_DATA=/path/to/the/gateway/data
BRODEC_ALLOWED_ROOMS='!yourRoomId:brodec.ai'
LITELLM_BASE_URL=http://localhost:4000
LITELLM_API_KEY=your-llm-key
DRAGONFLY_ADDR=localhost:6379
```

The two can start in either order. The endpoint refuses everything that is
not signed by the gateway: a bad signature, a missing header, or a timestamp
more than 5 minutes off gets `401`. Until the gateway has written its public
key the endpoint answers `503`, and the gateway tries again.

Answers that need no model (`/help`, `/ping`, `/poll`, a tap) go back in the
endpoint's answer. A conversation is answered through the gateway's local
API once the model has replied. What he sends is clamped to the platform's
limits before it leaves: a card's title, text, fields, rows and buttons, and
at most 4 messages of 2000 bytes for one answer. Sends are paced to the
platform's room limits: one a second with bursts of five, at most 20 a
minute per room, and 30 a second overall.

## Who may have a thread read

When a member mentions the bot, talks in a `chat` thread or is answered
in a thread, the bot reads the recent messages of the channel they wrote
in to know who has been talking. In a thread, PC-Principal#96 makes it
read them only through the check PC-Principal#67 added, for the member
who wrote the message. If the check refuses, the bot still answers, but
reads nothing from the thread, and it posts no refusal or timeout notice.
In an ordinary channel and in direct messages the recent messages are read
as before. Before the read, the bot asks Discord whether the channel is a
thread; if Discord does not answer, it reads nothing. The thread-summary
command the check was first written for is not in this repository (see
`docs/reviews/2026-12-20-thread-summary-refs.md`).

What follows is what the check does for a member. The
check asks Discord at that moment and does not trust what the bot
remembers. It reads the thread, its parent channel, the server and the
asking member, and lets the history be read only when all of these hold:

- The bot can see the thread and its parent channel.
- The asking member has View Channel and Read Message History in the
  thread's parent channel. Threads take their permissions from that
  channel. The member's roles and the channel's overwrites count the way
  Discord counts them. The server owner and administrators always have
  both.
- In a private thread, the member has been added to the thread, unless
  they have Manage Threads. The server owner and administrators
  can read a private thread without being added to it: Discord gives them
  Manage Threads along with every other permission. Administrator counts
  only when one of the member's server roles grants it: a channel
  overwrite that allows Administrator does not make a member an
  administrator.
- A member who is timed out keeps only View Channel and Read Message
  History, as Discord allows. So a timed-out moderator cannot use Manage
  Threads to read a private thread they were not added to. The server
  owner and administrators are exempt, and can still read it.

If any of these fails, the check refuses, and
the bot reads nothing from the thread. The same happens when one of the
check's reads from Discord fails: Discord refuses it, it errors, or it
runs past the Discord library's time limit.

That limit is 20 seconds for each request. The bot makes its Discord
session with the library's defaults and does not change them. The library
is discordgo, at the version `go.mod` pins
(`v0.29.1-0.20260214123928-f43dd94faaac`); its `New` sets
`Client: &http.Client{Timeout: (20 * time.Second)}` (line 46 of its
`discord.go`).

The check itself never retries and never falls back to what the bot
remembers; asking again runs it again. The library retries some answers on
its own before the check sees them, as it does for every request the bot
makes: a 502 Bad Gateway up to 3 more times (`MaxRestRetries: 3`, line 45
of `discord.go`), and a 429 rate limit after the wait Discord asks for
(`ShouldRetryOnRateLimit: true`, line 42). A request that runs out of time
is not retried: the library returns the error as soon as `Client.Do` fails
(`RequestWithLockedBucket` in its `restapi.go`), and the check refuses.

Three dated review records are historical: they describe the repository as it
was on the day they were written, and they are kept as written, not updated.
`docs/reviews/2026-12-20-thread-summary-refs.md` lists the refs the remote
advertised on 2026-12-20, and `docs/reviews/2026-12-15-thread-summary-refs.md`
those it advertised on 2026-12-15. `docs/reviews/2026-12-09-readme.md` reviewed this
README at commit `f4bc0d9`, so its README line numbers and quotes are those
of that commit, before this section existed. What the check does today is
pinned by the tests PC-Principal#67 added, which `go test ./...` runs:
[the permission rule tests](internal/commands/thread_history_guard_test.go)
(run against a fake Discord that refuses what Discord refuses) and
[the history access tests](internal/commands/thread_history_access_test.go)
(history is read only after every check passes, and not at all when Discord
denies the bot or the member is not in the private thread). PC-Principal#87
added [the owner and administrator tests](internal/commands/thread_history_guard_admin_test.go):
the server owner and an administrator read a private thread they were not
added to, a timed-out administrator too, and a member given Administrator
only by a channel overwrite is still asked for membership. PC-Principal#96
added [the command tests](internal/commands/discord_command_history_test.go):
the command reads no thread history for a member who may not read it, and
reads it for one who may.

## Test

```bash
go test ./...
```

The main test areas are listed below.

- `internal/core/` covers prompt assembly, memory scopes and rendering, and
  the routing of a message to one handler.
- `internal/commands/` covers the Discord handlers end to end, including
  degradation when a service is down.
- `internal/brodec/` covers the BRODEC front end against the gateway's own
  wire fixtures (`testdata/wire`): signatures, every kind of delivery, the
  allowlists, the short context, card limits, pacing and polls.
- `internal/characterization/` compares what the bot does for fixed messages
  with recorded transcripts. A change that is meant to leave Discord
  behaviour alone must leave them untouched.
- `internal/memory/` covers the ECHOMANCER client contract.
- `internal/backfill/`, `internal/run/` and `internal/discordevent/` cover
  event capture and backfill.

## Build and deploy

The `Dockerfile` builds a static binary into a small Alpine image. It exposes
port 8080.

```bash
docker build -t pc-principal .
docker run --env-file .env -p 8080:8080 pc-principal
```

CI lives in `.github/workflows/ci-tests.yml`.

- Every push and pull request to `main` runs `go vet ./...`,
  `go test -v ./...` and `govulncheck ./...`. A known vulnerability that the
  code can reach fails the run.
- A push to `main` that passes the tests builds and pushes
  `ghcr.io/bromigos-org/pc-principal`. It is tagged with the commit SHA and
  `latest`.

The production bot runs on Kubernetes and tracks the `latest` tag. **Merging to
`main` deploys.** Add `[skip ci]` to a docs-only commit to skip the build.

Keep new features behind their flags until ECHOMANCER is ready for them. To roll
back, revert the smallest change and push. If a memory change needs backing
out, revert the bot and ECHOMANCER together.

## Health checks

`GET /health` and `GET /healthz` on port 8080 return JSON like this.

```json
{"status": "ok", "checks": {"discord": "ready", "dragonfly": "ok", "gateway": "connected, heartbeat ack age 12s"}, "checkedAt": "2026-10-09T17:00:00Z"}
```

- `200` with `"status": "ok"` while the Discord gateway is connected and
  Discord keeps acknowledging heartbeats.
- `200` with `"status": "degraded"` when Dragonfly is unreachable, or when the
  gateway has gone quiet but is still inside its allowance. A restart fixes
  neither.
- `503` with `"status": "unhealthy"` once the gateway has been silent for
  more than 5 minutes: no connection, or a connection on which Discord has
  stopped acknowledging heartbeats. Point a Kubernetes liveness probe at
  `/health` and the pod is restarted when the bot is running but offline.

On BRODEC (`PCP_PLATFORM=brodec`) the same paths report the gateway in place
of Discord.

```json
{"status": "ok", "checks": {"gateway": "ready", "gateway_key": "loaded", "last_delivery": "2026-11-09T21:40:00Z", "dragonfly": "ok"}, "checkedAt": "2026-11-09T21:41:00Z"}
```

- `gateway` is `ready` when the gateway's local API answers, which it does
  once the gateway is signed in and delivering. Otherwise it is
  `unreachable` or `not_ready`.
- `gateway_key` is `loaded`, `missing` (the gateway has not written its key
  file yet) or `mismatch` (the gateway signs with another key than the one
  the bot checks with, so every delivery is refused).
- The answer is always `200`, with `"status": "degraded"` when something is
  off. The gateway is a separate process, and restarting the bot does not
  bring it back.

The Discord bot also watches itself. After 90 seconds of silence it logs the gateway
state and the heartbeat's age on every check. At 5 minutes it logs a
goroutine dump, which shows where a reconnect is stuck. At 7 minutes it exits
with status 1, so a supervisor without a health probe (`docker run
--restart`, systemd) restarts it too. While all is well it logs one status
line every 15 minutes, and the Discord library's connect, resume and
reconnect messages are logged as they happen.

## Project layout

| Path | Contents |
|---|---|
| `cmd/pc-principal/` | Entry point. |
| `internal/run/` | Startup, the platform switch, Discord event handlers and the health server. |
| `internal/gateway/` | Watchdog for the Discord gateway connection. |
| `internal/core/` | The bot's brain, free of any chat platform: persona, conversation, prompt assembly, memory recall and message routing. |
| `internal/commands/` | The Discord front end: mention commands, voice channels, anonymous vent, and the adapter between Discord and the core. |
| `internal/brodec/` | The BRODEC front end: the signed event endpoint, the client of the gateway's local API, allowlists, `/help`, `/ping` and `/poll`. |
| `brodec/commands.json` | The commands manifest for the BRODEC developer portal. |
| `internal/characterization/` | Recorded transcripts of the Discord conversation paths, as tests. |
| `internal/memory/` | HTTP client for ECHOMANCER. |
| `internal/discordevent/` | Turns Discord events into ECHOMANCER events. |
| `internal/backfill/` | History backfill worker. |
| `internal/vent/` | Which channels are the anonymous vent forum and its posts, read from Discord itself. |
| `internal/ambient/` | Ambient reply rules and rate limits. |
| `internal/llm/` | Chat completions client. |
| `internal/store/` | Dragonfly-backed conversation history. |
| `internal/preflight/` | Startup checks for missing intents and permissions. |

## Where the guide is backed in the code

Each row below names a line of this README or of the code, the text that
must be on that line, and what it shows. The line numbers hold as of this
section's commit; the check at the end of this section finds a row whose
line has moved or changed.

### Who may use `mpost` and `mdelete`

What the guide says (the command table, the `ALLOWED_ROLES` paragraph, the
moderator paragraph and the `ALLOWED_ROLES` setting):

Lines 61 to 77 of this README, in full (63 and 65 are blank lines):

```text
| `@PC-Principal mpost #channel <message>` | Posts a message to a channel of the same server as the bot. Moderators only. |
| `@PC-Principal mdelete <n>` | Deletes the last `n` messages in the channel, at most 100, and says how many it deleted. Moderators only. |

A mention with no recognized command is treated as a conversation.

If `ALLOWED_ROLES` is set, only members with one of those roles get a reply
from mentions and threads. If it is empty, everyone does.

`mpost` and `mdelete` are for moderators, whatever `ALLOWED_ROLES` says. A
moderator is a member who has Discord's Manage Messages permission in the
channel the command acts on (for `mpost`, the channel it posts to; in a
thread, the channel the thread belongs to). No role replaces that
permission, and none is needed besides it (`MODERATOR_ROLES` is no longer
read). The server owner always qualifies. Everyone else gets a short
refusal. Neither command works from a direct message or into another
server. A post by `mpost` never pings @everyone, @here or roles, whoever
wrote it; it pings only people it names.
```

| Line | Text on it | What it shows |
|---|---|---|
| `README.md:61` | `mpost #channel <message>` | The guide lists `mpost` as moderators only. |
| `README.md:62` | `mdelete <n>` | The guide lists `mdelete` as moderators only. |
| `README.md:64` | `A mention with no recognized command is treated as a conversation.` | Any other mention is a conversation. |
| `README.md:66` | `is set, only members with one of those roles get a reply` | The guide's `ALLOWED_ROLES` gate. |
| `README.md:67` | `from mentions and threads` | The gate covers mentions and threads. |
| `README.md:67` | `If it is empty, everyone does.` | With no roles set, everyone gets a reply. |
| `README.md:69` | `are for moderators, whatever` | Both commands are for moderators. |
| `README.md:70` | `has Discord's Manage Messages permission in the` | A moderator has Manage Messages. |
| `README.md:71` | `the channel it posts to; in a` | For `mpost`, in the channel it posts to. |
| `README.md:72` | `thread, the channel the thread belongs to` | In a thread, in its parent channel. |
| `README.md:73` | `permission, and none is needed besides it` | The guide says no role is needed besides it. |
| `README.md:74` | `The server owner always qualifies` | The owner qualifies. |
| `README.md:75` | `refusal. Neither command works from a direct message` | Others are refused; no direct messages. |
| `README.md:76` | `never pings @everyone, @here or roles` | `mpost` never pings everyone or roles. |
| `README.md:77` | `it pings only people it names` | It pings only the people it names. |
| `README.md:241` | `Comma-separated role IDs allowed to talk to the bot` | The setting behind the gate. |

What the code does. `mpost` checks the channel it posts to and `mdelete`
the channel it is written in, both with the same helper; the helper asks
Discord for Manage Messages, and in a thread for the thread's parent
channel:

| Line | Text on it | What it shows |
|---|---|---|
| `internal/commands/moderator.go:36` | `if !mayModerate(s, m, channelID)` | `mpost` checks the channel it posts to. |
| `internal/commands/moderator.go:37` | `notAModerator` | Anyone else gets the short refusal. |
| `internal/commands/moderator.go:50` | `AllowedMentionTypeUsers` | A post pings users only. |
| `internal/commands/delete.go:34` | `if !mayModerate(s, m, m.ChannelID)` | `mdelete` checks the channel it is written in. |
| `internal/commands/delete.go:35` | `notAModerator` | Anyone else gets the short refusal. |
| `internal/commands/moderation.go:16` | `func mayModerate(` | The helper both commands call. |
| `internal/commands/moderation.go:17` | `m.GuildID == ""` | A direct message is refused. |
| `internal/commands/moderation.go:21` | `channel.GuildID != m.GuildID` | A channel of another server is refused. |
| `internal/commands/moderation.go:24` | `discordgo.PermissionManageMessages` | The permission asked for is Manage Messages. |
| `internal/commands/moderation.go:32` | `if channel.IsThread() && channel.ParentID != ""` | A thread is checked through its parent. |
| `internal/commands/moderation.go:33` | `permissionChannel = channel.ParentID` | The parent channel's permissions apply. |
| `internal/commands/moderation.go:39` | `permissions&permission == permission` | Discord's answer decides; no role does. |

Where the guide and the code disagree. The role gate runs before any
command is looked up. When `ALLOWED_ROLES` is set, the bot drops, without
a word, a mention from a member who holds none of the listed roles; one
listed role is enough to pass it. So a member with Manage Messages, or
the server owner, who holds none of those roles gets no `mpost`, no
`mdelete` and no refusal. This contradicts the guide's line 73 and agrees
with its lines 66 and 67. Thread messages pass the same gate. Which way is
meant is for whoever runs the bot to decide; this section only records it.

| Line | Text on it | What it shows |
|---|---|---|
| `internal/commands/messages.go:25` | `if !hasAllowedRole(m.Member)` | A mention stops here, before any command. |
| `internal/commands/hey_thread.go:16` | `if !hasAllowedRole(m.Member)` | A thread message stops at the same gate. |
| `internal/commands/auth.go:26` | `if len(allowedRoles) == 0` | With no roles set, everyone passes. |
| `internal/commands/auth.go:33` | `if _, ok := allowedRoles[r]; ok` | Any one listed role passes. |

### The memory settings and their old names

| Line | Text on it | What it shows |
|---|---|---|
| `README.md:243` | `### Memory` | Where the memory settings start. |
| `README.md:253` | `Memory stays off unless the enable flag is` | Memory needs the flag, a URL and a token. |
| `README.md:254` | `Each of the three can come from its new` | Each may come from either name. |
| `README.md:257` | `before the memory service was renamed` | The old names are listed. |
| `README.md:258` | `GNOSIS_SERVICE_TOKEN` | The old enable, URL and token names. |
| `README.md:259` | `DISCORD_HISTORY_BACKFILL_GNOSIS_BATCH_SIZE` | The old tenant and batch size names. |
| `README.md:260` | `Each is read only when its new` | An old name is read only if the new one is unset or empty. |
| `internal/memory/client.go:90` | `Getenv("ECHOMANCER_ENABLED", "GNOSIS_ENABLED")` | The enable flag and its old name. |
| `internal/memory/client.go:91` | `Getenv("ECHOMANCER_SERVICE_URL", "GNOSIS_SERVICE_URL")` | The URL and its old name. |
| `internal/memory/client.go:92` | `Getenv("ECHOMANCER_SERVICE_TOKEN", "GNOSIS_SERVICE_TOKEN")` | The token and its old name. |
| `internal/memory/client.go:93` | `Getenv("ECHOMANCER_TENANT_ID", "GNOSIS_TENANT_ID")` | The tenant and its old name. |
| `internal/memory/client.go:102` | `if value := os.Getenv(name); value != ""` | The new name wins when it is set and not empty. |
| `internal/memory/client.go:105` | `return os.Getenv(fallback)` | Otherwise the old name is read. |
| `internal/memory/client.go:118` | `config.Enabled && config.BaseURL != "" && config.Token != ""` | Memory stays off without all three. |
| `internal/backfill/config.go:52` | `settingName("ECHOMANCER_TENANT_ID", "GNOSIS_TENANT_ID")` | The backfill tenant and its old name. |
| `internal/backfill/config.go:56` | `"DISCORD_HISTORY_BACKFILL_GNOSIS_BATCH_SIZE"` | The batch size and its old name. |
| `internal/backfill/config.go:92` | `if os.Getenv(name) != ""` | The new name wins when it is set and not empty. |
| `internal/backfill/config.go:95` | `return fallback` | Otherwise the old name is read. |

### What BRODEC ignores

| Line | Text on it | What it shows |
|---|---|---|
| `README.md:417` | `and every memory` | The guide says BRODEC ignores memory settings. |
| `README.md:418` | `setting are ignored.` | And `ALLOWED_ROLES` and the Discord ones. |
| `internal/run/run.go:42` | `case platform == platformBRODEC:` | The BRODEC branch. |
| `internal/run/run.go:43` | `runBRODEC()` | It runs BRODEC and returns. |
| `internal/run/run.go:53` | `memoryConfig := memory.LoadConfigFromEnv()` | Memory settings are read only after that branch. |

### Who may have a thread read

| Line | Text on it | What it shows |
|---|---|---|
| `README.md:492` | `In a thread, PC-Principal#96 makes it` | In a thread, the command reads history |
| `README.md:493` | `read them only through the check` | only through the check. |
| `README.md:495` | `reads nothing from the thread, and it posts no refusal` | A refusal reads nothing and posts nothing. |
| `README.md:498` | `if Discord does not answer, it reads nothing` | A failed channel read reads nothing. |
| `README.md:503` | `check asks Discord at that moment` | When called, the check reads Discord live. |
| `README.md:507` | `The bot can see the thread and its parent channel.` | The bot's own access is checked. |
| `README.md:508` | `View Channel and Read Message History` | The member's two permissions. |
| `README.md:513` | `In a private thread, the member has been added` | Private threads need membership. |
| `README.md:515` | `can read a private thread without being added to it` | The owner and administrators skip membership. |
| `README.md:518` | `overwrite that allows Administrator does not make a member an` | Administrator counts only from server roles. |
| `README.md:520` | `A member who is timed out keeps only View Channel` | Timed-out members keep only those two. |
| `README.md:523` | `owner and administrators are exempt, and can still read it.` | The timeout limit spares the owner and administrators. |
| `README.md:526` | `the bot reads nothing from the thread` | A refusal reads nothing. |
| `internal/commands/thread_history_guard.go:13` | `discordgo.PermissionViewChannel` | View Channel and Read Message History are needed. |
| `internal/commands/thread_history_guard.go:19` | `discordgo.PermissionManageThreads` | The owner's and administrators' set holds Manage Threads, |
| `internal/commands/thread_history_guard.go:19` | `discordgo.PermissionAdministrator` | and Administrator. |
| `internal/commands/thread_history_guard.go:26` | `Channel(channelID string` | The reads are Discord REST requests, not cache. |
| `internal/commands/thread_history_guard.go:59` | `thread, err := discord.Channel(threadID)` | The bot must be able to read the thread. |
| `internal/commands/thread_history_guard.go:66` | `parent, err := discord.Channel(thread.ParentID)` | And its parent channel. |
| `internal/commands/thread_history_guard.go:74` | `member, err := discord.GuildMember(guild.ID, requesterID)` | The asking member is read now. |
| `internal/commands/thread_history_guard.go:78` | `channelPermissions(guild, parent, requesterID, member.Roles)` | Permissions come from the parent channel. |
| `internal/commands/thread_history_guard.go:82` | `member.CommunicationDisabledUntil` | A timed-out member's permissions are narrowed. |
| `internal/commands/thread_history_guard.go:82` | `permissions&discordgo.PermissionAdministrator == 0` | Unless they hold Administrator, as the owner and administrators do. |
| `internal/commands/thread_history_guard.go:83` | `permissions &= threadHistoryReadPermissions` | Only the two read permissions stay. |
| `internal/commands/thread_history_guard.go:90` | `permissions&discordgo.PermissionManageThreads == 0` | Manage Threads skips the private-thread membership check. |
| `internal/commands/thread_history_guard.go:92` | `discord.ThreadMember(thread.ID, requesterID, false)` | Otherwise the member must be in the private thread. |
| `internal/commands/thread_history_guard.go:109` | `return privilegedThreadHistoryPermissions` | The server owner gets that set. |
| `internal/commands/thread_history_guard.go:122` | `return privilegedThreadHistoryPermissions` | So does a member whose server roles grant Administrator. |
| `internal/commands/thread_history_access.go:20` | `if err != nil {` | Any failed read, a timed-out one too, stops the check. |
| `internal/commands/thread_history_access.go:23` | `if !access.canRead {` | Missing permissions refuse. |
| `internal/commands/thread_history_access.go:31` | `return fetch()` | History is read only after every check passes. |
| `internal/commands/thread_history_guard.go:48` | `The Discord command reads a thread's recent history` | The code says the command uses it. |
| `internal/commands/thread_history_guard_admin_test.go:38` | `lets_an_uninvited_administrator_read_a_private_thread` | A test pins administrator access. |
| `internal/commands/thread_history_guard_admin_test.go:55` | `lets_the_uninvited_owner_read_a_private_thread` | A test pins the owner's access. |
| `internal/commands/thread_history_guard_admin_test.go:98` | `ignores_administrator_granted_by_a_channel_overwrite` | A test pins that an overwrite makes no administrator. |
| `internal/commands/thread_history_guard_admin_test.go:130` | `lets_a_timed_out_uninvited_administrator_read_a_private_thread` | A test pins the timeout exemption. |
| `internal/run/run.go:70` | `discordgo.New("Bot " + token)` | The bot makes its session with the library's defaults: its HTTP time limit and retries. |
| `go.mod:12` | `github.com/bwmarrin/discordgo v0.29.1-0.20260214123928-f43dd94faaac` | The pinned library version whose defaults the guide quotes. |
| `internal/commands/conversation_context.go:37` | `recentHistory(s, s.ChannelMessages, m, recentMessageLimit)` | Mentions and threads read recent messages through `recentHistory`. |
| `internal/commands/discord.go:76` | `discord.Channel(m.ChannelID)` | It asks Discord what the channel is; a failed read reads nothing. |
| `internal/commands/discord.go:80` | `if !channel.IsThread() {` | An ordinary channel is read as before. |
| `internal/commands/discord.go:83` | `return guardedThreadHistory(discord, fetch, m.ChannelID, m.Author.ID, m.ID, limit)` | A thread is read only through the check, for the message's author. |

`guardedThreadHistory` has one caller outside its tests, `recentHistory`:
`grep -rn guardedThreadHistory --include='*.go' internal cmd` lists its own
file, `internal/commands/discord.go` and test files.

### Check it

From the repository's root, this prints `drifted` for a row whose line no
longer holds its text, `unchecked` for a file and line named in this
section outside a table row, and a count of both at the end. It exits
non-zero on any of them:

```awk evidence-check
/^## Where the guide is backed in the code/ { on = 1; next }
/^## / { on = 0 }
!on { next }
{
    rest = $0
    if (match($0, /^\| `[^`]+:[0-9]+` \| `[^`]+` \|/)) {
        split($0, cell, "`")
        file = cell[2]; sub(/:[0-9]+$/, "", file)
        want = cell[2]; sub(/^.*:/, "", want)
        line = ""; n = 0
        while ((getline text < file) > 0) if (++n == want + 0) { line = text; break }
        close(file)
        rows++
        if (index(line, cell[4]) == 0) { print "drifted: " cell[2]; bad++ }
        rest = substr($0, RLENGTH + 1)
    }
    while (match(rest, /[A-Za-z0-9_\/.-]+[.](go|md):[0-9]+/)) {
        print "unchecked: " substr(rest, RSTART, RLENGTH); bad++
        rest = substr(rest, RSTART + RLENGTH)
    }
}
END {
    print rows + 0 " lines checked, " bad + 0 " problems"
    exit (bad > 0 || rows == 0)
}
```

```bash
awk "$(sed -n '/^```awk evidence-check$/,/^```$/{/^```/d;p}' README.md)" README.md
```

## Contributing and security

Bug reports and feature requests go in GitHub issues. Report security problems
privately, as described in [SECURITY.md](SECURITY.md). Everyone taking part
follows the [Code of Conduct](CODE_OF_CONDUCT.md).

## License

Apache License 2.0. See [LICENSE](LICENSE).
