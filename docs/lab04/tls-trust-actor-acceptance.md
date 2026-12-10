# Lab 04 Prompt 03A-D — TLS Trust & Scoped Actor Acceptance

Date: 2026-12-10  
Branch: `lab04/ax`  
Base: `04fa85e`  
Evidence HEAD: `57e0ea81a9c2a675d6c50bee6c140df1e441dd68`

## Scope (owner-approved)

1. Narrowly patch `ate-system/egress-ca-bundle` with the verified Kubernetes cluster CA from `kube-root-ca.crt`.
2. Restart `atenet-egress` only.
3. Do **not** disable TLS verification (`insecureSkipVerify` remains unused/unsupported).
4. Do **not** broaden RBAC or touch Lab03 / QA Agent / EGO.

## TLS trust repair

| Step | Detail |
|---|---|
| Verified CA | `kube-root-ca.crt` subject `CN = kubernetes` |
| Fingerprint | `sha256=35:1C:E6:5C:18:B2:6E:EF:CF:58:A4:14:22:6F:E4:EF:A1:0A:F0:FD:9E:23:AC:24:54:42:15:74:7A:4F:05:3C` |
| Bundle before → after | 147 → 148 certificates |
| Marker in PEM | `# BEGIN lab04-kubernetes-ca sha256=35:1C:…` |
| Backup | `/tmp/lab04-egress-ca-backup/egress-ca-bundle-20261210T211241Z.yaml` (Codespace) |
| Restart | `deploy/atenet-egress` rolled out successfully |

### Rollback

```bash
bash scripts/lab04/rollback-egress-ca-bundle.sh \
  /tmp/lab04-egress-ca-backup/egress-ca-bundle-20261210T211241Z.yaml
```

Helpers: `scripts/lab04/patch-egress-ca-bundle.sh`, `restart-atenet-egress.sh`, `rollback-egress-ca-bundle.sh`.

## Scoped identity & credential isolation

| Check | Result |
|---|---|
| Task | `lab04-actor-20261210-211311` |
| Actor UID | `5ebebbf9-9027-48e0-8d4a-fdcc1bdfbd49` |
| `KUBE_TOKEN` | `replaced-by-egress` |
| JWT in Task | **false** |
| `KUBE_CA_DATA` in Task | **absent** |
| Secret | `ax-system/lab04-actor-kube` (`ax.io/credential=true`) |
| Gateway | `ate-secret://k8s.io/default/ax-system/lab04-actor-kube/token` |
| Report `credential_mode` | `gateway-ate-secret` |

## Bounded MCP + result contract

- Frame budget `LAB04_MCP_MAX_FRAME=65536`, tool text `LAB04_MCP_MAX_TOOL_CHARS=48000`.
- `/workspace/RESULT.json` `status=ok`, schema `lab04-actor-result/v1`.
- `/workspace/cluster-report.json` sha256 `93092b129aedff77ad3e7953b1d4bd2b26314256626f84cb06dcb112f1d9c26f`.
- RESULT sha256 `a1dd0f8652f8507c5af02d34c1e140a3a063db81da4ceeee1a55ee22c94d43ee`.

## Live Actor proof (Gateway injection)

Egress access log for this actor shows Kubernetes API calls with **http.status=200** (no `UnknownIssuer`):

- `GET /api/v1/namespaces` → 200  
- `GET /api/v1/namespaces/lab04-alwayson/pods` → 200  
- `GET /api/v1/namespaces/lab04-alwayson/events` → 200  

Observation summary:

| Field | Value |
|---|---|
| `observed_at` | `2026-12-10T21:13:24.293799Z` |
| Namespaces | 16 |
| Pods | 1 Running (`alwayson-79bf6fc97c-fs22b`) |
| Events parsed | 6 (includes fresh marker `lab04-03a-fresh-20261210-211311`) |

## Limitations

- Flux may later reconcile `egress-ca-bundle` back to the chart default; re-apply patch after reconcile if needed, or pin via an approved chart overlay (not done here).
- Event YAML from MCP may be a bounded/filtered subset; marker presence is the freshness signal used here.
- Scheduling / booking still not implemented.

## Samples

- `docs/lab04/actor-result.sample.json`
- `docs/lab04/actor-cluster-report.03ad.sample.json`
