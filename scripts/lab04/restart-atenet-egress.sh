#!/usr/bin/env bash
# Prompt 03A-D: restart atenet-egress after egress-ca-bundle change.
set -euo pipefail
ctx="${KUBE_CONTEXT:-kind-abox}"
if [[ "$(kubectl config current-context)" != "$ctx" ]]; then
  echo "Refusing: select $ctx first." >&2
  exit 1
fi
kubectl --context "$ctx" -n ate-system rollout restart deploy/atenet-egress
kubectl --context "$ctx" -n ate-system rollout status deploy/atenet-egress --timeout=180s
kubectl --context "$ctx" -n ate-system get pod -l app.kubernetes.io/name=atenet-egress -o wide
echo "atenet-egress restarted"
