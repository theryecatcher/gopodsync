# API notes

gopodsync implements the [gpodder.net API](https://gpoddernet.readthedocs.io/en/latest/api/)
and the [NextCloud gPodder Sync](https://github.com/thrillfall/nextcloud-gpodder)
endpoints. This page lists how it behaves where the references are modified, and
where it deliberately differs.

## Conventions

* Only `.json` is supported, plus `.opml` and `.txt` for subscription lists.
  Other formats return 501.
* The username `current` means the authenticated user. Any other username must
  match it, or be its gPodder token username.
* The device id `default` means the user's first device, created as `default`
  when the user has none.
* Devices are created on first use, as on gpodder.net. Ids match `[\w.-]+`.
* Errors are `{"code": N, "message": "..."}` with the HTTP status N. A 401 sends
  `WWW-Authenticate: Basic realm="Please login"`, a 429 means too many failed
  logins.
* Timestamps in episode actions are `2006-01-02T15:04:05` in UTC. Uploads also
  accept RFC 3339 and unix seconds.

## Authentication

* Basic credentials work on every endpoint, with the account password or an app
  password. Passwords may contain `:`.
* `POST /api/2/auth/{user}/login.json` sets a `sessionid` cookie valid for 30
  days. It only works for the API, never for the web UI. Writes using only the
  cookie are refused when the browser sends a foreign `Origin`.
* A username of the form `name__token` (shown on the home page) authenticates by
  itself, for gPodder desktop.

## Subscriptions

* `GET /subscriptions/{user}/{device}.json` returns a list of URLs.
  `GET /subscriptions/{user}.json` returns podcast objects for all of the
  user's subscriptions.
* `PUT /subscriptions/{user}/{device}.{json,txt}` replaces the device list,
  removing what is missing, and returns `{timestamp, update_urls}`. JSON bodies
  may be strings or objects with `feed` or `url`.
* `POST /api/2/subscriptions/{user}/{device}.json` returns `update_urls` pairs
  `[sent, stored]`, with `""` for rejected URLs, which are ignored. A URL in both
  `add` and `remove` is 400.
* `GET /api/2/subscriptions/{user}/{device}.json?since=` includes changes at
  `since` (inclusive). A device gets back URLs spelled the way it sent them.
* Changes apply to every device in the same sync group.

## Episode actions

* `since` compares against the time the server received an action, so late
  uploads are not missed.
* `aggregated=true` returns only the newest action per episode. `podcast=` and
  `device=` filter the list.
* Actions must be `new`, `download`, `play` or `delete` (any case). Unknown keys
  are stored and returned.
* An action for an unknown podcast subscribes the action's device and its group,
  or all devices when no device is given. Dropped podcasts are not resubscribed.

## Updates and sync devices

* `GET /api/2/updates/{user}/{device}.json` requires `since`. `released` is null
  when a feed gives no date. `include_actions=true` adds the user's actions for
  each episode.
* `GET /api/2/sync-devices/{user}.json` lists groups of two or more devices as
  `synchronized`; every other device is `not-synchronized`. Merging takes the
  union of subscriptions, and the most recent change wins on conflicts. Unknown
  devices are 400.

## Not implemented

* `settings` and `lists` return 503.
* Directory endpoints (`toplist`, `tag`, `tags`, `data`) and `suggestions` and
  `favorites` return empty lists.

## NextCloud gPodder Sync

* `POST /index.php/login/v2` starts a login flow; the login URL opens the web UI,
  which always asks the user to allow access. Polling returns an app password
  named `NextCloud <date>` once, and the flow is gone after that.
* `GET /index.php/apps/gpoddersync/subscriptions?since=` and
  `POST .../subscription_change/create` work on the user's `default` device.
* `GET /index.php/apps/gpoddersync/episode_action?since=` and
  `POST .../episode_action/create` work like the gpodder.net episodes endpoint.
