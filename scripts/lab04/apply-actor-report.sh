#!/usr/bin/env bash
# Apply Prompt 03A actor Task: scoped SA token + public Python image, no host report.
# Run inside the Lab 04 Codespace with kind-abox selected.
set -euo pipefail
cd "$(dirname "$0")/../.."
export PATH="$HOME/.ax/bin:$PATH"
ctx=kind-abox
command -v kubectl >/dev/null
command -v ax >/dev/null
command -v python3 >/dev/null
if [[ "$(kubectl config current-context)" != "$ctx" ]]; then
  echo 'Refusing: select kind-abox first.' >&2
  exit 1
fi
name="${LAB04_ACTOR_TASK_NAME:-lab04-actor-$(date -u +%Y%m%d-%H%M%S)}"
if ! [[ "$name" =~ ^[a-z0-9]([-a-z0-9]*[a-z0-9])?$ ]]; then
  echo "invalid task name $name" >&2
  exit 1
fi

token=$(kubectl --context "$ctx" -n lab04-alwayson create token lab04-alwayson --duration=1h)
ca=$(kubectl --context "$ctx" get configmap kube-root-ca.crt -o jsonpath='{.data.ca\.crt}' | base64 | tr -d '\n')
if [[ -z "$token" || -z "$ca" ]]; then
  echo 'failed to mint scoped SA token or read cluster CA' >&2
  exit 1
fi

tmp=$(mktemp)
trap 'rm -f "$tmp"; unset token ca LAB04_TMP_TOKEN LAB04_TMP_CA' EXIT
export LAB04_TMP_TOKEN="$token"
export LAB04_TMP_CA="$ca"
unset token ca
python3 - "$name" "$tmp" <<'PY'
import base64, os, pathlib, sys
name, out = sys.argv[1], sys.argv[2]
root = pathlib.Path(".")
boot_b64 = base64.b64encode((root / "scripts/lab04/actor_boot.py").read_bytes()).decode()
script_b64 = base64.b64encode((root / "scripts/lab04/actor_report.py").read_bytes()).decode()
text = (root / "scripts/lab04/actor-report-task.yaml.tmpl").read_text(encoding="utf-8")
text = (
    text.replace("TASK_NAME_PLACEHOLDER", name)
    .replace("KUBE_TOKEN_PLACEHOLDER", os.environ["LAB04_TMP_TOKEN"])
    .replace("KUBE_CA_DATA_PLACEHOLDER", os.environ["LAB04_TMP_CA"])
    .replace("BOOT_B64_PLACEHOLDER", boot_b64)
    .replace("ACTOR_SCRIPT_B64_PLACEHOLDER", script_b64)
)
pathlib.Path(out).write_text(text, encoding="utf-8")
PY
unset LAB04_TMP_TOKEN LAB04_TMP_CA

ax --context "$ctx" -a default apply -f "$tmp"
echo "applied task=$name image=python:3.12-slim@sha256:4a68d316… (token redacted)"
echo "$name" >"/tmp/lab04-actor-task-name"
