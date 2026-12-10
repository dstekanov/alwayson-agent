#!/usr/bin/env bash
# Apply Prompt 03A-C actor Task: public Python image, gateway-injected kube token.
# Does NOT embed SA tokens or CA material into the Task definition.
set -euo pipefail
cd "$(dirname "$0")/../.."
export PATH="$HOME/.ax/bin:$PATH"
ctx="${KUBE_CONTEXT:-kind-abox}"
command -v kubectl >/dev/null
command -v ax >/dev/null
command -v python3 >/dev/null
# Use --context only; do not change the owner's current kubectl context.
if ! kubectl --context "$ctx" get ns lab04-alwayson >/dev/null 2>&1; then
  echo "Refusing: cannot reach context $ctx / namespace lab04-alwayson." >&2
  exit 1
fi
name="${LAB04_ACTOR_TASK_NAME:-lab04-actor-$(date -u +%Y%m%d-%H%M%S)}"
if ! [[ "$name" =~ ^[a-z0-9]([-a-z0-9]*[a-z0-9])?$ ]]; then
  echo "invalid task name $name" >&2
  exit 1
fi

# Refresh Secret used by Gateway ate-secret:// — never copy into Task YAML.
bash scripts/lab04/refresh-actor-kube-secret.sh

tmp=$(mktemp)
trap 'rm -f "$tmp"' EXIT
python3 - "$name" "$tmp" <<'PY'
import base64, pathlib, sys
name, out = sys.argv[1], sys.argv[2]
root = pathlib.Path(".")
boot_b64 = base64.b64encode((root / "scripts/lab04/actor_boot.py").read_bytes()).decode()
script_b64 = base64.b64encode((root / "scripts/lab04/actor_report.py").read_bytes()).decode()
text = (root / "scripts/lab04/actor-report-task.yaml.tmpl").read_text(encoding="utf-8")
if "KUBE_TOKEN_PLACEHOLDER" in text or "KUBE_CA_DATA_PLACEHOLDER" in text:
    raise SystemExit("template still has credential placeholders — refuse apply")
if "replaced-by-egress" not in text:
    raise SystemExit("template missing replaced-by-egress placeholder")
if "ate-secret://k8s.io/default/ax-system/lab04-actor-kube/token" not in text:
    raise SystemExit("template missing ate-secret credentialUri")
text = (
    text.replace("TASK_NAME_PLACEHOLDER", name)
    .replace("BOOT_B64_PLACEHOLDER", boot_b64)
    .replace("ACTOR_SCRIPT_B64_PLACEHOLDER", script_b64)
)
# Guard env values only (script base64 may coincidentally contain "eyJ").
import re
for m in re.finditer(r"name:\s*(KUBE_TOKEN|KUBE_CA_DATA)\n\s+value:\s*(\S+)", text):
    key, val = m.group(1), m.group(2).strip('"')
    if key == "KUBE_TOKEN" and val != "replaced-by-egress":
        raise SystemExit(f"refusing apply: KUBE_TOKEN must be replaced-by-egress, got {val[:16]!r}…")
    if key == "KUBE_CA_DATA":
        raise SystemExit("refusing apply: KUBE_CA_DATA must not appear in Task YAML")
if re.search(r"name:\s*KUBE_TOKEN\n\s+value:\s*eyJ", text):
    raise SystemExit("refusing apply: KUBE_TOKEN looks like a JWT")
pathlib.Path(out).write_text(text, encoding="utf-8")
PY

ax --context "$ctx" -a default apply -f "$tmp"
echo "applied task=$name (KUBE_TOKEN=replaced-by-egress; Secret injection via Gateway)"
echo "$name" >"/tmp/lab04-actor-task-name"
