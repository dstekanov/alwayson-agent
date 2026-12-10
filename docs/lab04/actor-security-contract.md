# Lab 04 Prompt 03A-C — Security & Result Contract

Date: 2026-12-10  
Branch: `lab04/ax`  
Base: `9d31674`  
Implementation HEAD: `f3a75df654dab19fe58b348b4c3c6a396c638d01`

## Findings addressed

| ID | Intent | Outcome |
|---|---|---|
| F-L04-06 | Remove owned credential-bearing experimental Tasks | **PASS** — deleted `lab04-actor-20261210-202747` (had `KUBE_TOKEN` JWT in Task YAML). Instructor `alwayson` and sample Tasks left alone. |
| F-L04-07 | Scoped identity + gateway credential injection; no creds in Task defs; bounded MCP; result contract; re-proof | **PARTIAL** — architecture + contract implemented; live K8s MCP through HTTPS injection **blocked** (exact error below). Did **not** silently fall back to JWT-in-Task / tlsPassthrough+token. |

## Corrected architecture (implemented)

1. **Secret** `ax-system/lab04-actor-kube` labeled `ax.io/credential=true` (matches Substrate namespace-policy for atespace `default`).
2. **Refresh** via `scripts/lab04/refresh-actor-kube-secret.sh` — mints `lab04-alwayson` SA token into that Secret only; never prints it; never copies it into Task YAML.
3. **Gateway** HTTPS egress to `kubernetes.default.svc.cluster.local` with  
   `replaceHeaders.Authorization` ← `ate-secret://k8s.io/default/ax-system/lab04-actor-kube/token`.
4. **Task env** `KUBE_TOKEN=replaced-by-egress` only — **no** `KUBE_CA_DATA`, **no** JWT. Actor builds kubeconfig CA from `SSL_CERT_FILE` (egress MITM trust bundle).
5. **Bounded MCP**: `LAB04_MCP_MAX_FRAME=65536`, `LAB04_MCP_MAX_TOOL_CHARS=48000`.
6. **Result contract**: `/workspace/RESULT.json` (`lab04-actor-result/v1`) with `status=ok|error`, optional `report_sha256`, and `/workspace/cluster-report.json` on success.

### Live Task security asserts (`lab04-actor-20261210-210129`)

| Check | Result |
|---|---|
| `KUBE_TOKEN` env | `replaced-by-egress` |
| JWT as `KUBE_TOKEN` value | false |
| `KUBE_CA_DATA` field | absent |
| Gateway `credentialUri` | `ate-secret://k8s.io/default/ax-system/lab04-actor-kube/token` |

## Exact blocker — K8s HTTPS credential injection

Gateway injection requires **HTTPS MITM** (so headers can be rewritten). On this abox Substrate install, `atenet-egress` re-connects upstream with:

`backendTLS.root: /etc/ssl/certs/ca-certificates.crt` (public CAs only).

The Kubernetes API presents a **cluster-private** certificate. Egress log (actor `lab04-actor-20261210-210129`):

```text
endpoint=kubernetes.default.svc.cluster.local:443
http.path=/api?timeout=10s
http.status=503
error="upstream call failed: Connect: invalid peer certificate: UnknownIssuer"
reason=UpstreamFailure
substrate.connect.authority="10.96.0.1:443"
```

Actor-side curl to the same host with `Authorization: Bearer replaced-by-egress` and the egress trust bundle returns `HTTP 503` / `upstream connection failed`.

### Why tlsPassthrough cannot “fix” this without reverting security

- `tlsPassthrough` (instructor `alwayson` Gateway) tunnels TLS end-to-end → **cannot** `replaceHeaders` / inject `ate-secret`.
- Putting the real SA JWT back into Task env restores the F-L04-07 violation.
- AX Gateway rejects `insecureSkipVerify` (`unknown field "insecureSkipVerify"`).
- Teaching egress to trust the cluster CA requires changing Substrate/`atenet-egress` config (control plane) — out of scope for this prompt.

## Result contract evidence (error path)

`/workspace/RESULT.json` from the corrected Task:

```json
{
  "schema": "lab04-actor-result/v1",
  "status": "error",
  "report_path": "/workspace/cluster-report.json",
  "error": "MCP tool namespaces_list returned isError: failed to list namespaces: the server is currently unable to handle the request"
}
```

This proves the contract fires on failure without a host-precomputed report and without credentials in the Task definition.

## Artifacts

- `deploy/lab04/actor-kube-secret.yaml`
- `scripts/lab04/refresh-actor-kube-secret.sh`
- `scripts/lab04/actor-report-task.yaml.tmpl` (placeholder + ate-secret)
- `scripts/lab04/apply-actor-report.sh` (refuses non-placeholder `KUBE_TOKEN`)
- `scripts/lab04/actor_report.py` (bounds + `RESULT.json`)

## Limitations / next owner decisions

1. Accept K8s access via **tlsPassthrough + non-Task secret delivery** if Substrate gains actor-mounted secrets — not available as Task `files` (`unknown field "files"`).
2. Or extend Substrate egress trust to include the cluster CA so HTTPS MITM injection to `kubernetes.default.svc` works — control-plane change.
3. Scheduling / booking still not implemented (as required).
