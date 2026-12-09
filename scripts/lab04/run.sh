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
ax4() { ax --context "$ctx" "$@"; }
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
    existing=$(ax4 get tasks)
    if printf '%s\n' "$existing" | awk '$1=="lab04-sample"{found=1} END{exit !found}'; then
      echo 'Sample already exists; inspect it before rerunning.' >&2; exit 1
    fi
    ax4 apply -f scripts/lab04/sample.yaml
    ax4 resume task lab04-sample
    ax4 describe task lab04-sample
    # The probe is created by SSH, not the task's boot command.
    probe="lab04-$(date +%s)-$$"
    ax4 ssh lab04-sample -- sh -c 'printf "%s\n" "$1" > /workspace/lab04-probe' sh "$probe"
    ax4 suspend task lab04-sample
    ax4 describe task lab04-sample
    ax4 resume task lab04-sample
    observed=$(ax4 ssh lab04-sample -- cat /workspace/lab04-probe)
    [[ "$observed" == "$probe" ]] || { echo 'Workspace probe did not survive resume' >&2; exit 1; }
    echo 'PASS: workspace probe survived suspend/resume.'
    ax4 describe task lab04-sample
    echo 'Inspect the actor in Studio; explicit cleanup: ax --context kind-abox delete task lab04-sample'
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
