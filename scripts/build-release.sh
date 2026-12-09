#!/bin/bash
#
# Build static release archives and SHA256SUMS for x86 and ARM targets.
#
# Usage:
#   ./scripts/build-release.sh [--version <vX.Y.Z>] [--out <dir>] [--targets <csv>]

set -o errexit
set -o nounset
set -o pipefail

VERSION=${VERSION:-}
COMMIT=${COMMIT:-}
OUT_DIR=${OUT_DIR:-dist}
TARGETS=${TARGETS:-linux/amd64,linux/arm64,linux/armv7,darwin/amd64,darwin/arm64}
PKG=github.com/theryecatcher/gopodsync/internal/buildinfo

usage() {
    cat <<'EOF'
Usage: build-release.sh [options]

Options:
  --version <ver>   Version string stamped into the binary (default: git describe)
  --commit <sha>    Commit hash stamped into the binary (default: git rev-parse HEAD)
  --out <dir>       Output directory for archives and SHA256SUMS (default: dist)
  --targets <csv>   Comma separated os/arch list
                    (default: linux/amd64,linux/arm64,linux/armv7,darwin/amd64,darwin/arm64)
  -h, --help        Show this help
EOF
}

while [ $# -gt 0 ]; do
    case "$1" in
        --version)
            VERSION=$2
            shift 2
            ;;
        --version=*)
            VERSION=${1#*=}
            shift
            ;;
        --commit)
            COMMIT=$2
            shift 2
            ;;
        --commit=*)
            COMMIT=${1#*=}
            shift
            ;;
        --out)
            OUT_DIR=$2
            shift 2
            ;;
        --out=*)
            OUT_DIR=${1#*=}
            shift
            ;;
        --targets)
            TARGETS=$2
            shift 2
            ;;
        --targets=*)
            TARGETS=${1#*=}
            shift
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        *)
            echo "Unknown option: $1" >&2
            usage >&2
            exit 1
            ;;
    esac
done

cd "$(dirname "$(readlink -f "$0")")/.."

VERSION=${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}
COMMIT=${COMMIT:-$(git rev-parse HEAD 2>/dev/null || true)}
LDFLAGS="-s -w -X ${PKG}.Version=${VERSION} -X ${PKG}.Commit=${COMMIT}"

rm -rf "$OUT_DIR"
mkdir -p "$OUT_DIR"

WORK_DIR=$(mktemp -d)
trap 'rm -rf "$WORK_DIR"' EXIT

IFS=',' read -r -a target_list <<< "$TARGETS"
for target in "${target_list[@]}"; do
    os=${target%/*}
    arch=${target#*/}
    goarch=$arch
    goarm=""
    if [ "$arch" = "armv7" ]; then
        goarch=arm
        goarm=7
    fi

    stem="gopodsync-${VERSION}-${os}-${arch}"
    stage="${WORK_DIR}/${stem}"
    mkdir -p "$stage"

    echo "==> Building ${stem}"
    if [ -n "$goarm" ]; then
        CGO_ENABLED=0 GOOS="$os" GOARCH="$goarch" GOARM="$goarm" \
            go build -trimpath -ldflags "$LDFLAGS" -o "${stage}/gopodsync" ./cmd/gopodsync
    else
        CGO_ENABLED=0 GOOS="$os" GOARCH="$goarch" \
            go build -trimpath -ldflags "$LDFLAGS" -o "${stage}/gopodsync" ./cmd/gopodsync
    fi

    cp LICENSE README.md "$stage/"
    chmod 0755 "$stage" "${stage}/gopodsync"
    chmod 0644 "${stage}/LICENSE" "${stage}/README.md"
    tar -C "$WORK_DIR" -czf "${OUT_DIR}/${stem}.tar.gz" "$stem"
done

(
    cd "$OUT_DIR"
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum gopodsync-*.tar.gz > SHA256SUMS
    else
        shasum -a 256 gopodsync-*.tar.gz > SHA256SUMS
    fi
)

echo "==> Release artifacts in ${OUT_DIR}/:"
ls -lh "$OUT_DIR"
