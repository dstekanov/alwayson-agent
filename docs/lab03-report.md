# Course Lab 03 — Remote X-Ray memory

**Date:** December 8, 2026  
**Status:** Required assignment tasks completed; ready for submission.  
**Implementation:** [alwayson-agent](https://github.com/dstekanov/alwayson-agent/tree/lab03/codespaces)  
**Infrastructure reference:** [abox / kagent-1.0](https://github.com/den-vasyliev/abox/tree/b29cb3beda905af1594107a5eadd5c197cf3ea29)  
**X-Ray:** v2.12.0, deployed image digest `sha256:4ce7cc0e2d2da18d1edbbe3fe6ae7eb7f843470e768754d9364fb1c5de4e7370`

## Assignment results

| Task | Evidence |
|---|---|
| Deploy abox to GitHub Codespaces or own infrastructure | Three KinD nodes Ready; 10/10 HelmReleases Ready; Flux release Kustomizations Ready; MemoryCell CRD Established; X-Ray HTTP 200; unauthenticated MCP HTTP 401. |
| Configure multi-tenancy authentication with two MCP calls | `tenant_create` for `lab03-course`; `agent_create` for non-admin `lab03-alwayson`; scoped token and tenant tools discovery successful. |
| Connect the agent to remote memory | Two flags set; chat/reflection prompt seeding succeeded after first note initialized the empty map. |
| Try remember, analyze and forget | All three observed in the synthetic shop scenario below. |
| Share experience with another memory tool if applicable | Optional; not a mandatory comparison experiment. |

## Architecture

```mermaid
flowchart LR
    K["Local shop / Kubernetes events"] --> A["Always-on Agent on Mac"]
    A --> T["SSH loopback tunnel :18151"]
    T --> P["Codespace kubectl port-forward :18150"]
    P --> X["X-Ray v2.12.0 / tenant MCP"]
    X --> M["mem.lab03-course"]
    X --> C["catalog mental_map"]
    M --> S["MemoryCell-backed notes"]
```

The cluster uses the instructor's OCI release bundle 1.0.1, digest `sha256:a9a8f9de27f03243115eaa09dc03ab1a7d1c37b2e0243aa23db5a3fd5c12cea4`. EGO chart 0.8.3 was unavailable; a scoped ResourceSet overlay changed it to 0.10.3. The live cluster then reached full readiness. The bootstrap correction is in [the runbook](lab03-codespaces.md); a fresh deployment of the integrated correction has not been tested. An [upstream contribution branch](https://github.com/dstekanov/abox/tree/fix/ego-chart-0.10.3) was prepared; PR creation/submission is not confirmed.

The Mac loopback SSH tunnel was verified by a listening SSH process and HTTP 200; the earlier GitHub CLI forwarding exited without a listener. No public port was needed.

## Remote memory configuration

```bash
--mcp-server=xray=http://127.0.0.1:18151/mcp/t/lab03-course
--xray-memory-map=mem.lab03-course
```

The scoped bearer token is supplied through `MCP_XRAY_TOKEN`. Credentials are not included in this report. The local agent still watches the local synthetic shop cluster.

## Experiment

1. **Remember.** The empty tenant advertised its intended memory map before the first note registered the map. Prompt lookup returned `no maps registered`; one remember and a restart enabled both prompt seeds. A missing remote service catalog also prevented issue creation. A compatible catalog snapshot loaded through a `mental_map` cell enabled service lookup. A synthetic missing frontend image (`example.invalid/shop-frontend:missing`) produced a Failed event, opened iss-1, and stored facts and issue notes in `mem.lab03-course`. Decision1 raised severity to critical in 696 ms.
2. **Analyze.** A reflection pass using `gemini-3-flash-preview` read one issue, three events, one service, and zero prior reflection memories. It produced an accepted summary of the image pull failure. Its proposed memory writes were omitted (`memory_written=0`); successful analysis does not imply a new System 2 memory.
3. **Forget.** A disposable `lab03 probe` note was removed using MCP `forget`. The node existed before the call; afterward `get_graph_node` returned `node not found`. Prompt and issue notes remained.

These are operator-reported live observations, not independently rerun in the report author's environment. Synthetic workload restoration has not yet been confirmed in the supplied evidence.

## Reflection write-gate follow-up

A subsequent experiment (operator report, December 8) added diagnostic reason codes to the agent's knowledge decision and reflection trajectory. Unit tests reportedly passed. After restarting the agent, a live reflection proposed three memory operations; all three returned `write omitted: bad_evidence`. This identifies evidence validation as the rejecting gate, rather than a remote X-Ray storage failure. The evidence validator remains fail-closed. Evidence-ineligible events appearing in the tool projection and references not returned within the issue result page are candidate explanations, not confirmed causes. The rejected identifiers and exact projection have not been independently inspected. A prompt/projection alignment fix and successful System 2 memory write are not yet demonstrated. This diagnostic follow-up is not an additional assignment acceptance requirement.

## Controlled citation experiment: cite-exp-1

The diagnostic run at [1ade4f3](https://github.com/dstekanov/alwayson-agent/commit/1ade4f381bf83dedaefb225f6e983687a9d401f8) confirmed that the model submitted short `iss-N` references instead of the process-qualified issue references already present in the pass allow-list. Event eligibility and issue pagination were not the cause for these rejected IDs.

The follow-up [d631b5b](https://github.com/dstekanov/alwayson-agent/commit/d631b5b40db953b66eae4676372e1cbf6159d9b2) changed only the reflection prompt and documented the experiment. The previous prompt was preserved. New prompt `cite-exp-1` was stored and read back; the superseded note was removed. Restart loaded the new version and seed did not overwrite it. The operator reported a live reflection with `memory_written=3`, `memory_skipped=0`, `memory_failed=0`; all three active notes were read back on `mem.lab03-course` with process-qualified evidence. Evidence validation, projection, eligibility and pagination remained unchanged.

| Note key | Kind | Evidence |
|---|---|---|
| shop-backend-image-pull-fail | fact | qualified iss-2 |
| invalid-registry-pattern | pattern | qualified iss-6, iss-1 |
| shop-frontend-readiness-fail | fact | qualified iss-4 |

This is one successful comparable pass, not a randomized or identical-input benchmark. Tool trajectory included a `recall_memory` error, and no independent semantic verification of the two fact claims or subsequent use of these new notes was demonstrated. Correct citation and successful storage do not by themselves prove factual correctness or durable learning across future incidents. No QA Agent changes. No further experiment is required to submit Lab 03.

## Lessons

- A tenant grant and a registered graph are distinct. First-write initialization can block a prompt loader that correctly refuses writes after a failed lookup. See [Always-on prompt loader](../internal/prompt/prompt.go).
- A built catalog and writable notes are distinct assets. A fresh server does not automatically contain the local catalog.
- Embedding compatibility is more than dimension count. X-Ray v2.12.0 [checkFingerprint](https://github.com/triageagent-dev/x-ray/blob/v2.12.0/internal/codegraph/engine/registry.go#L124-L143) rejects a mismatch in dimensions, maximum input characters or maximum input tokens; model-label difference only warns. The accepted catalog used model label nomic and MaxInputTokens=0; the exact original rejected header was not supplied.
- Remember, analysis and durable learning must be reported separately. The initial reflection wrote no notes; the subsequent cite-exp-1 pass wrote and read back three. Reuse in a later incident and semantic correctness remain separate questions.
- Further X-Ray typed-memory, retrieval and populated-store portability research is a separate learning stream, not an extra Lab 03 acceptance gate.

## References

- [Deployment runbook](lab03-codespaces.md)
- [Multi-tenancy provisioning script](../scripts/lab03/create_remote_memory.py)
- [X-Ray graph documentation](https://github.com/triageagent-dev/x-ray/blob/v2.12.0/docs/graph.md)
- [ADR-071 — One store, two backends](https://github.com/triageagent-dev/x-ray/blob/v2.12.0/docs/adr/071-one-store-two-backends.md)
