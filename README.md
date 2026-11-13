# gopodsync

A self hosted podcast synchronization server. It speaks the gpodder.net API and
the NextCloud gPodder Sync API, so AntennaPod, gPodder, Kasts, Podcast Addict and
other clients keep your subscriptions and listening positions in sync across
devices. It ships as one static binary and a small Docker image backed by SQLite.

## Features

* gpodder.net API: devices, subscriptions (simple and advanced), episode actions,
  updates and device synchronization
* NextCloud gPodder Sync API with the login flow v2 and real, revocable app
  passwords
* Per device subscriptions with sync groups; new devices join the user's group by
  default
* Feed URL normalization with `update_urls`, while each device keeps getting back
  the spelling it sent
* Background feed fetching with conditional GET, per domain politeness, SSRF
  protection and retries after failures
* Web UI to manage subscriptions, devices and app passwords, play episodes in the
  browser and see listening statistics
* OPML and JSON import and export
* Prometheus metrics on a separate listener
* Compaction of old play actions

## Quick start with Docker

```sh
mkdir data && sudo chown 65532:65532 data
docker compose up -d
docker compose exec gopodsync /gopodsync create-user alice
```

Open http://localhost:8080, log in, and point your podcast app at the address
shown on the home page. With no users yet, the web UI also lets the first visitor
register.

The image runs as uid 65532. Either give the `data` directory to that uid as
above, or set `user:` in `docker-compose.yml` to your own uid.

With rootless podman, `podman compose` runs the same file, but set the owner
inside podman's user namespace with `podman unshare chown 65532:65532 data`
instead of sudo. Setting `user:` does not help there, since podman maps container
ids to subordinate ids on the host.

## Running the binary

```sh
make build
DATA_ROOT=./data ./bin/gopodsync create-user alice
DATA_ROOT=./data ./bin/gopodsync serve
```

## Configuration

Everything is configured through environment variables.

| Variable | Default | Meaning |
|---|---|---|
| `LISTEN` | `:8080` | Address of the HTTP server |
| `DATA_ROOT` | `/data` | Directory for the database and the generated secret |
| `DB_FILE` | `$DATA_ROOT/data.sqlite` | SQLite database file |
| `BASE_URL` | derived from the request | Public URL, for example `https://pod.example.org/sync/`; set it when serving under a sub path |
| `TRUST_PROXY` | `false` | Trust `X-Forwarded-For`, `X-Real-IP`, `X-Forwarded-Proto` and `X-Forwarded-Host` |
| `TITLE` | `gopodsync` | Name shown in the web UI |
| `ENABLE_SUBSCRIPTIONS` | `false` | Allow anyone to register; the first account can always register |
| `DISABLE_USER_METADATA_UPDATE` | `false` | Hide the manual feed update page |
| `FEED_UPDATE_INTERVAL` | `1h` | How often feeds needing an update are fetched; `0` disables the schedule |
| `FEED_WORKERS` | `4` | Concurrent feed fetches, never more than one per domain |
| `ALLOW_PRIVATE_FEEDS` | `false` | Allow feeds on loopback and private addresses |
| `DEVICE_SYNC_DEFAULT` | `true` | New devices join the user's sync group and inherit its subscriptions |
| `COMPACT_INTERVAL` | `0` | How often to compact play actions older than 30 days; `0` disables |
| `SQLITE_JOURNAL_MODE` | `WAL` | SQLite journal mode |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |
| `LOG_FORMAT` | `text` | `text` or `json` |
| `METRICS_LISTEN` | empty | Address of the Prometheus listener such as `127.0.0.1:9100`, off when empty |
| `SECRET_KEY` | generated | Key for captcha and sign in signatures; generated into `$DATA_ROOT/secret` when unset |
| `OIDC_ISSUER` | empty | Issuer URL of an OpenID Connect provider, exactly as the provider reports it; sign in with it is off when empty |
| `OIDC_CLIENT_ID` | empty | Client id registered at the provider |
| `OIDC_CLIENT_SECRET` | empty | Client secret, empty for a public client |
| `OIDC_NAME` | `single sign-on` | Provider name on the login button, such as `Authelia` |
| `DISABLE_PASSWORD_LOGIN` | `false` | Hide the password form and registration in the web UI; needs `OIDC_ISSUER` |

Behind a reverse proxy set `TRUST_PROXY=true`. Otherwise every client appears
with the proxy's address, and the per address login rate limit (50 failures a
minute, 10 per user and address) applies to all of them at once.

## Sign in with an OpenID Connect provider

Any OpenID Connect provider works, such as Authelia, Authentik, Keycloak,
Kanidm, Pocket ID or Google. Register a confidential client with the
authorization code flow, the scopes `openid profile email`, and the redirect
URI `<your sync URL>oidc/callback`, then set `OIDC_ISSUER`, `OIDC_CLIENT_ID` and
`OIDC_CLIENT_SECRET`. Set `BASE_URL` too, so the redirect URI does not depend on
how a request reached the server.

The login page then shows a sign in button. The first sign in creates an
account named after `preferred_username` or the email address, with a number
added when the name is taken, so decide who may use gopodsync in the provider.
Existing users can link their provider account on the Devices page; they need
to do so before `DISABLE_PASSWORD_LOGIN` is turned on, or their next sign in
creates a new account.

Accounts created this way have no password. Podcast apps use app passwords or
the NextCloud login flow, which signs in through the browser. With
`DISABLE_PASSWORD_LOGIN` the web UI only offers the provider; the API still
accepts account passwords from apps, but a session from its login endpoint never
opens the web UI.

## Setting up clients

| Client | Setting |
|---|---|
| AntennaPod, gpodder.net mode | Server: your sync URL. Username and password, or an app password (the only choice for accounts created by sign in with a provider) |
| AntennaPod, NextCloud mode | Server: your sync URL. AntennaPod opens a browser to log in and allow access |
| Kasts | gpodder.net or NextCloud mode, as above |
| gPodder desktop | Enable the gPodder username on the home page and use it with any password |
| Anything else | Create an app password on the Devices page |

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

## Metrics

With `METRICS_LISTEN=127.0.0.1:9100` a Prometheus endpoint is served at `/metrics`: request
counts and durations by route pattern, failed logins, feed fetch results and
timing, the last feed run, and row counts and database size refreshed at most
every 30 seconds. The listener has no authentication, so bind it to a private
address.

## Commands

| Command | Purpose |
|---|---|
| `gopodsync serve` | Run the server (default) |
| `gopodsync create-user [--password-stdin] NAME` | Create an account |
| `gopodsync update-feeds` | Fetch every feed that needs it once; non zero exit if any failed |
| `gopodsync export --user NAME [-o FILE]` | JSON export |
| `gopodsync import --user NAME [--format opml or json] FILE` | Import |
| `gopodsync compact [--older-than 720h] [--dry-run]` | Remove superseded play actions |
| `gopodsync healthcheck` | Probe the local server, for container health checks |
| `gopodsync version` | Print the version |

## Documentation

* [docs/design.md](docs/design.md) covers the architecture, schema and sync model
* [docs/development.md](docs/development.md) covers building, testing and conventions
* [docs/api.md](docs/api.md) covers API behaviour

## License

gopodsync is free software under the GNU Affero General Public License,
version 3 or later; see [LICENSE](LICENSE). If you run a modified version as a
network service, you must offer its users the source of that version.
