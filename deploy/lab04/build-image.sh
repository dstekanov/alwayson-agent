#!/usr/bin/env bash
# Build alwayson-lab04 from a clean git archive of one exact commit.
# Excludes the working tree, .git, untracked files and local secrets.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$ROOT"

SOURCE_COMMIT="${SOURCE_COMMIT:-$(git rev-parse HEAD)}"
if ! git cat-file -e "${SOURCE_COMMIT}^{commit}" 2>/dev/null; then
  echo "unknown commit: ${SOURCE_COMMIT}" >&2
  exit 1
fi
if [[ -n "$(git status --porcelain)" ]]; then
  echo "warning: working tree is dirty; image still uses committed tree ${SOURCE_COMMIT} only" >&2
fi

BUILD_DATE="${BUILD_DATE:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"
PLATFORM="${PLATFORM:-linux/amd64}"
TAG="${TAG:-alwayson-lab04:${SOURCE_COMMIT}}"
CTX="$(mktemp -d)"
trap 'rm -rf "$CTX"' EXIT

# Extract the committed tree so Dockerfile and context share one directory.
# Piping the archive into `docker build -` fails here: BuildKit cannot open a
# host tempfile Dockerfile against a stdin remote context.
git archive --format=tar "$SOURCE_COMMIT" | tar -x -C "$CTX"

docker build \
  -f "$CTX/deploy/lab04/Dockerfile" \
  --platform "$PLATFORM" \
  --build-arg "SOURCE_COMMIT=${SOURCE_COMMIT}" \
  --build-arg "BUILD_DATE=${BUILD_DATE}" \
  -t "$TAG" \
  "$CTX"

echo "built ${TAG} from git archive of ${SOURCE_COMMIT}"
