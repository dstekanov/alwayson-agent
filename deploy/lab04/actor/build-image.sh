#!/usr/bin/env bash
# Build alwayson-lab04-actor from a clean git archive of one exact commit.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/../../.." && pwd)"
cd "$ROOT"
SOURCE_COMMIT="${SOURCE_COMMIT:-$(git rev-parse HEAD)}"
if ! git cat-file -e "${SOURCE_COMMIT}^{commit}" 2>/dev/null; then
  echo "unknown commit: ${SOURCE_COMMIT}" >&2
  exit 1
fi
PLATFORM="${PLATFORM:-linux/amd64}"
TAG="${TAG:-alwayson-lab04-actor:${SOURCE_COMMIT}}"
CTX="$(mktemp -d)"
trap 'rm -rf "$CTX"' EXIT
git archive --format=tar "$SOURCE_COMMIT" | tar -x -C "$CTX"
docker build \
  -f "$CTX/deploy/lab04/actor/Dockerfile" \
  --platform "$PLATFORM" \
  -t "$TAG" \
  "$CTX"
echo "built ${TAG} from git archive of ${SOURCE_COMMIT}"
