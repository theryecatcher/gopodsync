# gopodsync

gopodsync is a podcast sync server you run yourself. It speaks both the
gpodder.net API and the NextCloud gPodder Sync API, so apps like AntennaPod,
gPodder, Kasts and Podcast Addict keep your subscriptions and listening
positions aligned across every device. It ships as one static binary backed by
SQLite, with a small web UI for managing podcasts, devices and app passwords.

## Start here

* [Installation](install.md) walks through Docker, rootless podman, reverse
  proxies, upgrades and backups.
* [Configuration](configuration.md) lists every environment variable, including
  OpenID Connect sign in, feed fetching and Prometheus metrics.
* [Using gopodsync](usage.md) covers creating an account, adding podcasts,
  connecting your apps and troubleshooting sync issues.

## Reference and contributors

* [API notes](api.md) documents gpodder.net and NextCloud sync behaviour.
* [Design](design.md) explains the package layout, SQLite schema, sync groups
  and feed updater.
* [Development](development.md) covers building, running tests, container
  builds and debugging a live instance.
