# Lab 04 Prompt 03A — MAX Actor Execution Proof

Date: 2026-12-10  
Branch: `lab04/ax`  
Base: `b20d2bb`  
Evidence HEAD: `48eef195fd0f4544d93d5422d5d9828c723cc44c`

## Goal

Prove an AX Task actor independently collects fresh Kubernetes observations through its own `kubernetes-mcp-server` process and writes a bounded `/workspace/cluster-report.json`. The host must not precompute a `CLUSTER_REPORT` body into the Task.

## Approach

| Piece | Choice |
|---|---|
| Task image | Public `docker.io/library/python:3.12-slim@sha256:4a68d3169325c47e1bafbb86425220f03fbdff6f079a419e8d39407183288217` |
| Runner | abox `AX_RUNNER_VOLUME_IMAGE` (`ghcr.io/google/ax/ax-runner-volume@sha256:a85dc4ac…`) |
| MCP | `kubernetes-mcp-server` **v0.1.3** linux-amd64, sha256 `363e43a7d865ad2d487f88a827b7d37cdd5b56b4ca6fd86affcd0e231a4104a6`, fetched inside the sandbox |
| Identity | Short-lived token for ServiceAccount `lab04-alwayson` (existing RBAC); `KUBE_TOKEN` / `KUBE_CA_DATA` only |
| Gateway | `tlsPassthrough` to `kubernetes.default.svc.cluster.local:443` + HTTPS egress to GitHub release hosts for the MCP binary |
| Scripts | `scripts/lab04/actor_boot.py` → download MCP; `actor_report.py` → stdio MCP client → report |

ATE cannot pull a kind-local image tag from Docker Hub (`UNAUTHORIZED` on `library/alwayson-lab04-actor@sha256:…`). The optional baked image under `deploy/lab04/actor/` remains for a registry ATE can pull; live proof uses the public Python digest.

## Live run

| Field | Value |
|---|---|
| Task | `lab04-actor-20261210-202747` |
| Actor UID | `ad38755e-e3ac-4c8a-a1c0-da14c8d417a5` |
| State (capture) | `TASK_STATE_RUNNING` |
| Marker Event | `lab04-03a-fresh-20261210-202747` (ns `lab04-alwayson`) |
| `observed_at` | `2026-12-10T20:27:59.695288Z` |
| Report sha256 | `240ec4f7440ca673dad839492249a2522d74f082bb3e7aacb37d7af93458d9cc` |
| `source` | `ax-actor-kubernetes-mcp` |
| Namespaces | 16 (includes `lab04-alwayson`, `ax-system`, `xray`, …) |
| Pods (`lab04-alwayson`) | 1 × `Running` — `alwayson-79bf6fc97c-fs22b` |
| Events | 119; reasons include `Lab04ActorProof: 4`; fresh markers include `lab04-03a-fresh-20261210-202747` |
| `CLUSTER_REPORT` in Task YAML | **0** matches |

### Anti-pattern check

P0 `internal/lab04/scheduler.go` still embeds a host kubectl summary into Task env. This Prompt **does not** use that path. Apply script mints only SA token + CA; report body is produced in-actor after MCP tool calls.

### MCP wire notes

- stdio uses **newline-delimited JSON** (not Content-Length) for v0.1.3.
- `namespaces_list` / `pods_list_in_namespace` return kubectl-style **tables**.
- `events_list` returns **YAML** blocks after a comment header.

## Artifacts

- `scripts/lab04/actor_report.py`, `actor_boot.py`, `apply-actor-report.sh`, `actor-report-task.yaml.tmpl`
- `deploy/lab04/actor/` (optional registry bake; not used for this live proof)
- Sample report body (sanitized; no tokens) captured in Codespace `/tmp/lab04-03a-report.json` and mirrored below.

```json
{
  "schema": "lab04-actor-cluster-report/v1",
  "source": "ax-actor-kubernetes-mcp",
  "mcp_server": "kubernetes-mcp-server",
  "mcp_protocol": "2025-03-26",
  "observed_at": "2026-12-10T20:27:59.695288Z",
  "namespace_focus": "lab04-alwayson",
  "namespaces": { "count": 16 },
  "pods": { "total": 1, "phases": { "Running": 1 } },
  "events": {
    "count": 119,
    "fresh_markers": [
      "lab04-03a-fresh-20261210-201319",
      "lab04-03a-fresh-20261210-201440",
      "lab04-03a-fresh-20261210-201703",
      "lab04-03a-fresh-20261210-202747"
    ]
  }
}
```

## Limitations

- No scheduling / booking / chat delivery (Prompt 03A only).
- Pod `STATUS` from MCP tables is not readiness.
- Fresh markers include earlier 03A probe Events from the same day.
- EGO remains degraded (untouched). Lab03 / QA Agent untouched.
- Custom actor image requires a pullable registry before ATE can use it instead of in-sandbox MCP download.

## UI

Studio `http://127.0.0.1:8080/` and agent `http://127.0.0.1:8090/` were forwarded from Codespace `lab04-ax` during the run for observation.
