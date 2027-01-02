# BIOCOM Discord Bot

Production-grade Discord bot for ARMA 3 mission and preset management.

## Features

- **Mission Upload** (`/upload_mission`) - Upload and broadcast `.pbo` mission files
- **Preset Upload** (`/upload_preset`) - Upload and broadcast `.html` preset files
- **Intercept** (`/intercept`) - Post messages to channels as BIOCOM
- **Containers** (`/containers`) - List game servers and services on Kubernetes (admin only)
- **Logs** (`/logs`) - Read the log of a server or service (admin only)
- **Ping** (`/ping`) - Health check

## Running it

It runs on Kubernetes, and reads the cluster with its pod's own account, which has to be allowed to `list` `pods` and `get` `pods/log`. Skua's own deployment is in the `bot/` folder of the elephant repo. Alerts come from Prometheus, not from the bot.

| Variable | Description | Default |
|----------|-------------|---------|
| `DISCORD_TOKEN` | Discord bot token | Required |
| `SERVER_ID` | Discord guild ID | Required |
| `BIOCOM_CONFIG` | File that says which roles may do what, see `config/biocom.toml` | `biocom.toml` |
| `UPLOAD_BASE` | Folder for uploads | `/app/uploads` |
| `MAGPIE_REGISTRY` | Address of magpie's registry service. Without it, uploads are only kept and posted | None |
| `MAGPIE_IDENTITY` | Address of magpie's identity service | None |
| `MAGPIE_TOKEN_FILE` | The pod's token for magpie, see "Programs" in magpie's README | None |
| `ELEPHANT_URL` | Address where elephant's website listens for the bot. Without it, `/server` is unavailable | None |
| `ELEPHANT_TOKEN_FILE` | The pod's token for the website, with audience `elephant` | None |
| `REQUEST_CHANNEL` | Channel where requests to start or stop a server go. Without it, nobody can ask | None |
| `REQUEST_ROLE` | Role pinged about a request | None |

## Commands

| Command | Description | Required Role |
|---------|-------------|---------------|
| `/ping` | Check bot status | None |
| `/intercept` | Post message to channel | Zeus |
| `/upload_mission` | Upload a mission. Arma servers load it on their next start | Zeus |
| `/upload_preset` | Upload a preset. From Server Admin it also becomes a mod list in magpie | Zeus |
| `/containers` | List servers and services | Server Admin |
| `/logs` | Read a log, optionally filtered | Server Admin |
| `/server start`, `stop`, `restart` | Start, stop or restart a game server | Whoever manages it on the website, and the groups chosen there for that server. Others chosen there may ask, and an admin approves or denies in the request channel. Arma servers work the same way, and `/server update` gets their newest mods. Every start, stop and restart is noted there too, and the messages are updated when it is done |
| `/is_the_box_up` | Is the box up? | None |

## Building

`make test` runs the tests, `make build` builds the program, and `make docker-build` builds the image. Every push to `master` publishes `ghcr.io/skua-international/biocom:<commit>`.

## License

MIT
