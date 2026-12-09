# Configuration

gopodsync reads its settings from environment variables, a plain `KEY=VALUE`
configuration file (`--config FILE` or `CONFIG_FILE`), or both together. When
both are used, environment variables override entries in the file. An unset or
empty setting takes its default, and the server refuses to start when any value
is invalid so misconfigurations show up right away.

Values take these forms.

* Booleans are `true` or `false`, also `1`, `0`, `t` and `f`.
* Durations are Go durations, such as `30m`, `1h` or `24h`. `0` turns the task
  off.
* Addresses are `host:port`. `:8080` listens on every interface.

## Passing settings: CLI config file, systemd, or containers

Every deployment style uses the same setting names, so you can pick whichever
fits how you run the server.

* **Bare binary with `--config` (or `CONFIG_FILE`).** Put your `KEY=VALUE`
  pairs in a file (comments starting with `#` and optional quotes are fine) and
  pass `gopodsync --config /etc/gopodsync/gopodsync.env serve`. Handy for quick
  local runs or non systemd hosts, and any CLI subcommand such as
  `create-user` or `export` accepts `--config` too.
* **Linux server with systemd and `EnvironmentFile=`.** If you already run
  services under systemd, letting systemd load an `EnvironmentFile=` (mode
  `0600`) is the simplest set it and forget it option. You keep secrets out of
  the unit file and process arguments, and systemd manages restarts and logs.
* **Docker or podman.** Pass non sensitive settings under `environment:` and
  keep secrets in an `env_file` (mode `0600`) or mount them as files pointed to
  by `SECRET_KEY_FILE` and `OIDC_CLIENT_SECRET_FILE`.

A minimal systemd service using `EnvironmentFile=`:

```ini
[Unit]
Description=gopodsync podcast sync server
After=network-online.target

[Service]
User=gopodsync
Group=gopodsync
StateDirectory=gopodsync
Environment=DATA_ROOT=/var/lib/gopodsync
EnvironmentFile=/etc/gopodsync/gopodsync.env
ExecStart=/usr/local/bin/gopodsync serve
Restart=on-failure
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true

[Install]
WantedBy=multi-user.target
```

## Server

| Variable | Default | Meaning |
|---|---|---|
| `CONFIG_FILE` | empty | Optional path to a `KEY=VALUE` config file (also settable with `--config FILE`) |
| `LISTEN` | `:8080` | Address of the web UI and the sync API |
| `BASE_URL` | derived from the request | Public address, such as `https://pod.example.org/` |
| `TRUST_PROXY` | `false` | Trust `X-Forwarded-For`, `X-Real-IP`, `X-Forwarded-Proto` and `X-Forwarded-Host` |
| `TRUSTED_PROXIES` | empty | Comma separated IPs or CIDRs allowed to send proxy headers when `TRUST_PROXY` is `true` |
| `TITLE` | `gopodsync` | Name shown in the web UI and in OPML exports |

`BASE_URL` is shown on the home page as the sync URL and used in the NextCloud
login flow and the OpenID Connect redirect. Without it, gopodsync builds the
address from each request, which is fine on a home network. Set it behind a
reverse proxy and whenever gopodsync is served under a path such as
`https://example.org/podcasts/`. A trailing slash is added when missing.

`BASE_URL` also decides two things in the browser. With an `https` address,
cookies are marked secure, so the web UI cannot log in over plain `http`.
Writes from a page served at a different address, such as play positions
from the browser player, are refused. Open the web UI at `BASE_URL` only.

Set `TRUST_PROXY=true` only behind a reverse proxy, when the port cannot be
reached without it. Otherwise clients could pick their own address. You can
also set `TRUSTED_PROXIES` (for example `127.0.0.1,10.0.0.0/8`) so forwarded
headers are only accepted from those proxy peers. Without `TRUST_PROXY` behind
a proxy, every client appears with the proxy's address, and the login rate
limit of 50 failures a minute per address applies to all of them at once.
gopodsync reads the rightmost untrusted address across all `X-Forwarded-For`
headers first, and falls back to `X-Real-IP` only when `X-Forwarded-For` is
absent.

## Storage

| Variable | Default | Meaning |
|---|---|---|
| `DATA_ROOT` | `/data` | Directory for the database and the generated secret |
| `DB_FILE` | `$DATA_ROOT/data.sqlite` | SQLite database file |
| `SQLITE_JOURNAL_MODE` | `WAL` | `WAL`, `DELETE`, `TRUNCATE`, `PERSIST`, `MEMORY` or `OFF` |
| `SECRET_KEY` | generated | Key (at least 32 characters) that signs the captcha and sign in state |
| `SECRET_KEY_FILE` | empty | Path to a file containing `SECRET_KEY` |

Keep the default journal mode unless the database sits on a network file
system that does not support WAL; use `DELETE` there.

When `SECRET_KEY` is unset, a random key is written to `$DATA_ROOT/secret` on
first start and reused after. Changing it only interrupts registrations and
provider sign ins in progress.

## Accounts

| Variable | Default | Meaning |
|---|---|---|
| `ENABLE_SUBSCRIPTIONS` | `false` | Let anyone register in the web UI; the first account can always register unless `DISABLE_PASSWORD_LOGIN` is set |
| `DEVICE_SYNC_DEFAULT` | `true` | New devices join the user's sync group and get its subscriptions |

Registration asks for a username, a password of 8 to 72 characters and a
captcha, and allows 5 attempts an hour per address. Accounts can always be
created with `gopodsync create-user`.

With `DEVICE_SYNC_DEFAULT=false`, each new device starts on its own and is
added to a group on the Devices page. See
[syncing several apps](usage.md#use-several-apps).

## Sign in with an OpenID Connect provider

| Variable | Default | Meaning |
|---|---|---|
| `OIDC_ISSUER` | empty | Issuer URL of the provider, exactly as the provider reports it; sign in with it is off when empty |
| `OIDC_CLIENT_ID` | empty | Client id registered at the provider |
| `OIDC_CLIENT_SECRET` | empty | Client secret, empty for a public client |
| `OIDC_CLIENT_SECRET_FILE` | empty | Path to a file containing `OIDC_CLIENT_SECRET` |
| `OIDC_NAME` | `single sign-on` | Provider name on the login button, such as `Authelia` |
| `OIDC_ALLOW_SIGNUP` | `true` | Create an account on first sign in for unknown provider users |
| `DISABLE_PASSWORD_LOGIN` | `false` | Hide the password form and registration in the web UI; needs `OIDC_ISSUER` |

Any OpenID Connect provider works, such as Authelia, Authentik, Keycloak,
Kanidm, Pocket ID, Dex or Google. At the provider, create a client with

* the authorization code flow, as a confidential client with a secret, or a
  public client using PKCE with `OIDC_CLIENT_SECRET` left empty
* the scopes `openid`, `profile` and `email`
* the redirect URI `<BASE_URL>oidc/callback`, for example
  `https://pod.example.org/oidc/callback`

Then set `OIDC_ISSUER`, `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET` and
`BASE_URL`. Copy the issuer from the provider's documentation or from the
`issuer` field of `<issuer>/.well-known/openid-configuration`, including any
trailing slash. `OIDC_ISSUER` and `OIDC_CLIENT_ID` must be set together. The
provider is contacted on the first sign in, so gopodsync starts even while it
is down.

The login page then shows **Sign in with** and `OIDC_NAME`. By default the
provider decides who gets in: anyone it lets through gets an account on first
sign in, named after their `preferred_username` or the part of their email
before the `@`. When that name is taken a number is added, such as `alice-2`,
so a provider account never takes over an existing one. If your provider allows
more users than should have accounts here (for example an external Google app),
set `OIDC_ALLOW_SIGNUP=false` so only accounts already linked on the Devices
page can sign in.

Existing users link their provider account on the Devices page. Do this
before setting `DISABLE_PASSWORD_LOGIN=true`; afterwards their next sign in
through the provider creates a second, empty account.

`DISABLE_PASSWORD_LOGIN` only changes the web UI. Podcast apps keep working
with account passwords and app passwords, since most of them cannot open a
browser to sign in.

## Feeds

| Variable | Default | Meaning |
|---|---|---|
| `FEED_UPDATE_INTERVAL` | `1h` | How often feeds needing an update are fetched; `0` disables the schedule |
| `FEED_WORKERS` | `4` | Concurrent feed fetches, never more than one per domain |
| `FEED_MAX_BODY_MB` | `50` | Maximum feed response size in megabytes |
| `ALLOW_PRIVATE_FEEDS` | `false` | Allow feeds on loopback and private addresses |
| `DISABLE_USER_METADATA_UPDATE` | `false` | Hide the manual feed update page and the refresh button on podcast pages |

gopodsync fetches feeds for titles, artwork and episode lists in the web UI and
for the episode updates API. Apps download episodes from the podcast's own
server, so a slow schedule never delays what you hear.

Feeds added in the web UI, imported there, or uploaded by an app are fetched
right away, unless the server fetched them before. Feeds imported with the
`gopodsync import` command wait for the next run. With a schedule, a run also
starts when the server does. A run fetches the feeds that were never fetched,
got a new subscriber, saw a download in one of your apps since the last fetch,
or failed more than six hours ago. Other feeds are not fetched again. Fetches send `If-None-Match` and
`If-Modified-Since`, so unchanged feeds cost the podcast's server little.

Fetches to one domain run one at a time with a second between them, counting
per show subdomains of a hosting service as one domain. More workers help when
users follow many different hosts. Feeds larger than `FEED_MAX_BODY_MB` (50 MB
by default) are skipped; the default leaves room for daily shows with large
back catalogs, and you can raise it if you follow an even bigger feed.

Feed URLs that resolve to loopback, private, link local or other non public
addresses are refused, so users cannot make the server probe your network. Set
`ALLOW_PRIVATE_FEEDS=true` when you host podcasts on your own network.

`DISABLE_USER_METADATA_UPDATE` hides **Update all feeds** in the web UI, which
starts a run for every user's feeds, and **Refresh** on each podcast's page,
which fetches that one feed whether or not it needs it.

## Maintenance

| Variable | Default | Meaning |
|---|---|---|
| `COMPACT_INTERVAL` | `0` | How often to compact play actions older than 30 days; `0` disables |

Apps report the play position many times while you listen. Compaction keeps
the latest report of each listening session, meaning the same episode, device
and start position, and removes the earlier ones once they are 30 days old.
Statistics stay the same. `24h` is a sensible value for a busy server. To see
how much would go, run `gopodsync compact --dry-run`.

## Logging and metrics

| Variable | Default | Meaning |
|---|---|---|
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |
| `LOG_FORMAT` | `text` | `text` or `json` |
| `METRICS_LISTEN` | empty | Address of the Prometheus listener, off when empty |

At `info`, every request is logged with its method, route pattern, status,
duration and user, except healthy `/healthz` checks which log at `debug` so
container probes do not fill your logs. The route pattern, such as
`/api/2/episodes/{user}.json`, keeps feed URLs and tokens out of request logs.
Failed feed fetches log at `warn` with the feed address shortened to its scheme
and host so private feed tokens stay out of your logs.

`METRICS_LISTEN` serves `/metrics` on a separate port with request counts and
durations for each route, failed logins, feed fetch results and timing, the
last feed run, and row counts and database size refreshed at most every 30
seconds. The listener has no authentication, so keep it private. When running
the binary directly on a host, bind `127.0.0.1:9100`. Inside Docker or podman,
bind `:9100` in the container and publish it only on loopback, such as
`127.0.0.1:9100:9100`, or scrape it over an internal container network.

## Example

A compose service behind a reverse proxy, with provider sign in and
compaction.

```yaml
services:
  gopodsync:
    image: ghcr.io/theryecatcher/gopodsync:latest
    restart: unless-stopped
    ports:
      - "127.0.0.1:8080:8080"
    volumes:
      - ./data:/data
    environment:
      TITLE: Family podcasts
      BASE_URL: https://pod.example.org/
      TRUST_PROXY: "true"
      OIDC_ISSUER: https://auth.example.org
      OIDC_CLIENT_ID: gopodsync
      OIDC_CLIENT_SECRET: change-me
      OIDC_NAME: Authelia
      COMPACT_INTERVAL: 24h
      LOG_FORMAT: json
```
