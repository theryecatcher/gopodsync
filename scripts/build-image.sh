#!/bin/bash
#
# Build the working tree into a container image with podman or docker.
#
# Usage:
#   ./scripts/build-image.sh [--podman | --docker | --runtime <podman|docker>]
#                            [-t|--tag <image>] [--platform <os/arch>]

set -o errexit
set -o nounset
set -o pipefail

RUNTIME=${RUNTIME:-}
IMAGE=${IMAGE:-localhost/gopodsync:latest}
PLATFORM=${PLATFORM:-}
LABEL_KEY=org.gopodsync.dev-build

usage() {
    cat <<'EOF'
Usage: build-image.sh [options]

Options:
  -r, --runtime <podman|docker>  Container runtime to use (default: auto-detect)
      --podman                   Use podman
      --docker                   Use docker
  -t, --tag <image>              Image tag to build (default: localhost/gopodsync:latest)
      --platform <os/arch>       Target platform, e.g. linux/amd64 or linux/arm64
  -h, --help                     Show this help

Environment variables:
  RUNTIME, IMAGE, PLATFORM, VERSION, COMMIT
EOF
}

while [ $# -gt 0 ]; do
    case "$1" in
        -r|--runtime)
            if [ $# -lt 2 ]; then
                echo "Missing argument for $1" >&2
                exit 1
            fi
            RUNTIME=$2
            shift 2
            ;;
        --runtime=*)
            RUNTIME=${1#*=}
            shift
            ;;
        --podman)
            RUNTIME=podman
            shift
            ;;
        --docker)
            RUNTIME=docker
            shift
            ;;
        -t|--tag)
            if [ $# -lt 2 ]; then
                echo "Missing argument for $1" >&2
                exit 1
            fi
            IMAGE=$2
            shift 2
            ;;
        --tag=*)
            IMAGE=${1#*=}
            shift
            ;;
        --platform)
            if [ $# -lt 2 ]; then
                echo "Missing argument for $1" >&2
                exit 1
            fi
            PLATFORM=$2
            shift 2
            ;;
        --platform=*)
            PLATFORM=${1#*=}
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

if [ -z "$RUNTIME" ]; then
    if command -v podman >/dev/null 2>&1; then
        RUNTIME=podman
    elif command -v docker >/dev/null 2>&1; then
        RUNTIME=docker
    else
        echo "Neither podman nor docker was found in PATH" >&2
        exit 1
    fi
fi

case "$RUNTIME" in
    podman|docker) ;;
    *)
        echo "Unsupported runtime: $RUNTIME (expected podman or docker)" >&2
        exit 1
        ;;
esac

if ! command -v "$RUNTIME" >/dev/null 2>&1; then
    echo "Runtime not found in PATH: $RUNTIME" >&2
    exit 1
fi

cd "$(dirname "$(readlink -f "$0")")/.."

VERSION=${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}
COMMIT=${COMMIT:-$(git rev-parse HEAD 2>/dev/null || true)}
REV=$(git rev-parse --short HEAD 2>/dev/null || echo unknown)
DIRTY=$(git diff --quiet HEAD 2>/dev/null || echo ' + uncommitted changes')

echo "==> Building $IMAGE with $RUNTIME from $REV$DIRTY"
BUILD_ARGS=(
    --build-arg "VERSION=$VERSION"
    --build-arg "COMMIT=$COMMIT"
    --label "$LABEL_KEY=1"
    --tag "$IMAGE"
)
if [ -n "$PLATFORM" ]; then
    BUILD_ARGS+=(--platform "$PLATFORM")
fi
if [ "$RUNTIME" = "podman" ]; then
    # Tag intermediate build layers so prune removes only stale layers from this script.
    BUILD_ARGS+=(--layer-label "$LABEL_KEY=1")
fi

"$RUNTIME" build "${BUILD_ARGS[@]}" . < /dev/null
"$RUNTIME" image prune --force --filter "label=$LABEL_KEY=1" >/dev/null 2>&1 || true

echo "==> Built image:"
"$RUNTIME" images "$IMAGE"
