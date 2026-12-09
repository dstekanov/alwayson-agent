# Lab 04 — Runtime alignment, 2026-12-09

Status: revised design; P0 prototype retained; P1 implementation and live acceptance pending. Lab 03 is submitted and must remain untouched. This decision record is our own architecture analysis, not redistribution of course material.

## ADR-L04-01: actual in-cluster deployment
Host process and loopback forwarding are a diagnostic baseline only. Build our commit as an image, pin digest, and deploy our image inside abox with dedicated scoped identity. Inspect instructor Pod and ATE manifests; compare running the same artifact as an AX Task/ATE actor. The written assignment does not explicitly require both forms; the lecture demonstrates both, so actual in-cluster deployment is our priority, and the actor form is the learning comparison. Do not claim instructor image proves our deployment. Preserve current MCP security boundary until a supported in-cluster transport, endpoint allowlist, and certificate trust are verified.

## ADR-L04-02: separate booking, execution, delivery
P0 currently intercepts an exact operator command, waits in RAM, collects pod phases on the host at due time, and sends precomputed data to a fixed AX shell task. This is useful but not the final agent delegation experiment.
P1 target: verified user request -> constrained typed intent -> validated/authorized durable booking -> due-time reconciler -> named AX Task -> actual actor reads live K8s MCP using scoped identity -> persisted result -> originating chat/inbox.
Booking fields: task ID, workspace/requester/destination, type/goal, due time, execution policy, state, actor ID, attempt, timestamps, result reference. Use a transactional scheduler store (e.g. SQLite with persistent volume, subject to deployment review); X-Ray is semantic memory, not assumed to be a transactional queue. Use deterministic allowlists and idempotent task names, no arbitrary shell or credential choice by LLM. Record due_at, started_at, observed_at, finished_at, delivered_at. Do not collect immediately and delay delivery. Report lateness explicitly. One bounded report workflow suffices; no universal planner, Matrix, voice or production platform rewrite.

## ADR-L04-03: security
Explicit intent for scheduling scoped read-only work; separate explicit confirmation for mutating infrastructure operations. Dedicated non-admin X-Ray token, read-only K8s MCP denying Secret resources, scoped GitHub permissions, TLS verification, controlled egress and gateway-side credential injection where supported. No admin/long-lived provider keys in actor manifests or environment. Inspect actual version support; do not assume workload federation or cert behavior. Test help output, logs and images for secret leakage with synthetic canaries; do not expose actual credentials. Keep UI private.

## ADR-L04-04: acceptance
Mandatory: cluster readiness; own image identity; X-Ray/K8s/GitHub calls THROUGH our agent; auth negative cases; AX Studio/CLI and actual controllers/worker/actor state; sample write/suspend/resume readback; cleanup only own tasks.
MAX: five-minute real booking, change a synthetic workload during wait, verify the actor observes the new state near due time, return report to originating chat/inbox, record redacted task trajectory. Close browser and restart scheduler during wait; assert one logical result after retries. Test duplicates, missed due time, startup failure, cancellation and denied access. If restart recovery is not implemented, mark it partial. Pod phase is not readiness. Do not mark submitted as completed. No load benchmark or managed cloud spend required. Do not modify QA Agent in this lab.
Runtime performance goals are not measured results. Keep optional benchmarking and workload identity investigation separate.
