# Lab 04 — Prompt 02 AX Studio & Sandbox lifecycle report

Date: 2026-12-10  
Codespace: `lab04-ax-vwv55pgqpp369rp` (resumed; not recreated)  
Branch: `lab04/ax`  
Base commit at start: `e4b70e9d69d209da43dc36415b09eb0526a68a00`  
Evidence commit: see git SHA after this file lands  
abox pin: `e5ee3968ec8513e5c064afd7fb1c461a049d31c3` · OCI `releases-ax-studio:1.0.8@sha256:00fa6b035bd9c1353447500e860d10b3471457772925e5c601f5feec820ea614`  
Context: `kind-abox`  
EGO: degraded (unchanged; OCI `ego:0.8.3` not found). Not declared as global health.  
Lab 03 / QA Agent / our Pod tenant `lab04-pod`: preserved. MAX: not implemented.

---

## 1. Preflight

### Nodes

| Name | Status | Roles | Version |
|---|---|---|---|
| abox-control-plane | Ready | control-plane | v1.37.0 |
| abox-worker | Ready | | v1.37.0 |
| abox-worker2 | Ready | | v1.37.0 |

### Relevant HelmReleases (Ready unless noted)

- `agentgateway` / `agentgateway-crds` True (1.8.1)
- `ate-system/substrate*` True (1.0.1)
- `xray/xray` True (`ghcr.io/triageagent-dev/xray:v2.12.0`)
- `kagent` True
- `alwayson/alwayson` True (instructor chart 0.1.1 — **not** our Pod)
- **`ego/ego` False** — chart pull `oci://ghcr.io/triageagent-dev/charts/ego:0.8.3` **not found**

### AX server

- Deployment `ax-system/ax-server` Ready 1/1  
- Image `ghcr.io/google/ax/ax-server@sha256:0f2e31a9c6e143df613dd7cb03460b8ea48169305268022f92a96503894aefbd`  
- CLI: `ax version v0.4.0-rc.2 (API v1alpha1)` (`PATH=$HOME/.ax/bin:$PATH`)

### Substrate / capacity (discovered kinds)

`kubectl api-resources` (relevant): `workerpools.ate.dev`, `sandboxconfigs.ate.dev`, `csidriverconfigs.ate.dev`, `sandboxtemplates.api.kagent.dev`. AX Tasks are served via AX API (`ax.io/v1alpha1`), not as a visible cluster CRD list entry in this install.

| WorkerPool | NS | Desired | Ready | SandboxConfig | Worker image |
|---|---|---|---|---|---|
| ax-pool | default | 2 | 2 | gvisor-default (Resolved) | `ghcr.io/agent-substrate/substrate/ateworker-gvisor:v1.0.0@sha256:f8987236…` |
| kagent-default | kagent | 1 | 1 | gvisor-default | kagent ateworker 1.0.1 |

ate-system controllers/api/atelets: Running after Codespace wake (restarts observed).

### Our Lab 04 Pod

- `lab04-alwayson/alwayson` 1/1, image `alwayson-lab04:e4b70e9…`

---

## 2. Prompt 01 evidence gaps (closed in this session)

Distinguish **direct** probes vs **through-agent** (`POST /api/chat` on private `127.0.0.1:8090`).

### Through-agent `k8s_events_list`

Chat called `k8s_events_list` with `namespace=lab04-alwayson`, `limit=5`. Model summarized five events (Scheduled/Pulled/Created/Started/Unhealthy on an alwayson pod). **PASS**.

### Route rejection — wrong GitHub owner/repo

Chat called `github_get_file_contents` with `owner=octocat` `repo=Hello-World`. Result text: `github owner "octocat" is not allowed`. **PASS**.

### Route rejection — wrong kube context

`k8s_namespaces_list` schema on this build **has no `context` parameter**. Call succeeded with allowlisted tool; context pinning is not exercisable via args on this tool. **GAP documented** (schema limitation), not a silent bypass of `--context=lab04-abox` on the process.

### Synthetic note write + exact readback (scoped tenant)

1. Created Warning Event `lab04-p02-synth-20261210T175428Z` with message marker  
   `p02-synth-marker-lab04-p02-synth-20261210T175428Z`.
2. Analyzer log (through our agent process):  
   `observed fact stored`  
   `map=mem.lab04-pod`  
   `qn=mem.lab04-pod//memory/20261210T175428.945Z-warning-alwayson-79bf6fc97c-fs22b.md::20261210T175428.945Z-warning-alwayson-79bf6fc97c-fs22b`  
   `evidence` UID `588df5e2-d7d6-427d-aa6c-b151824386a5`.
3. **Direct** X-Ray `recall` on tenant `lab04-pod` (in-Pod HTTPS to agentgateway, Bearer from `MCP_XRAY_TOKEN`, token trimmed of trailing newline): returned the same QN, attrs `type=event`, `workspace=lab04-abox`, and text containing the exact marker. **PASS**.

Chat does **not** expose `recall_memory` / `search_memory` in this Lab 04 allowlist surface; readback for provenance was therefore **direct MCP to X-Ray**, while the **write** was through the agent analyzer. Through-agent chat memory tools: unavailable (reported).

---

## 3. AX CLI & Studio

### CLI inventory (`ax --context kind-abox`)

```text
ax version v0.4.0-rc.2 (API v1alpha1)
tasks: alwayson (Crashed, instructor) + later lab04-sample-… (ours)
workspaces: (empty list in this install)
gateways: alwayson / default (instructor metadata; no secrets inspected)
models: (empty)
```

Instructor task `alwayson` left untouched (Crashed; separate image/tenant).

### Studio

- Started via instructor `make studio` in abox `e5ee3968` (not `ax install` / `ax local start`).
- Loopback `GET http://127.0.0.1:8080/healthz` → `{"status":"ok"}`.
- Read-only API: `GET /api/bootstrap` (sets `ax_studio_session`, `studioVersion=v0.4.0-rc.2`) then  
  `GET /api/tasks?context=kind-abox` → tasks JSON including instructor `alwayson` and our sample.
- No public Studio port; no UI security bypass. Healthz alone was **not** treated as UI inspection.

---

## 4. Sandbox lifecycle experiment

### Sample

- Template: `scripts/lab04/sample.yaml` (pinned runner  
  `gcr.io/ax-substrate/ate-images/ax-task-runner@sha256:3a0dea6ad8b55278685db58aca6e37dc4ba04056831d45bef3aaeafdca43cac6`).
- Applied unique name `lab04-sample-20261210-175817` (RFC 1123; uppercase timestamps rejected by AX).
- Commands: `ax --context kind-abox -a default …`

### Transitions observed

| Time (UTC) | Step | Result |
|---|---|---|
| 2026-12-10T17:58:17Z | `ax apply` | Created; `state=TASK_STATE_SUSPENDED`; `Ready=False reason=Suspended`; `WorkspaceReady=True`; `actor=lab04-sample-20261210-175817`; `actorUid=0d3ccf31-ff53-428e-921a-cee8cda78ffc` |
| 2026-12-10T17:58:17Z | `ax resume` | **FAIL** — atelet cannot pull runner image (see gate) |
| after | status | `state=TASK_STATE_CRASHED`; `Ready=False reason=SandboxCrashed` |

### Image pull gate (blocked)

Exact resume error (sanitized path only):

```text
DENIED: Unauthenticated request. Unauthenticated requests do not have permission
"artifactregistry.repositories.downloadArtifacts" on resource
"projects/ax-substrate/locations/us/repositories/gcr.io"
… EnsureImage("gcr.io/ax-substrate/ate-images/ax-task-runner@sha256:3a0dea6ad8b5527…")
```

No `ax-task-runner` image present on kind node `crictl images`. Workers themselves are Ready; capacity is not the blocker — **registry auth for the pinned GCR digest is**.

Per Prompt 02: did **not** redesign the sample image, invent alternate digests, or modify EGO. Suspend/resume SSH marker/hash **not executed** (requires Running/Ready sandbox).

### Studio agreement

`GET /api/tasks?context=kind-abox` listed `lab04-sample-20261210-175817` with `TASK_STATE_CRASHED` and actor name equal to the task name — matches `ax get task`.

### Helper update

`scripts/lab04/run.sh` `sample` path now:

- uses `-a default`;
- generates a unique RFC 1123 name (or `LAB04_SAMPLE_NAME`);
- **bounded polls** for Suspended / Ready+WorkspaceReady (5s interval, timeouts) instead of assuming readiness immediately after resume/suspend.

No scheduler / MAX changes.

### Owned sample disposition

Left `lab04-sample-20261210-175817` in **Crashed** state as evidence (not deleted). Instructor `alwayson` untouched.

---

## 5. Limitations

1. Full suspend→SSH probe→suspend→resume→hash persistence **blocked** on GCR pull denial for the pinned runner digest.
2. Chat surface cannot recall X-Ray notes; Prompt 01 note readback used direct tenant MCP.
3. `namespaces_list` has no context arg for negative route test.
4. `lab04-xray` Secret token bytes included a trailing newline (broke naive wget headers until trimmed); agent Go client still connected.
5. EGO remains unhealthy; ignored for global health claims.
6. Instructor AX task `alwayson` is also Crashed (pre-existing).

---

## 6. Commands worth repeating

```bash
export PATH=$HOME/.ax/bin:$PATH
kind export kubeconfig --name abox
ax --context kind-abox version
ax --context kind-abox -a default get tasks
# Studio (after make studio): curl -fsS http://127.0.0.1:8080/healthz
ax --context kind-abox -a default get task lab04-sample-20261210-175817 -o yaml
```
