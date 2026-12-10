# Lab 04 — Prompt 03B MAX Scheduled Report

Branch: `lab04/ax`  
Evidence HEAD: `1006563fac9aefbdadf6076044a3a718b80fb1e7`  
Live task: `lab04-sched-20261210-220247`  
Codespace: `lab04-ax` (host scheduler on `127.0.0.1:18114`; in-cluster agent preserved)

## Verdict

**PASS.** Host-side Always-on Agent booked a five-minute report, waited until due time, applied the verified ate-secret Actor Task, collected a live MCP cluster report (including a mid-wait synthetic Event), and returned that report through chat.

## Workflow proof

| Step | Evidence |
|------|----------|
| 1. Chat accepts request | `cluster report in 5 min` → booking reply (`docs/lab04/prompt-03b-samples/01-book.txt`) |
| 2. Booking with due time | `booked_at=2026-12-10T22:02:47Z`, `due_at=2026-12-10T22:07:47Z` |
| 3. No precompute / no early Task | `ax get task` absent before due (`02-pre-due.txt`) |
| 4. Synthetic Event during wait | marker `lab04-03a-fresh-20261210-220247` (`03-event-create.txt`) |
| 5. Due-time Actor dispatch | Task created `2026-12-10T22:07:48Z`; `started_at=22:07:47Z` |
| 6. Actor MCP observation | `source=ax-actor-kubernetes-mcp`, marker in `fresh_markers` |
| 7. Chat delivery | `cluster report status` → `completed` + full report (`05-final-chat.txt`) |

## Timestamps (UTC)

```
booked_at:    2026-12-10T22:02:47Z
due_at:       2026-12-10T22:07:47Z
started_at:   2026-12-10T22:07:47Z
observed_at:  2026-12-10T22:07:57.499040Z
finished_at:  2026-12-10T22:08:00Z
delivered_at: 2026-12-10T22:08:03Z
```

Real wait ≈ 5m00s from booking to due; Actor RESULT `status=ok` with report sha256 `40ce57b3851fe74018814b50421b419b39210c66abc78e6484b642bda8e38f8f`.

## Security preserved

- Task `KUBE_TOKEN=replaced-by-egress`; Gateway `ate-secret://…/lab04-actor-kube/token`.
- No host `CLUSTER_REPORT` env; no JWT embedded in Task YAML.
- Host scheduler uses `--context kind-abox` without changing the owner's current kubectl context.
- In-cluster Lab 04 agent left running; host process is a separate opt-in (`ALWAYSON_LAB04_AX=1`).

## Samples

- `docs/lab04/prompt-03b-samples/cluster-report.json`
- `docs/lab04/prompt-03b-samples/RESULT.json`
- `docs/lab04/prompt-03b-samples/05-final-chat.txt`
- `docs/lab04/prompt-03b-samples/06-timestamps.txt`

## Reproduce

```bash
# Codespace with kind-abox; disk headroom required for go build if bin missing
export ALWAYSON_LAB04_AX=1 LAB04_REPO_ROOT=$PWD
bash scripts/lab04/run-scheduled-report.sh
```
