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
DOCKERFILE_TMP="$(mktemp)"
trap 'rm -f "$DOCKERFILE_TMP"' EXIT

# Dockerfile path is read from the local tree; build context is the archive.
git show "${SOURCE_COMMIT}:deploy/lab04/Dockerfile" >"$DOCKERFILE_TMP"

git archive --format=tar "$SOURCE_COMMIT" | docker build \
  -f "$DOCKERFILE_TMP" \
  --platform "$PLATFORM" \
  --build-arg "SOURCE_COMMIT=${SOURCE_COMMIT}" \
  --build-arg "BUILD_DATE=${BUILD_DATE}" \
  -t "$TAG" \
  -

echo "built ${TAG} from git archive of ${SOURCE_COMMIT}"
