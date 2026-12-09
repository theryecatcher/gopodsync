# Design

## Overview

gopodsync is one Go binary with an embedded SQLite database (modernc, pure Go),
embedded templates and static files. `gopodsync serve` runs

* the HTTP server, which routes gpodder.net and NextCloud API paths to
  `internal/api` and everything else to the web UI in `internal/web`
* the feed updater from `internal/feed`, on a schedule and on demand
* a session sweeper, optional play action compaction, and an optional
  Prometheus listener

All of them stop on SIGTERM; the HTTP server drains open requests for up to 15
seconds and background work finishes before the database closes.

## Packages

| Package | Role |
|---|---|
| `cmd/gopodsync` | Subcommands and wiring |
| `internal/config` | Environment parsing, base URL and cookie security |
| `internal/db` | Writer and reader pools, migration runner, `sql/0001_init.sql` |
| `internal/auth` | Users, bcrypt, sessions, app passwords, provider identities, request authentication, rate limits |
| `internal/oidc` | OpenID Connect discovery, authorization code flow with PKCE, ID token checks |
| `internal/api` | Route parser, gpodder.net and NextCloud handlers |
| `internal/subs` | Devices, per device subscriptions, sync groups, episode actions, compaction |
| `internal/feedurl` | Feed URL normalization |
| `internal/feed` | Fetcher, parser, storage and updater |
| `internal/export` | OPML and JSON export and import |
| `internal/stats` | Listening statistics |
| `internal/metrics` | Prometheus collectors |
| `internal/reqinfo` | Route and user labels passed from handlers to logging and metrics |
| `internal/web` | Root handler, middleware, pages, CSRF |

Packages below `web` and `api` never import Prometheus or each other's HTTP
types. Hooks such as `web.HTTPObserver`, `feed.Observer` and
`auth.Resolver.OnFailure` let `cmd` attach metrics.

## Database

SQLite with two pools on the same file. The writer has a single connection and
starts every transaction with `BEGIN IMMEDIATE`, so writers queue instead of
failing with `SQLITE_BUSY`. The reader pool is unbounded and `query_only`. WAL
lets reads proceed during writes.

Migrations are numbered files applied in order inside one transaction each, with
foreign keys switched off for the duration (SQLite requires that for table
rebuilds) and checked before commit. `PRAGMA user_version` holds the applied
version. The server refuses a database newer than it knows and a non empty
database it did not create.

Every table is `STRICT`. Timestamps are unix seconds.

### Tables

* `users`, `sessions` (SHA-256 of the cookie value, kinds `web`, `api` and
  `login_flow`), `app_passwords` (SHA-256 of a 256 bit random secret)
* `identities`, one provider account (issuer and subject) per user
* `devices` with `sync_group` and `last_seen`
* `feeds` and `episodes`, shared by all users
* `subscriptions`, one row per user and URL, and `device_subscriptions`, one row
  per device and subscription
* `episode_actions` with both the client `timestamp` and the server `uploaded`
  time

Subscriptions are only ever soft deleted, because deleting a row would cascade
to its episode actions.

## Subscriptions and sync groups

`device_subscriptions` is the truth for every device scoped endpoint.
`subscriptions.deleted` summarizes it: a subscription is active while any device
has it active. The web UI and the user level OPML read the summary and apply
changes to every device.

Devices sharing a `sync_group` are synchronized: a change made by one is applied
to all of them in the same transaction. With `DEVICE_SYNC_DEFAULT` a new device
joins the user's lowest group and copies its active subscriptions, or the union
of all devices when there is no group. A user's first device always inherits the
subscriptions added before it existed. Merging groups through the sync-devices
API takes the union, and when devices disagree the most recent change wins.

Re-adding an active subscription keeps its timestamp, so repeated full uploads do
not make every device download the list again.

### URL spelling

URLs are normalized (`internal/feedurl`) and stored normalized. Clients are told
through `update_urls`, but many ignore it and would subscribe twice when the
normalized URL comes back. Each device therefore gets back the spelling it sent
(`device_subscriptions.client_url`); other devices see the normalized URL.

## Episode actions

`GET /api/2/episodes?since=` filters on `uploaded`, the time the server received
an action, not on the client timestamp. An action recorded offline last week and
uploaded now still reaches the other devices. Known numeric keys and `guid` have
columns; any other key the client sent is kept in `data` and returned as is.

An action for a podcast the user does not follow creates the subscription on the
action's device and its group. An existing but dropped subscription stays
dropped.

## Authentication

In order:

1. A path username containing `__` is a gPodder desktop token (`name__token`).
2. HTTP Basic: app passwords are checked first with one indexed digest lookup,
   then the bcrypt password. Successful bcrypt checks are cached for ten
   minutes, keyed by the stored hash, because clients send credentials with
   every request. Unknown users cost a dummy bcrypt so names cannot be probed.
3. The `sessionid` cookie. Writes authenticated only by the cookie must not come
   from another origin. Cookies from `login.json` have the kind `api` and only
   count for the API, so an app password or gPodder token never opens the web
   UI.

Failures drain token buckets per address and user (10 a minute) and per address
(50 a minute). The buckets are bounded in memory.

The NextCloud login flow always ends on a consent screen in the web UI, also
right after logging in, so a link someone else started cannot silently link an
app to the visitor's account.

### OpenID Connect

Sign in with a provider uses the authorization code flow with PKCE. State,
nonce, PKCE verifier and the login flow token to resume travel in a cookie
signed with `SECRET_KEY`, valid for ten minutes and cleared by the callback, so
nothing is stored before the user comes back. The callback checks the state
against that cookie, the provider checks the verifier, and the ID token's
signature, audience, issuer, expiry and nonce are verified.

A user is found by issuer and subject, never by name or email. The first sign
in creates a user without a password, named after `preferred_username` or the
email address with a number added when the name is taken, so a provider account
can never take over a local one. Linking from the Devices page needs a logged in
session and the session's CSRF token in the link, because the CSP's
`form-action` also governs the redirect a form would cause. A user has one linked
identity at a time and must unlink it before linking another. Accounts without
a password cannot unlink. Discovery runs on first use and is cached, so the server
starts while the provider is down.

## Feeds

`NeedsUpdate` selects feeds that were never fetched, whose subscription changed,
that received a `download` or `new` action since the last fetch, or that failed
more than six hours ago. Clients download new episodes, so their actions drive
refreshes and idle feeds are left alone.

The fetcher refuses non public addresses after DNS resolution (including
redirects, NAT64 and 6to4 embeddings), caps bodies at 50 MB by default
(`FEED_MAX_BODY_MB`), follows up to 5 redirects and sends `If-None-Match` and
`If-Modified-Since`. Parsing uses gofeed and falls back to a tolerant extractor
for broken XML. The fallback rejects HTML documents and requires a feed root
tag (`rss`, `feed`, `rdf` or `channel`), so subscribing to a web page fails
clearly instead of creating an empty podcast.

Feeds are grouped by registrable domain, so shows on per show subdomains of one
hosting service count as one host. Every fetch, scheduled or queued, passes a gate
per domain that allows one fetch at a time with a one second pause between them,
then takes one of `FEED_WORKERS` slots. A full run hands all feeds of a domain to
the same worker, so workers do not queue behind each other's gates. Feeds
subscribed or imported in the web UI, and feeds a client uploads that were never
fetched, are queued and fetched right away by the same pool. Queued URLs are
deduplicated while pending so bursts of client uploads do not stack repeated
fetches for the same feed. With a schedule, the first run starts when the server
does. The status endpoint shows counts only, and failed fetch logs shorten feed
URLs to scheme and host, because feed URLs can hold private tokens.

## Web UI

Server rendered `html/template` pages with a strict content security policy (no
inline script or style), CSRF tokens bound to the session (or a double submit
cookie before login), one shot flash cookies, post redirect get, and request body
limits. Registration uses a numeric captcha signed with `SECRET_KEY`, valid for
ten minutes and accepted once.
