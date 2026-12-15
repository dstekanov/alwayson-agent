# Lab 05 — Final report

**Date:** December 14, 2026
**Verified implementation:** [099a170d909c30f39d44a3e034764d76e160390a](https://github.com/dstekanov/alwayson-agent/commit/099a170d909c30f39d44a3e034764d76e160390a)
**Scope:** instructor infrastructure and Kubernetes exercise, MAX durable status workflow, and patterns for a future QA Agent.

## 1. Instructor demo

The Lab05 Codespace deployed the instructor infrastructure, and the Kubernetes workload failure and recovery were reproduced. The pinned abox checkout was v1.9.1 at `f3f1b575691de4d167172928ace295c81c315dd8`; the Always-on chart was 0.13.2 and the Flux OCI artifact was `releases-temporal-demo:1.9.1` with digest `sha256:199798dde7baad4420187f1c72943811897aed225c8392d3abb87d2c0ddf9182`. See the [pinned upstream source](https://github.com/den-vasyliev/abox/tree/f3f1b575691de4d167172928ace295c81c315dd8) for the instructor material.

The Always-on RCA, Spot and Reflection paths were blocked by missing provider credentials. The missing `alwayson-anthropic` configuration was an observed blocker; Gemini and Anthropic functionality was not established for this environment. No paid model call was made, and no issue closure or completed reflection is claimed. The saved evidence bundle below covers MAX; it does not contain a separate complete demo-web event transcript.

Infrastructure deployment did not establish readiness of every component. After a Codespace restart, Temporal, X-Ray and Cinny were available; Matrix, AX, EGO and Always-on still had configuration or dependency blockers. These included missing `matrix-config`, `ax-postgres`, `ego-otlp-token`, and pending AX identity/trust and Always-on dependencies. The MAX experiment used the existing Temporal Server and direct read-only Kubernetes access.

## 2. MAX: durable status request

A request booked a status collection five minutes in the future. The workflow retained the client's `requested_at` for provenance and calculated `due_at` from `workflow.Now()`. It waited on a Temporal timer, then scheduled a read-only Activity to fetch the Deployment and a synthetic ConfigMap. The worker was stopped before the timer fired, and the marker was changed while it was stopped. After restart, the same execution returned the changed marker and current Deployment status.

```mermaid
flowchart LR
    C["CLI: schedule / query / result"] --> T["Temporal Server: history, timer, task queue"]
    T --> W["Go worker: StatusWorkflow"]
    W -->|"after timer"| A["CollectStatusActivity"]
    A --> K["Kubernetes API: Deployment and ConfigMap GET"]
    K --> A
    A --> W
    W -->|"result"| T
    T --> C
```

The Workflow owns deterministic orchestration; the Activity owns network I/O. The worker uses the named `kind-abox` context. The Activity has a 30-second start-to-close timeout, a two-minute schedule-to-close timeout and at most three attempts. The stable Workflow ID is derived from the request ID. The CLI checks for an open execution and the start request also sets conflict policy `FAIL` and reuse policy `REJECT_DUPLICATE`. See [workflow and Activity](../../internal/lab05/status.go), [CLI](../../cmd/lab05-status/main.go) and [run instructions](max-durable-status.md).

### Actual experiment timeline

Times below are Chicago time (CST, December 14); the [recorded timeline](evidence/timeline.md) and histories contain precise UTC timestamps.

| Time (CST) | Observation |
| --- | --- |
| 14:43:17–14:43:18 | Request booked; timer started for 300 seconds. Checkpoint 1 had no collection Activity. |
| 14:43:56 | Owned worker stopped. |
| By 14:44:48 | Synthetic marker changed from `before-20261214-204228` to `after-20261214-204228` while worker was stopped. |
| 14:48:18 | `TimerFired` recorded with worker stopped. Checkpoint 2 had nine events and no collection Activity. |
| 14:48:23 | A workflow task timed out and was rescheduled while no worker polled. |
| 14:48:57 | Worker restarted; Activity scheduled, started and completed. Fresh Kubernetes observation at 14:48:57.878; workflow completed at 14:48:57.893. |
| 14:49:34 | Owned worker stopped after completion. |

- Workflow ID: `lab05-status-68e70b9ec873711d06969f7e9f5a72546cbdd580badb535afced81d10a526756`
- Run ID: `01a2764b-a27e-7b56-8bce-126cbcdca77c`; task queue: `lab05-status`.
- Client `requested_at`: `2026-12-14T20:43:17.995751972Z`; workflow `due_at`: `2026-12-14T20:48:18.024824887Z`.
- Result: `Deployment/temporal`, 1 replica, 1 ready, 1 available, 0 unavailable; updated marker and resource version `10258`. Observation was about 39.85 seconds after due time. Final history had 18 events and one scheduled, started and completed collection Activity.
- A separate real-server duplicate-open test returned the same open Run ID on the second start; no second open execution was created. This is evidence for that test, not a guarantee about arbitrary external effects.

### Verification and evidence

The full Go test suite, real Temporal Server integration test, `go vet ./...`, `make build` and the standalone CLI build passed. Tests cover timer ordering, invalid input, Activity failure, and read-only Kubernetes calls with a fake client. The integration test used the actual server. The selected toolchain was Go 1.27.4; Temporal Go SDK 1.52.0, Kubernetes 1.37.0, and Temporal image `docker.io/temporalio/temporal:1.10.2@sha256:ab03d4a30532dab7c630599232e4c85b860e8bc874e0d3cb839855d7c373ac00`.

- Histories: [before worker stop](evidence/history-1-before-stop.json), [timer fired with worker stopped](evidence/history-2-after-timer-worker-stopped.json), [completed](evidence/history-3-completed.json).
- Data: [booking](evidence/booking.json), [result](evidence/result.json), [marker change](evidence/marker-update.yaml).
- Verification: [commands](evidence/commands.txt), [verification summary](evidence/verification.md), [full test output](evidence/test-full.txt), [real-server test output](evidence/test-temporal-server.txt), [vet output](evidence/vet.txt).

### Lab 04 versus Lab 05

| Concern | Lab 04 | Lab 05 |
| --- | --- | --- |
| Scheduling | Host-side in-memory booking and delayed dispatch | Temporal timer and persisted execution history |
| Execution | AX Task, Runner and Actor ran a deterministic collector using Kubernetes MCP | Go worker ran a read-only Activity against Kubernetes directly |
| Freshness | Synthetic marker changed before dispatch and appeared in the report | Marker changed during worker outage and appeared after restart |
| Recovery | Scheduler process restart recovery was not established | Worker restart resumed the same Workflow ID and Run ID |
| Delivery and duplicate handling | Status pull and a single lab booking | Query/result CLI; stable ID and duplicate-open protection tested on the server |

Lab 04 demonstrated delegated execution. Lab 05 demonstrated durable orchestration with a different collector; it did not establish an AX integration for the new workflow. [Lab 04 scheduled report](https://github.com/dstekanov/alwayson-agent/blob/6ef0a1b1a2105de2b0803d882c3fc73e93411547/docs/lab04/prompt-03b-scheduled-report.md).

## 3. Architecture patterns for a future QA Agent

These are design choices for a future agent, not implemented QA Agent features. A possible boundary is an event adapter that validates input, a workflow that owns lifecycle and decisions, and Activities that perform scoped tool operations.

```mermaid
flowchart TD
    E["Validated issue or test event"] --> S["Signal with Start"]
    S --> Q["Entity Workflow: per issue"]
    Q --> B["Accumulate events / timers"]
    B --> Q
    Q --> F["Bounded child workflows / Activities"]
    F --> K["Scoped Kubernetes, GitHub or MCP reads"]
    F --> X["X-Ray retrieval and memory Activities"]
    F --> Q
    Q --> H["Human approval for protected actions"]
    H --> Q
    Q --> M["Authorized action Activity"]
    Q --> N["Continue-As-New with compact state"]
    F -. optional execution .-> A["AX / Agent Substrate Actor"]
```

| Pattern | Practical use | Trade-off |
| --- | --- | --- |
| [Entity Workflow](https://docs.temporal.io/design-patterns/entity-workflow) | Keep one long-lived workflow per issue or test session; serialize lifecycle decisions by stable ID. | Hot entities can bottleneck and histories grow; partition and manage history. |
| [Signal with Start](https://docs.temporal.io/design-patterns/signal-with-start) | Deliver an event while starting the entity if absent, avoiding a separate start-then-signal race. | Deduplicate event IDs and choose workflow ID policies; delivery is not proof of processing. |
| [Child Workflows](https://docs.temporal.io/design-patterns/child-workflows) | Delegate a service investigation or test suite to a separate workflow with its own history. | More executions and lifecycle coordination; choose parent close policy and cancellation behavior. |
| [Event Accumulator](https://docs.temporal.io/design-patterns/event-accumulator) | Buffer related alerts and process a batch after a quiet period. | Bound the buffer and deduplication state; define maximum wait and handling of late events. |
| [Parallel Execution](https://docs.temporal.io/design-patterns/parallel-execution) | Fan out independent read-only checks and collect results. | Bound concurrency and rate limits; define partial failure and cancellation behavior. |
| [Approval](https://docs.temporal.io/design-patterns/approval) | Wait for an authorized human decision before a protected change. | Authenticate the approver, record the decision and handle timeout or stale approval. |
| [Continue-As-New](https://docs.temporal.io/design-patterns/continue-as-new) | Carry compact entity state into a fresh run before history grows too large. | Run ID changes; explicitly carry state and handle pending messages and children. |
| [Non-Retryable Errors](https://docs.temporal.io/design-patterns/non-retryable-errors) | Fail fast for invalid input or denied access while allowing bounded retries for transient failures. | Misclassification either hides recoverable work or wastes retries; classify errors carefully. |
| [Delayed Callback](https://docs.temporal.io/design-patterns/delayed-callback) | Schedule a later check or notification using a durable timer. | A due time is not a guarantee of immediate execution; handle cancellation and duplicate effects. |

### Replay, retries and storage

[Workflow replay](https://docs.temporal.io/durable-execution) reconstructs deterministic workflow state from recorded events. A completed Activity's recorded result is reused during replay; replay does not redo that completed Activity. Code changes must remain compatible with existing histories; see [Go workflow versioning](https://docs.temporal.io/develop/go/workflows/versioning).

[Activity retries](https://docs.temporal.io/encyclopedia/retry-policies) can run Activity code again after failure or an unacknowledged completion. An external effect may already have happened. Use idempotency keys, reconciliation and bounded retries for mutations. The single successful Activity observed here does not establish exactly-once external effects.

| Store | What it represents |
| --- | --- |
| [Temporal Event History](https://docs.temporal.io/encyclopedia/event-history) | Execution events and recorded results used for workflow replay and operational inspection. It is not a semantic knowledge store. |
| [X-Ray](https://triageagent.dev/xray/spec.html) | Semantic memory and retrieval of observations or authored memory cells; persistence depends on deployment. It does not replace a workflow execution log. |
| [Agent Substrate](https://ate.dev/docs/reference/api-guide/) | Runtime state for actors and configured snapshots or volumes. Restoration depends on snapshot type and configuration; it does not reconstruct Temporal workflow decisions. |

## Limitations and unverified functionality

- The experiment restarted the worker, not the Temporal Server. Server disaster recovery, backups, high availability and production load were not tested.
- Provider dependent RCA, Spot and Reflection, issue closure, and model capability remain unverified in this environment. The missing credentials were not bypassed.
- The Codespace is a lab environment; after a restart the local Temporal server state was not retained. The exported JSON histories in this repository preserve the original experiment evidence.
- The Activity reads only. External mutation idempotency, uncertain completion, production security and all retry failure modes were not exercised.
- The future QA architecture and its nine patterns are proposals. No QA Agent or upstream repository was modified. No Codespace cleanup was performed.
