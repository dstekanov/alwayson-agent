# Lab 04 — AX and Agent Substrate

**Status: implementation candidate; NOT ready for submission.**  
Base: Lab 03 accepted branch at 38d2e53861999ea79a2d7eaf5d4aee4c0e582afb.  
New branch: lab04/ax. Existing Lab 03 cluster and memory remain untouched.

## Lecture alignment update — 2026-12-09

See [revised architecture decisions](lab04/architecture-decisions.md). This runbook documents P0 only: host process and in-memory fixed-command scheduler are diagnostic prototypes, not the final in-cluster deployment or delegated actor/booking/delivery acceptance. Prioritize P1 before claiming MAX. Lab 03 remains submitted and untouched.

## Evidence and limitations

| Assignment | Status |
|---|---|
| abox with AX | Instructor branch configuration reviewed; live deploy not run in this environment |
| Always-on X-Ray, K8s and GitHub MCP | Launch/provision/probe scripts committed; live connections not checked |
| AX and AX Studio | Documentation and pinned sample reviewed; UI not opened |
| Sample sandbox and lifecycle | Manifest and suspend/resume workspace persistence experiment committed; live experiment not run |
| MAX: delayed cluster report | Scheduler and explicit chat operator command implemented; isolated Go race tests passed; full repo build and AX runtime unverified |

The isolated scheduler tests ran with Go 1.23.2 using only the standard library:
```bash
GO111MODULE=off go test -race -count=1 -v scheduler.go scheduler_test.go
```
Three tests passed (delayed submission and duplicate guard, cancellation, report/manifest encoding). Both committed file blob hashes match the locally tested files. This is not a whole-repo Go 1.27.4 build, and no cluster was accessible. No model calls or real sandbox were executed.

## 1. Fresh lab environment

Use a dedicated 4-core / 16 GB Codespace or equivalent disposable Linux host with Docker. Do not reuse or delete the Lab 03 Codespace or change its kubeconfig. Check compute quota before creating another Codespace. The instructor setup installs tools, writes host configuration and starts Studio; review its scripts before running.

```bash
git clone -b feat/ax-studio https://github.com/den-vasyliev/abox.git abox-lab04
cd abox-lab04
git rev-parse HEAD
# Inspect bootstrap/variables.tf, scripts/setup.sh, scripts/seed.sh, scripts/ax.sh.
# The inspected branch follows releases-ax-studio by default.
make run
export PATH="$HOME/.ax/bin:$PATH"
kubectl config current-context
# Expected kind-abox. Record actual Flux revision and images.
```

Use the instructor's published OCI bundle. Do not publish tags or push upstream. If EGO or another Helm release fails, inspect the actual deployed version; do not blindly reuse Lab 03's digest-specific repair.

Studio is already started by make run. If necessary run make studio from abox, not standalone ax-studio and not ax install. The latter can fail because the cluster uses agentgateway instead of the expected Envoy router. Keep the forwarded UI port private.

## 2. Our Always-on Agent

Checkout lab04/ax in the same disposable host. We deliberately run our agent as a host Go process against kind-abox, preserving its existing loopback-only MCP policy. The instructor's packaged Deployment and ATE Task are separate reference implementations, not proof that our binary is deployed in an actor. Do not substitute their image for ours in evidence.

```bash
git clone -b lab04/ax https://github.com/dstekanov/alwayson-agent.git alwayson-lab04
cd alwayson-lab04
bash -n scripts/lab04/run.sh
python3 -m py_compile scripts/lab04/probe.py
go test -race ./internal/lab04
go test -count=1 ./...
go vet ./...
bash scripts/lab04/run.sh preflight
```

Keep this X-Ray forwarding terminal open:
```bash
bash scripts/lab04/run.sh forward
```

In a different terminal, provision a fresh scoped tenant (interactive admin token; never log or paste it). This reuses the verified Lab 03 provisioning implementation with new identifiers and private file location.
```bash
python3 scripts/lab04/probe.py provision
export LAB04_XRAY_TENANT=lab04-course
export MCP_XRAY_TOKEN="$(cat "$HOME/.config/alwayson-lab04/agent-token")"
python3 scripts/lab04/probe.py seed
```

Seed once only on a fresh tenant; a new X-Ray map may need its first remember before chat/reflection prompt seeding. A service catalog is a separate map. For incident analysis, import a compatible synthetic catalog using the Lab 03 procedure; do not assume a local catalog file or the memory seed registers a remote service map.

Start the same official MCP versions previously used in Lab 02: Kubernetes MCP v0.1.3 and GitHub MCP 2.3.0, verified platform binaries. Give Kubernetes MCP a kubeconfig containing ONLY kind-abox, read_only=true, toolsets=["core"], bind_address=127.0.0.1, port=18097, and deny Secret resources. See docs/demo-runbook.md for the known flags. Confirm live configuration and read-only scope, not just a port. GitHub MCP:
```bash
github-mcp-server http --read-only --listen-host 127.0.0.1 --port 18096 --toolsets repos,git
```
Supply a least-privilege GitHub read token and Gemini key privately in the appropriate process environments. Do not print secrets or shell history.

```bash
python3 scripts/lab04/probe.py check
bash scripts/lab04/run.sh agent
```

The probe verifies tool discovery, missing-token denial, non-admin denial, and non-error MCP responses from K8s and GitHub; inspect result semantics separately. Open the loopback agent UI 18114 via private forwarding. Verify all three upstream sessions connected; ask it to list namespaces and read google/ax README, inspect tool trajectory. Verify both prompt seeds and readback. Capture redacted evidence; a direct probe alone does not prove calls via our agent.

## 3. AX sandbox and controllers

```bash
bash scripts/lab04/run.sh sample
```

The sample applies the pinned AX Task runner image from google/ax v0.4.0-rc.2, resumes it, writes a unique workspace probe through SSH, suspends, resumes, and verifies the exact persisted probe. Inspect the Task's desired state and observed state, actor and events in Studio/CLI. Record actual controller and workerpool objects with kubectl api-resources and kubectl get, not guessed resource names. Observe lifecycle transitions and compare with a normal Pod. If the CLI returns before guest SSH is ready, inspect task status and retry the failed read/write stage manually, not the full script. Do not delete an existing task automatically. Cleanup only the named disposable sample after evidence capture.

## 4. MAX

Enable the P0 prototype explicitly with ALWAYSON_LAB04_AX=1 bash scripts/lab04/run.sh agent. The default launch no longer enables it. Our existing chat stays read-only for the model. In the verified chat UI send the exact user command:
```
cluster report in 5 min
```
Then:
```
cluster report status
```

The process-owned scheduler accepts one pending/submitting report, independent of browser request cancellation. At due time it reads pod phases from the explicit kind-abox context, creates a pinned AX Task containing only aggregate counts and observation timestamp (not credentials or raw pod data), and resumes it. The actor writes /workspace/cluster-report.json. No LLM chooses arbitrary shell commands. Verify the generated task and inspect the actual file:
```bash
ax --context kind-abox get tasks
ax --context kind-abox describe task <reported-task-name>
ax --context kind-abox ssh <reported-task-name> -- cat /workspace/cluster-report.json
```
Compare timestamp and pod counts to the cluster at execution time. Observe that there is no task before the due time, and duplicate scheduling is rejected while pending. Capture the real lifecycle and report. Explicitly clean up the named task after collecting evidence.

Limitations: a minimal pod-phase report, not a comprehensive health assessment (Running does not imply Ready); no general planner, recurring scheduler, restart durability, result delivery back to chat, automatic cleanup, or agent-driven arbitrary actor management. The sandbox runs a fixed report command rather than an independent LLM investigation. The scheduler status "submitted" is not an execution-success claim. The full integration and actual 5-minute timing remain unverified. The chat command requires the existing verified prompt and configured model, but does not call the model itself. This is a deliberately narrow opt-in implementation of the MAX example.

## References

- https://github.com/den-vasyliev/abox/tree/feat/ax-studio
- https://github.com/google/ax/tree/v0.4.0-rc.2
- https://github.com/agentexecutor/studio
- https://codelabs.developers.google.com/codelabs/agent-substrate-nutshell
