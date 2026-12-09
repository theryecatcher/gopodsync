# Development

## Requirements

* Go 1.26
* `golangci-lint` v2 for `make lint`
* Docker or podman, only for the image

No C toolchain is needed; the SQLite driver is pure Go.

## Common tasks

```sh
make build        # bin/gopodsync with version and commit stamped in
make test         # go test ./...
make lint         # go vet and golangci-lint
go test -race ./...
go test ./internal/feed -run '^$' -fuzz FuzzParse -fuzztime 30s
```

Run a local server with a throwaway data directory:

```sh
export DATA_ROOT=$(mktemp -d)
./bin/gopodsync create-user --password-stdin dev <<< 'devpassword'
LOG_LEVEL=debug ./bin/gopodsync serve
```

`scripts/smoke.sh` checks a running server end to end with curl:

```sh
BASE=http://127.0.0.1:8080 SMOKE_USER=dev SMOKE_PASS=devpassword sh scripts/smoke.sh
```

`scripts/build-image.sh` builds the working tree into a container image with
podman or docker:

```sh
./scripts/build-image.sh --podman   # or --docker
./scripts/build-image.sh --podman --tag my/gopodsync:dev --platform linux/amd64
```

The script stamps the current git revision into the binary, closes standard
input during the build so podman does not pause on interactive registry
prompts, and prunes only its own older intermediate layers
(`org.gopodsync.dev-build=1`).

## Debugging a live server

Start the server with `LOG_LEVEL=debug` and `LOG_FORMAT=json` when tracking
down issues in a live deployment. Debug logs include `/healthz` probes (which
stay quiet at `info`) and record request `duration` in nanoseconds for each
route. That makes it easy to tell whether a slow sync in a podcast app came
from gopodsync or from the app refreshing podcast feeds on its own.

## Tests

Every test gets its own temporary database through `dbtest.New(t)`, migrated
from the embedded schema. API tests drive `api.API` with `httptest`; the client
sequence tests in `internal/api/client_test.go` replay what AntennaPod, gPodder
desktop and NextCloud mode clients send through the full web handler. Web tests
use a small cookie jar browser that echoes CSRF tokens.

Golden files live next to their tests in `testdata`. Regenerate the export
golden with `go test ./internal/export -run Golden -update` and review the diff.

Tests cover implementation edge cases (boundaries, protocol quirks, data
integrity, security checks), not every path.

## Conventions

* Packages own their SQL; handlers never query tables directly.
* Errors meant for API clients are `api.Error` or `auth.Error`; anything else is
  logged and becomes a generic 500.
* Comments explain why, and only where the code is not obvious.
* Commit messages are `module: what changed`, short, without prefixes such as
  feat or fix.

## Schema changes

Until the first release, edit `internal/db/sql/0001_init.sql` directly. After a
release, add `internal/db/sql/NNNN_name.sql` with the next number. Each file runs
once in its own transaction with foreign keys off and verified before commit.
Keep tables `STRICT`.

## Releases

Run `make release` (or `./scripts/build-release.sh`) to build static `.tar.gz`
archives and `SHA256SUMS` into `dist/` for `linux/amd64`, `linux/arm64`,
`linux/armv7`, `darwin/amd64` and `darwin/arm64`. You can pass
`--targets linux/amd64,linux/arm64` to build a subset locally.

To publish a release, tag `vX.Y.Z` and push the tag. The release workflow runs
the race detector, builds all x86 and ARM archives, creates the GitHub release
with `SHA256SUMS`, and publishes the container image to
`ghcr.io/<owner>/gopodsync`. You can also trigger the workflow manually from
the Actions tab for a dry run build without creating a release.
