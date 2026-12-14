# Lab05 MAX live execution evidence

All timestamps are UTC. This was run in the owner-authorized Codespace `lab05-temporal-demo-7w9xx7rw5x3pvg7`, context `kind-abox`, against its existing Temporal Server; no second Temporal server was deployed.

## Execution identity

- Request ID: `lab05-20261214-204228`
- Workflow ID: `lab05-status-68e70b9ec873711d06969f7e9f5a72546cbdd580badb535afced81d10a526756`
- Run ID: `01a2764b-a27e-7b56-8bce-126cbcdca77c`
- Task queue: `lab05-status`
- Target: `apps/v1 Deployment/temporal` in namespace `temporal`
- Client `requested_at`: `2026-12-14T20:43:17.995751972Z`
- Workflow `due_at`: `2026-12-14T20:48:18.024824887Z` (`workflow.Now() + 5m`)
- Synthetic marker: `before-20261214-204228` → `after-20261214-204228`
- Returned marker resourceVersion: `10258`

## Timeline

| Time (UTC) | Evidence |
| --- | --- |
| 20:43:03 | Marker ConfigMap creation timestamp (before value). |
| 20:43:18.042238878 | History checkpoint 1: `TimerStarted`, timeout `300s`; no Activity scheduled. |
| 20:43:56 | Owned Go worker stopped. |
| After 20:43:56 and by 20:44:48 | Marker changed while the worker was stopped; value was confirmed as `after-20261214-204228` by 20:44:48. |
| 20:48:18.044386675 | History checkpoint 2: `TimerFired` while worker remained stopped; no Activity scheduled. |
| 20:48:23.047198453 | A workflow task timed out during the outage; Temporal rescheduled it. No collection Activity was scheduled until a worker resumed the workflow. |
| 20:48:57 | Same worker implementation restarted on `lab05-status`. |
| 20:48:57.861544138 | Activity scheduled. |
| 20:48:57.861923346 | Activity started. |
| 20:48:57.878056639 | Kubernetes snapshot observed. |
| 20:48:57.880225116 | Activity completed. |
| 20:48:57.892850393 | History checkpoint 3: `WorkflowExecutionCompleted`, same Workflow ID and Run ID. |
| 20:49:34 | Owned Go worker stopped after completion. |

The observation was about 39.85 seconds after `due_at`. Final history contains 18 events, with exactly one `ActivityTaskScheduled`, one `ActivityTaskStarted`, and one `ActivityTaskCompleted`. The middle checkpoint contains nine events and no Activity event; workflow-task timeout/re-scheduling while no worker polled the queue is expected. These observations establish this run's behavior only; they do not guarantee exactly-once external effects under Activity retries.

## Collected status

The result at [`result.json`](result.json) reports `Deployment/temporal` with `replicas=1`, `ready_replicas=1`, `available_replicas=1`, and `unavailable_replicas=0`; both Deployment conditions were `True`. It returns the updated marker value and `observed_at=2026-12-14T20:48:57.878056639Z`.

Temporal container image: `docker.io/temporalio/temporal:1.10.2@sha256:ab03d4a30532dab7c630599232e4c85b860e8bc874e0d3cb839855d7c373ac00`. Kubernetes server: `v1.37.0`. Go toolchain selected in the Codespace: `go1.27.4 linux/amd64`; Temporal Go SDK: `v1.52.0`.

## History checkpoints

- [`history-1-before-stop.json`](history-1-before-stop.json): `TimerStarted`, no collection Activity.
- [`history-2-after-timer-worker-stopped.json`](history-2-after-timer-worker-stopped.json): `TimerFired` while worker stopped, no collection Activity.
- [`history-3-completed.json`](history-3-completed.json): completed workflow and one completed collection Activity.

The complete booking and result are in [`booking.json`](booking.json) and [`result.json`](result.json). Automated test outputs are in [`test-full.txt`](test-full.txt) and [`test-temporal-server.txt`](test-temporal-server.txt); `vet.txt` is empty because `go vet ./...` exited successfully without diagnostics.
