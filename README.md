# gopodsync

A self-hosted podcast synchronization server. It speaks the gpodder.net API and
the NextCloud gPodder Sync API, so AntennaPod, gPodder, Kasts, Podcast Addict and
other clients keep your subscriptions and listening positions in sync across
devices. It ships as one static binary and a small Docker image backed by SQLite.

## Features

* gpodder.net API: devices, subscriptions (simple and advanced), episode actions,
  updates and device synchronization
* NextCloud gPodder Sync API with the login flow v2 and real, revocable app
  passwords
* OpenID Connect sign-in, optionally without password login in the web UI
* Per-device subscriptions with sync groups; new devices join the user's group by
  default
* Feed URL normalization with `update_urls`, while each device keeps getting back
  the spelling it sent
* Background feed fetching with conditional GET, per-domain politeness, SSRF
  protection and retries after failures
* Web UI to manage subscriptions (with failed feeds surfaced at the top), devices
  and app passwords, play episodes in the browser and see listening statistics
* OPML and JSON import and export
* Prometheus metrics on a separate listener
* Compaction of old play actions

## Quick start with Docker

```sh
mkdir data && sudo chown 65532:65532 data
docker compose up -d
docker compose exec gopodsync /gopodsync create-user alice
```

Open http://localhost:8080, log in, and point your podcast app at the sync URL
shown on the home page. With rootless podman, use
`podman unshare chown 65532:65532 data` and `podman compose up -d` instead.

* [Installation](docs/install.md) covers Docker and podman, reverse proxies,
  upgrades and backups.
* [Configuration](docs/configuration.md) lists every environment variable,
  including sign in with an OpenID Connect provider.
* [Using gopodsync](docs/usage.md) covers accounts, adding podcasts and
  connecting several apps.

## Running the binary

```sh
make build
DATA_ROOT=./data ./bin/gopodsync create-user alice
DATA_ROOT=./data ./bin/gopodsync serve
```

Everything is configured through environment variables; see
[docs/configuration.md](docs/configuration.md).

## API

Every route of the gpodder.net API is accepted; see [docs/api.md](docs/api.md)
for behaviour and the few deviations.

| Route | Purpose |
|---|---|
| `/api/2/auth/{user}/login.json`, `logout.json` | Session cookie login |
| `/api/2/devices/{user}.json`, `/api/2/devices/{user}/{device}.json` | List and update devices |
| `/subscriptions/{user}[/{device}].{json,opml,txt}` | Simple subscription API |
| `/api/2/subscriptions/{user}/{device}.json` | Subscription changes since a timestamp |
| `/api/2/episodes/{user}.json` | Episode actions |
| `/api/2/updates/{user}/{device}.json` | Podcast and episode updates |
| `/api/2/sync-devices/{user}.json` | Device synchronization |
| `/index.php/login/v2`, `/index.php/apps/gpoddersync/...` | NextCloud gPodder Sync |
| `/healthz` | Health check |

## Import and export

* OPML export: `/subscriptions/{user}.opml`, also linked on the subscriptions page
* Full JSON export with devices, subscriptions and every episode action:
  `/export.json` or `gopodsync export --user NAME -o backup.json`
* Import OPML from any app or service, or a JSON export, on the subscriptions page
  or with `gopodsync import --user NAME --format opml|json FILE`. Importing the
  same file twice adds nothing the second time, so a failed import can simply be
  run again. The web form takes files up to 10 MB, roughly 50,000 actions; use
  the command for larger exports.

## Commands

| Command | Purpose |
|---|---|
| `gopodsync serve` | Run the server (default) |
| `gopodsync create-user [--password-stdin] NAME` | Create an account |
| `gopodsync set-password [--password-stdin] NAME` | Reset a password and log the account out; app passwords keep working |
| `gopodsync delete-user [--yes] NAME` | Delete an account with all its devices, subscriptions and history |
| `gopodsync update-feeds` | Fetch every feed that needs it once; non-zero exit if any failed |
| `gopodsync export --user NAME [-o FILE]` | JSON export |
| `gopodsync import --user NAME [--format opml or json] FILE` | Import |
| `gopodsync compact [--older-than 720h] [--dry-run]` | Remove superseded play actions |
| `gopodsync healthcheck` | Probe the local server, for container health checks |
| `gopodsync version` | Print the version |

## Documentation

Start at the [documentation index](docs/index.md), or jump straight to a guide:

* [Installation](docs/install.md), [Configuration](docs/configuration.md) and
  [Using gopodsync](docs/usage.md) cover running and using the server
* [API notes](docs/api.md) covers gpodder.net and NextCloud sync behaviour
* [Design](docs/design.md) covers the architecture, schema and sync model
* [Development](docs/development.md) covers building, testing and conventions

## License

gopodsync is free software under the GNU Affero General Public License,
version 3 or later; see [LICENSE](LICENSE). If you run a modified version as a
network service, you must offer its users the source of that version.
