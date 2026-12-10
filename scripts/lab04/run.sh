#!/usr/bin/env bash
# Run in the dedicated Lab 04 Codespace, not the Lab 03 environment.
set -euo pipefail
cd "$(dirname "$0")/../.."
export PATH="$HOME/.ax/bin:$PATH"
ctx=kind-abox
command -v kubectl >/dev/null
command -v ax >/dev/null
if [[ "$(kubectl config current-context)" != "$ctx" ]]; then
  echo 'Refusing to run: select the dedicated Lab 04 kind-abox kubeconfig/context first.' >&2; exit 1
fi
kube() { kubectl --context "$ctx" "$@"; }
ax4() { ax --context "$ctx" -a default "$@"; }

# Bounded poll for AX Task conditions. Does not assume readiness after resume/suspend.
# Usage: wait_task_cond <name> <Suspended|Ready> <timeout_seconds>
wait_task_cond() {
  local name=$1 want=$2 timeout=${3:-300}
  local start now state
  start=$(date +%s)
  while true; do
    ax4 get task "$name" -o yaml >"/tmp/ax-task-${name}.yaml" 2>/dev/null || true
    state=$(awk '/^[[:space:]]*state:/{print $2; exit}' "/tmp/ax-task-${name}.yaml" || true)
    case "$want" in
      Suspended)
        if grep -A3 'type: Suspended' "/tmp/ax-task-${name}.yaml" 2>/dev/null | grep -qE 'status: "True"|status: True' \
          || [[ "$state" == *SUSPENDED* ]]; then
          echo "task $name reached Suspended (state=$state)"
          return 0
        fi
        # Apply leaves Ready=False reason=Suspended without a Suspended condition type on some builds.
        if grep -A5 'type: Ready' "/tmp/ax-task-${name}.yaml" 2>/dev/null | grep -q 'reason: Suspended' \
          && [[ "$state" == *SUSPENDED* ]]; then
          echo "task $name Suspended via Ready reason (state=$state)"
          return 0
        fi
        ;;
      Ready)
        if grep -A3 'type: Ready' "/tmp/ax-task-${name}.yaml" 2>/dev/null | grep -qE 'status: "True"|status: True' \
          && grep -A3 'type: WorkspaceReady' "/tmp/ax-task-${name}.yaml" 2>/dev/null | grep -qE 'status: "True"|status: True'; then
          echo "task $name Ready+WorkspaceReady (state=$state)"
          return 0
        fi
        ;;
      *) echo "unknown want=$want" >&2; return 2 ;;
    esac
    now=$(date +%s)
    if (( now - start >= timeout )); then
      echo "timeout waiting for $want on $name (state=$state)" >&2
      return 1
    fi
    sleep 5
  done
}

case "${1:-}" in
  preflight)
    kube get nodes
    kube get helmreleases -A
    kube -n ax-system rollout status deployment/ax-server --timeout=120s
    kube -n xray rollout status deployment/xray --timeout=120s
    ax4 version
    ax4 get tasks
    curl -fsS http://127.0.0.1:8080/healthz >/dev/null
    echo 'AX Studio health endpoint responds. Review nodes and HelmRelease readiness above.'
    ;;
  forward)
    exec kubectl --context "$ctx" -n xray port-forward --address 127.0.0.1 svc/xray 18150:80
    ;;
  sample)
    # Unique name avoids colliding with a prior crashed sample. Override with LAB04_SAMPLE_NAME.
    name="${LAB04_SAMPLE_NAME:-lab04-sample-$(date -u +%Y%m%d-%H%M%S)}"
    if ! [[ "$name" =~ ^[a-z0-9]([-a-z0-9]*[a-z0-9])?$ ]]; then
      echo "invalid sample name $name (RFC 1123 lowercase label)" >&2; exit 1
    fi
    existing=$(ax4 get tasks)
    if printf '%s\n' "$existing" | awk -v n="$name" '$1==n{found=1} END{exit !found}'; then
      echo "Sample $name already exists; inspect it before rerunning." >&2; exit 1
    fi
    tmp=$(mktemp)
    sed "s/^  name: lab04-sample$/  name: ${name}/" scripts/lab04/sample.yaml >"$tmp"
    ax4 apply -f "$tmp"
    rm -f "$tmp"
    wait_task_cond "$name" Suspended 90
    ax4 resume task "$name"
    wait_task_cond "$name" Ready 300
    ax4 get task "$name" -o yaml
    # The probe is created by SSH, not the task's boot command.
    probe="lab04-$(date +%s)-$$"
    ax4 ssh "$name" -- sh -c 'printf "%s\n" "$1" > /workspace/lab04-probe' sh "$probe"
    ax4 ssh "$name" -- sha256sum /workspace/lab04-probe
    ax4 suspend task "$name"
    wait_task_cond "$name" Suspended 300
    ax4 resume task "$name"
    wait_task_cond "$name" Ready 300
    observed=$(ax4 ssh "$name" -- cat /workspace/lab04-probe)
    [[ "$observed" == "$probe" ]] || { echo 'Workspace probe did not survive resume' >&2; exit 1; }
    echo 'PASS: workspace probe survived suspend/resume.'
    ax4 get task "$name" -o yaml
    ax4 suspend task "$name" || true
    wait_task_cond "$name" Suspended 120 || true
    echo "Inspect the actor in Studio; owned sample name=$name"
    echo "Explicit cleanup: ax --context kind-abox -a default delete task $name"
    ;;
  agent)
    : "${LAB04_XRAY_TENANT:?set the scoped X-Ray tenant}"
    : "${MCP_XRAY_TOKEN:?load the non-admin X-Ray token privately}"
    : "${GEMINI_API_KEY:?load the Gemini API key privately}"
    : "${GITHUB_PERSONAL_ACCESS_TOKEN:?load the read-only GitHub token privately}"
    [[ "$LAB04_XRAY_TENANT" =~ ^[a-zA-Z0-9_-]+$ ]] || exit 1
    curl -fsS http://127.0.0.1:18150/healthz >/dev/null
    make build
    # P0 is diagnostic only. Opt in explicitly; ordinary startup remains read-only.
    export ALWAYSON_LAB04_AX="${ALWAYSON_LAB04_AX:-0}"
    exec bin/alwayson --context "$ctx" --workspace lab04-abox \
      --mcp-listen=127.0.0.1:18114 \
      --mcp-server="xray=http://127.0.0.1:18150/mcp/t/$LAB04_XRAY_TENANT" \
      --xray-memory-map="mem.$LAB04_XRAY_TENANT" --xray-map="${LAB04_XRAY_MAP:-catalog}" \
      --mcp-server=k8s=http://127.0.0.1:18097/mcp \
      --mcp-server=github=http://127.0.0.1:18096/mcp \
      --mcp-allow-tools=k8s=pods_list_in_namespace,namespaces_list,resources_list,events_list \
      --mcp-allow-tools=github=get_latest_release,list_releases,get_file_contents,get_release_by_tag,search_code \
      --mcp-github-owner=agent-substrate --mcp-github-owner=triageagent-dev --mcp-github-owner=google/ax \
      --gemini --reflection --reflection-model=gemini-3-flash-preview \
      --chat-prompt-seed=docs/chat-system-prompt.md \
      --reflection-prompt-seed=docs/reflection-system-prompt.md
    ;;
  *) echo 'Usage: bash scripts/lab04/run.sh {preflight|forward|sample|agent}' >&2; exit 2;;
esac
