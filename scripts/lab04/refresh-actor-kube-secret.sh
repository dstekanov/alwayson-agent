#!/usr/bin/env bash
# Mint a short-lived lab04-alwayson SA token into ax-system/lab04-actor-kube.
# Never prints the token. Never embeds it into an AX Task definition.
set -euo pipefail
cd "$(dirname "$0")/../.."
ctx="${KUBE_CONTEXT:-kind-abox}"
duration="${LAB04_ACTOR_TOKEN_DURATION:-1h}"
# Use --context only; do not change the owner's current kubectl context.
if ! kubectl --context "$ctx" get ns lab04-alwayson >/dev/null 2>&1; then
  echo "Refusing: cannot reach context $ctx / namespace lab04-alwayson." >&2
  exit 1
fi

kubectl --context "$ctx" apply -f deploy/lab04/actor-kube-secret.yaml >/dev/null

token=$(kubectl --context "$ctx" -n lab04-alwayson create token lab04-alwayson --duration="$duration")
if [[ -z "$token" || "$token" != eyJ* ]]; then
  echo 'failed to mint scoped SA token' >&2
  exit 1
fi

tmp=$(mktemp)
trap 'rm -f "$tmp"; unset token' EXIT
kubectl --context "$ctx" -n ax-system create secret generic lab04-actor-kube \
  --from-literal=token="$token" \
  --dry-run=client -o yaml >"$tmp"
unset token
# Preserve credential allowlist label required by Substrate namespace-policy.
kubectl --context "$ctx" apply -f "$tmp" >/dev/null
kubectl --context "$ctx" -n ax-system label secret lab04-actor-kube \
  app.kubernetes.io/name=alwayson \
  app.kubernetes.io/part-of=lab04 \
  ax.io/credential=true \
  --overwrite >/dev/null

echo "refreshed ax-system/lab04-actor-kube token (duration=$duration, value not printed)"
