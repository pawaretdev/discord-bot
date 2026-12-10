# discord-bot

A Discord bot, written in Go, that checks parcel status for Thai carriers with a slash command.

## Commands

| Command | What it does |
|---------|--------------|
| `/ping` | Shows the round-trip and websocket latency. |
| `/track number:<tracking number> [carrier:<carrier>]` | Shows the current status and scan history of a parcel. |

`/track` removes spaces and dashes from the number and makes it upper case. When you leave out `carrier`, the bot asks all carriers at the same time. It shows the result from the first carrier that knows the parcel, and it ranks carriers whose format matches the number first:

| Carrier | Number format |
|---------|---------------|
| Flash Express | `TH` + 12 letters or digits |
| SPX Express (Shopee) | `SPXTH` + 10 to 16 letters or digits |
| Thailand Post | 2 letters + 9 digits + `TH` |

## Configuration

The bot reads OS environment variables only. It does not load a `.env` file. See [.env.example](.env.example).

| Variable | Required | Purpose |
|----------|----------|---------|
| `DISCORD_BOT_TOKEN` | Yes | Bot token from the Discord Developer Portal. |
| `DISCORD_APPLICATION_ID` | Yes | Application ID, used to register the slash commands. |
| `DISCORD_GUILD_ID` | No | When set, the bot removes old guild-only commands from this guild at startup. |
| `THAILAND_POST_API_KEY` | No | Without it, `/track` skips Thailand Post. |

## Run locally

You need Go 1.22 or later.

```sh
cp .env.example .env   # then fill in the values
set -a; source .env; set +a
go run .
```

The Thailand Post key contains `#`. Keep its value in quotes in `.env`, or `source` cuts it at the `#`.

At startup the bot registers `/ping` and `/track` as global commands.

## Test

```sh
go test ./...
```

## Logging

The bot writes log lines that contain `ERROR` to stderr and all other lines to stdout. A log viewer that marks stderr as errors then shows only real errors at that level.

## Project layout

| Path | Contents |
|------|----------|
| `main.go` | Startup, command registration and log routing. |
| `commands.go` | Slash command definitions and handlers. |
| `tracking/` | Carrier clients (`flash.go`, `spx.go`, `thailandpost.go`) and the lookup service. |
