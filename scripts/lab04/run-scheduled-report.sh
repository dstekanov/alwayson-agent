#!/usr/bin/env bash
# Prompt 03B: host-side 5-minute booking -> due-time Actor MCP report via chat.
# Preserves the in-cluster agent. Does not change the owner's kubectl context.
set -euo pipefail
cd "$(dirname "$0")/../.."
export PATH="$HOME/.ax/bin:$PATH"
ctx="${KUBE_CONTEXT:-kind-abox}"
listen="${LAB04_HOST_LISTEN:-127.0.0.1:18114}"
marker="lab04-03a-fresh-$(date -u +%Y%m%d-%H%M%S)"
evidence_dir="${LAB04_EVIDENCE_DIR:-/tmp/lab04-03b-evidence}"
mkdir -p "$evidence_dir"

command -v kubectl >/dev/null
command -v ax >/dev/null
command -v curl >/dev/null
command -v python3 >/dev/null

if ! kubectl --context "$ctx" get ns lab04-alwayson >/dev/null 2>&1; then
  echo "Refusing: cannot reach $ctx / lab04-alwayson" >&2
  exit 1
fi

chat() {
  local text=$1 out=$2
  curl -fsS -N -X POST "http://${listen}/api/chat" \
    -H 'content-type: application/json' \
    --data "$(python3 -c 'import json,sys; print(json.dumps({"messages":[{"role":"user","text":sys.argv[1]}]}))' "$text")" \
    | tee "$out" \
    | python3 -c '
import json,sys
for line in sys.stdin:
    line=line.strip()
    if line.startswith("data: "):
        try:
            obj=json.loads(line[6:])
        except Exception:
            continue
        if obj.get("type")=="text":
            print(obj.get("text",""))
'
}

export GOPATH="${GOPATH:-$HOME/go}"
export GOMODCACHE="${GOMODCACHE:-$HOME/go/pkg/mod}"
export GOCACHE="${GOCACHE:-$HOME/.cache/go-build}"
if [[ ! -x ./bin/alwayson ]]; then
  echo "building host alwayson…"
  make build
else
  echo "reusing existing ./bin/alwayson"
fi

# Stop a prior host scheduler on the same port if we started one earlier.
if [[ -f "$evidence_dir/host.pid" ]]; then
  kill "$(cat "$evidence_dir/host.pid")" 2>/dev/null || true
  rm -f "$evidence_dir/host.pid"
fi

export ALWAYSON_LAB04_AX=1
export LAB04_REPO_ROOT="$PWD"
# Host scheduler only: no Gemini required for operator phrases.
./bin/alwayson --context "$ctx" --workspace lab04-abox \
  --mcp-listen="$listen" \
  --chat --voice=false \
  >"$evidence_dir/host.log" 2>&1 &
echo $! >"$evidence_dir/host.pid"
sleep 2

if ! curl -fsS "http://${listen}/healthz" >/dev/null 2>&1; then
  # Some builds expose health only on /; try chat readiness by status phrase.
  true
fi

echo "=== booking via chat ==="
chat "cluster report in 5 min" "$evidence_dir/01-book.sse" | tee "$evidence_dir/01-book.txt"
booked_task=$(python3 -c 'import re,sys; t=open(sys.argv[1]).read(); m=re.search(r"(lab04-sched-[0-9-]+)", t); print(m.group(1) if m else "")' "$evidence_dir/01-book.txt")
echo "booked_task=$booked_task" | tee "$evidence_dir/task-name.txt"
if [[ -z "$booked_task" ]]; then
  echo "failed to parse booking task name" >&2
  exit 1
fi

echo "=== mid-wait: assert Actor Task not created yet ==="
if ax --context "$ctx" -a default get task "$booked_task" >/dev/null 2>&1; then
  echo "FAIL: task $booked_task existed before due time" >&2
  exit 1
fi
echo "ok: task absent before due" | tee "$evidence_dir/02-pre-due.txt"

echo "=== mid-wait: synthetic Event marker=$marker ==="
kubectl --context "$ctx" -n lab04-alwayson create -f - <<EOF | tee "$evidence_dir/03-event-create.txt"
apiVersion: v1
kind: Event
metadata:
  generateName: lab04-03b-
  namespace: lab04-alwayson
involvedObject:
  apiVersion: v1
  kind: Namespace
  name: lab04-alwayson
  namespace: lab04-alwayson
reason: Lab04ScheduledReport
message: "${marker} synthetic marker injected during booking wait"
type: Normal
count: 1
source:
  component: lab04-prompt-03b
EOF
echo "$marker" >"$evidence_dir/marker.txt"

echo "=== waiting for due time + Actor completion (status poll) ==="
deadline=$(( $(date +%s) + 720 ))
completed=0
while (( $(date +%s) < deadline )); do
  chat "cluster report status" "$evidence_dir/04-status.sse" >"$evidence_dir/04-status.txt" || true
  if grep -q 'completed' "$evidence_dir/04-status.txt" && grep -q 'ax-actor-kubernetes-mcp' "$evidence_dir/04-status.txt"; then
    completed=1
    break
  fi
  if grep -qE 'failed|cancelled' "$evidence_dir/04-status.txt"; then
    echo "scheduler ended unsuccessfully:" >&2
    cat "$evidence_dir/04-status.txt" >&2
    exit 1
  fi
  sleep 15
done

if [[ "$completed" != "1" ]]; then
  echo "timed out waiting for completed report" >&2
  cat "$evidence_dir/04-status.txt" >&2
  exit 1
fi

cp "$evidence_dir/04-status.txt" "$evidence_dir/05-final-chat.txt"
if ! grep -q "$marker" "$evidence_dir/05-final-chat.txt"; then
  echo "FAIL: actor report did not observe marker $marker" >&2
  exit 1
fi

python3 - <<'PY' "$evidence_dir/05-final-chat.txt" "$evidence_dir/06-timestamps.txt"
import re,sys
text=open(sys.argv[1]).read()
keys=["booked_at","due_at","started_at","observed_at","finished_at","delivered_at"]
out=[]
for k in keys:
    m=re.search(rf"{k}:\s*(\S+)", text)
    out.append(f"{k}: {m.group(1) if m else 'MISSING'}")
open(sys.argv[2],"w").write("\n".join(out)+"\n")
print("\n".join(out))
PY

echo "PASS: Prompt 03B scheduled Actor report delivered through chat" | tee "$evidence_dir/RESULT.txt"
echo "evidence: $evidence_dir"
