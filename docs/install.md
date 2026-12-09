# Installing gopodsync with Docker

gopodsync ships as a small image, `ghcr.io/theryecatcher/gopodsync`, that holds
one static binary. Everything it stores, the SQLite database and a generated
secret key, lives in one directory mounted at `/data`.

## Requirements

* Docker with the compose plugin, or podman with `podman compose`
* A port for the web UI and the sync API, 8080 by default
* For use outside your home network, a reverse proxy that serves HTTPS

## Start with compose

Write a `docker-compose.yml` like this one. The file in this repository also
builds the image from source when run inside a checkout.

```yaml
services:
  gopodsync:
    image: ghcr.io/theryecatcher/gopodsync:latest
    restart: unless-stopped
    ports:
      - "8080:8080"
    volumes:
      - ./data:/data
    environment:
      TITLE: gopodsync
```

The image runs as uid 65532, so the data directory must belong to that uid.
Create it next to the compose file and start the server.

```sh
mkdir data
sudo chown 65532:65532 data
docker compose up -d
docker compose logs gopodsync
```

The log shows a line with `msg=listening addr=:8080` once the server is ready. Open
http://localhost:8080 and continue with [creating the first account](#create-the-first-account).

Instead of changing the owner you can run the container as yourself by adding
`user: "1000:1000"` (your uid and gid) to the service.

### Rootless podman

`podman compose up -d` runs the same file. Rootless podman maps container uids
to subordinate uids on the host, so `sudo chown` and `user:` do not give the
container access. Set the owner inside podman's user namespace instead.

```sh
mkdir data
podman unshare chown 65532:65532 data
podman compose up -d
```

## Start without compose

```sh
docker run -d --name gopodsync --restart unless-stopped \
  -p 8080:8080 -v "$PWD/data:/data" \
  -e TITLE=gopodsync \
  ghcr.io/theryecatcher/gopodsync:latest
```

With podman, replace `docker` with `podman` and change the owner of `data` as
shown above.

## Prebuilt binaries

Each GitHub release includes static archives for Linux (`amd64`, `arm64`,
`armv7`) and macOS (`amd64`, `arm64`), alongside a `SHA256SUMS` file. Download
the archive for your machine and verify its checksum before running it.

```sh
sha256sum -c --ignore-missing SHA256SUMS
tar xzf gopodsync-vX.Y.Z-linux-amd64.tar.gz
cd gopodsync-vX.Y.Z-linux-amd64
DATA_ROOT=./data ./gopodsync create-user alice
DATA_ROOT=./data ./gopodsync serve
```

When you have more than a couple of settings, put them in a `KEY=VALUE` file
and pass `--config /path/to/gopodsync.env`, or run the binary under systemd
with `EnvironmentFile=`. See
[passing settings](configuration.md#passing-settings-cli-config-file-systemd-or-containers)
for an example systemd unit.

## Create the first account

While the server has no users, the web UI offers **Create account** to the
first visitor, unless `DISABLE_PASSWORD_LOGIN` is set. After that,
registration is closed unless `ENABLE_SUBSCRIPTIONS=true` is set. You can also
create accounts from the command line at any time.

```sh
docker compose exec gopodsync /gopodsync create-user alice
```

It asks for the password twice. To pass it from a script, use
`--password-stdin`.

```sh
echo 'a long password' | docker compose exec -T gopodsync /gopodsync create-user --password-stdin alice
```

With sign in through an OpenID Connect provider, accounts are created on first
sign in; see [configuration](configuration.md#sign-in-with-an-openid-connect-provider).
Keep `OIDC_CLIENT_SECRET` in an `env_file` with restricted permissions or your
container secret store rather than placing it inline in `docker-compose.yml`.

## Behind a reverse proxy

Podcast apps send your password with every request, so anything reachable from
the internet must use HTTPS. Put gopodsync behind a reverse proxy and tell it
the public address.

```yaml
    ports:
      - "127.0.0.1:8080:8080"
    environment:
      BASE_URL: https://pod.example.org/
      TRUST_PROXY: "true"
```

`BASE_URL` is the address apps and the browser use. With an `https` address,
cookies only travel over HTTPS, so logging in through `http://` on the local
network stops working; use the public address everywhere. `TRUST_PROXY` makes
gopodsync read the client address from the proxy's headers, so the login rate
limit counts each client on its own. Only set it when the port is not
reachable without the proxy, which is why the port above is bound to
`127.0.0.1`. Docker publishes ports past the host firewall.

A Caddy site for this setup.

```
pod.example.org {
	reverse_proxy localhost:8080
}
```

To serve gopodsync under a path, such as `https://example.org/podcasts/`, set
`BASE_URL` to that address and forward the path unchanged. In Caddy use
`handle /podcasts/*`, not `handle_path`, which would strip the prefix.

## Check that it runs

* `docker compose ps` shows the container as healthy. The image probes
  `/healthz` every 30 seconds with `gopodsync healthcheck`. Podman ignores the
  OCI health check on images it builds locally, so pass
  `--health-cmd "/gopodsync healthcheck"` to `podman run` or set
  `HealthCmd=/gopodsync healthcheck` in a Quadlet `.container` unit if you want
  podman to track health.
* http://localhost:8080/healthz answers `{"status": "ok"}`, or 503 when the
  database is unavailable.
* `docker compose logs -f gopodsync` shows requests and any failed feed
  fetches. Routine healthy `/healthz` probes only show up when `LOG_LEVEL=debug`.

## Upgrade

```sh
docker compose pull
docker compose up -d
```

Database migrations run on startup. Take a backup first.

## Back up and restore

The safest copy is a stopped server's data directory. The files belong to uid
65532, so copy them as root, or with `podman unshare` under rootless podman.

```sh
docker compose stop
sudo tar czf gopodsync-backup.tar.gz data
docker compose start
```

Copy the whole directory, not only `data.sqlite`. In WAL mode recent writes may
still sit in `data.sqlite-wal` next to it.

For a backup per user, without stopping the server, download **Export
everything** on the subscriptions page, or run the export command. `-T` keeps
log lines out of the file.

```sh
docker compose exec -T gopodsync /gopodsync export --user alice > alice.json
```

To restore into a new server, create the account there first, then import
the file through standard input.

```sh
docker compose exec -T gopodsync /gopodsync import --user alice --format json /dev/stdin < alice.json
```

The export does not include the link to an OpenID Connect provider. For an
account made through the provider, sign in on the new server first, which
creates the account, then import into it. Check the name on the home page;
it may have a number added.

## Maintenance commands

Commands run inside the container.

```sh
docker compose exec gopodsync /gopodsync update-feeds
docker compose exec gopodsync /gopodsync compact --dry-run
```

To reset a forgotten password, or give an account made through the provider
a password, run `set-password`. It logs the account out everywhere, while its
app passwords keep working.

```sh
docker compose exec gopodsync /gopodsync set-password alice
```

`delete-user` removes an account with all its devices, subscriptions and
listening history. It asks you to type the name again; pass `--yes` in
scripts. Deleting the last account opens registration to the next visitor,
as on a new server.

```sh
docker compose exec gopodsync /gopodsync delete-user alice
```

## Next steps

* [Configuration](configuration.md) lists every setting.
* [Using gopodsync](usage.md) covers accounts, adding podcasts and connecting
  your apps.
