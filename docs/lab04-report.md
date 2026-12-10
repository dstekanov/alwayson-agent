# Lab 04 — AX and Agent Substrate

**Status: required assignment and functional MAX accepted for course submission, with limitations.**  
Date: December 10, 2026  
Branch: `lab04/ax`  
Lab 03 base: `38d2e53861999ea79a2d7eaf5d4aee4c0e582afb`  
Final live evidence: [`6ef0a1b`](https://github.com/dstekanov/alwayson-agent/commit/6ef0a1b1a2105de2b0803d882c3fc73e93411547)

The Lab 03 environment was kept separate. This report supersedes the initial P0 prototype instructions. The live observations below are reported by the lab operator; repository source and committed evidence were reviewed separately, not independently rerun. Instructor submission and grading are not confirmed.

## Assignment results

| Assignment | Outcome and evidence |
|---|---|
| Deploy abox; connect Always-on to X-Ray, Kubernetes and GitHub MCP | Accepted for the exercised core path. Dedicated Lab 04 Codespace, three KinD nodes, abox OCI 1.0.8, AX v0.4.0-rc.2 and X-Ray v2.12.0. Own non-root Pod connected to all three MCP servers; real calls and synthetic X-Ray memory write/readback reported. [Pod integration commit e4b70e9](https://github.com/dstekanov/alwayson-agent/commit/e4b70e9d69d209da43dc36415b09eb0526a68a00). EGO remained degraded. |
| Explore AX and AX Studio | AX CLI, Studio API and controller/worker inventory exercised in existing abox; [lifecycle report](lab04/ax-lifecycle-report.md). |
| Run sample sandbox and explore lifecycle | Accepted. Initial private GCR image denied anonymous pull. Public digest-pinned Python image plus configured AX Runner Volume enabled apply, resume, suspend and resume. Exact workspace file and SHA-256 survived; not a claim of process/RAM persistence. [Prompt 02B evidence](https://github.com/dstekanov/alwayson-agent/blob/b20d2bb5c5be30481c57d7dcead59aef0b997f09/docs/lab04/ax-lifecycle-report.md#5-prompt-02b--sandbox-runner-corrective-pass). |
| MAX: plan a cluster report in five minutes and execute it via actor | Functional PASS. A separate opt-in host-side Always-on process booked the report, waited five minutes, dispatched a real AX Task, read the actor-produced result and returned it through chat status. [Prompt 03B report](lab04/prompt-03b-scheduled-report.md). |

## Architecture

```mermaid
flowchart TD
    U["Private chat: cluster report in 5 min"] --> S["Host-side Always-on / scheduler"]
    S --> B["In-memory booking; due = +300 seconds"]
    B --> A["AX CLI / Server at due time"]
    A --> T["Agent Substrate Actor"]
    T --> R["AX Runner → Python collector → K8s MCP"]
    R --> G["Egress Gateway: credential injection"]
    G --> K["Kubernetes API"]
    R --> F["/workspace/RESULT.json + cluster-report.json"]
    F --> S
    S --> C["Chat: cluster report status"]
```

The accepted in-cluster Always-on Pod is separate; it connects to X-Ray and scoped K8s/GitHub MCP. It does not receive new scheduling or cluster-admin privileges. X-Ray semantic memory is distinct from the scheduler's operational state and the actor workspace.

## MAX live experiment

Task: `lab04-sched-20261210-220247`.

| UTC, December 10 | Observation |
|---|---|
| 22:02:47 | Chat accepted booking |
| Before due | No task found; synthetic event created |
| 22:07:47 | Due time / dispatch started |
| 22:07:48 | AX Task creation reported |
| 22:07:57.499040 | Actor observation |
| 22:08:00 | Scheduler marked completed |
| 22:08:03 | Report retrieved in chat |

The report includes marker `lab04-03a-fresh-20261210-220247`, introduced during the waiting period. This distinguishes deferred execution from delayed presentation of a precomputed report. The collector enumerated 16 namespaces, one pod in `lab04-alwayson`, and three parsed events; it is not a comprehensive cluster health assessment.

Reported result: `status=ok`; report SHA-256 `40ce57b3851fe74018814b50421b419b39210c66abc78e6484b642bda8e38f8f`.

Evidence: [booking](lab04/prompt-03b-samples/01-book.txt), [pre-due check](lab04/prompt-03b-samples/02-pre-due.txt), [event creation](lab04/prompt-03b-samples/03-event-create.txt), [final chat](lab04/prompt-03b-samples/05-final-chat.txt), [timestamps](lab04/prompt-03b-samples/06-timestamps.txt), [RESULT](lab04/prompt-03b-samples/RESULT.json), [report](lab04/prompt-03b-samples/cluster-report.json).

## Engineering lessons

- **Task / Runner / Actor:** declarative execution specification, process supervisor, and isolated execution unit are different responsibilities. A task can run deterministic code rather than a second LLM.
- **Lifecycle:** Ready/Running is not completed. The runner can remain alive after a child exits; a separate result artifact communicates execution success or failure.
- **Credential injection:** the initial actor proof embedded a short-lived JWT in the Task; the revised task contains a placeholder, with actual authorization injected by the Gateway. HTTPS upstream failed with UnknownIssuer until the verified cluster CA was added to the existing egress bundle. [Security experiment](lab04/actor-security-contract.md), [TLS repair](lab04/tls-trust-actor-acceptance.md).
- **Scheduling:** separate request, due time, dispatch, observation and delivery. Use fresh evidence at execution time.
- **Tool discovery:** narrowing the GitHub MCP server's advertised tool set before discovery avoided the 64 KiB frame limit. Local routing filters alone act too late.

## Reproduction and limitations

Use the existing isolated Lab 04 environment and approved private connections; do not rerun the old bootstrap against Lab 03. See the [scheduled report runbook](lab04/prompt-03b-scheduled-report.md), [sample lifecycle report](lab04/ax-lifecycle-report.md) and [architecture decisions](lab04/architecture-decisions.md). Old P0 implementation history is retained in Git history.

The scope is a learning demonstration, not a production-ready scheduler:

- Exact operator command, one in-memory booking, host-side dispatcher, status-pull chat delivery. No generalized LLM planner, restart recovery, recurring jobs or proactive push demonstrated.
- Current scheduler reads RESULT and report but does not independently enforce the returned SHA-256, run identity or freshness. The committed experiment evidence supports the particular run; do not treat this as a production result-integrity guarantee.
- Dedicated namespace-only actor identity is not implemented. Existing Lab 04 read-only service account and short-lived shared owned Secret are used; the refresh helper still passes the token in local command argv. Task definition uses the placeholder, not the real JWT. No production credentials or employer data should be used.
- Gateway trust repair is lab-specific. EGO remains degraded; post-restart X-Ray regression proof and final cleanup/Codespace stop are not confirmed by the final supplied evidence.
- Latest scheduler tests are committed; a complete final race/vet/build transcript was not supplied. No independent runtime verification was performed.

No additional production-hardening task is required for this course demonstration. Potential upstream contributions are tracked separately; no upstream PR or merge is claimed.

## References

- [Instructor abox](https://github.com/den-vasyliev/abox/tree/feat/ax-studio)
- [AX v0.4.0-rc.2 concepts](https://github.com/google/ax/blob/v0.4.0-rc.2/docs/concepts.md)
- [AX runner contract](https://github.com/google/ax/blob/v0.4.0-rc.2/docs/runner.md)
- [AX Studio](https://github.com/agentexecutor/studio)
