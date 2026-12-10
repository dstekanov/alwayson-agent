#!/usr/bin/env bash
# Prompt 03A-D: restore ate-system/egress-ca-bundle from a backup YAML and
# restart atenet-egress. Does not touch Lab03 or unrelated releases.
set -euo pipefail
ctx="${KUBE_CONTEXT:-kind-abox}"
backup_dir="${LAB04_EGRESS_CA_BACKUP_DIR:-/tmp/lab04-egress-ca-backup}"
backup="${1:-}"
if [[ -z "$backup" && -f "$backup_dir/LATEST_BACKUP" ]]; then
  backup=$(cat "$backup_dir/LATEST_BACKUP")
fi
if [[ -z "$backup" || ! -f "$backup" ]]; then
  echo "usage: $0 /path/to/egress-ca-bundle-backup.yaml" >&2
  exit 2
fi
if [[ "$(kubectl config current-context)" != "$ctx" ]]; then
  echo "Refusing: select $ctx first." >&2
  exit 1
fi

kubectl --context "$ctx" -n ate-system apply -f "$backup"
kubectl --context "$ctx" -n ate-system rollout restart deploy/atenet-egress
kubectl --context "$ctx" -n ate-system rollout status deploy/atenet-egress --timeout=180s
echo "restored egress-ca-bundle from $backup and restarted atenet-egress"
