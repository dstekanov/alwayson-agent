# Lab 04 — Architecture: local Lab 02 vs in-cluster Pod

How to watch the live experiment, what talks to what, and how this differs from the earlier local host run.

Pinned image commit at last acceptance: `e4b70e9` · tenant/agent `lab04-pod` · memory `mem.lab04-pod` · catalog `lab04-catalog`.

## How to open the agent (no public URL)

The Pod binds UI/MCP only to `127.0.0.1:8090`. There is no Service/Ingress.

```bash
# 1) Codespace lab04-ax must be Available
gh codespace list

# 2) Inside the Codespace (or: gh codespace ssh -c lab04-ax-…)
export KUBECONFIG="$HOME/.kube/config"
kind export kubeconfig --name abox   # after Codespace stop/start
kubectl -n lab04-alwayson get pod -o wide
kubectl -n lab04-alwayson port-forward deploy/alwayson 8090:8090
```

Then:

| Surface | URL |
|---|---|
| Private UI | http://127.0.0.1:8090/ |
| Agent MCP | http://127.0.0.1:8090/mcp (Host/Origin must stay loopback) |
| Chat API | `POST http://127.0.0.1:8090/api/chat` |

From your laptop, forward the Codespace port (`gh codespace ports` / VS Code Ports) so the same loopback URLs work locally.

### Quick checklist while watching

1. UI loads; chat panel present.
2. `get_version` → `version=lab04`, commit matches the kind-loaded image.
3. Chat: “list namespaces” → tool `k8s_namespaces_list` (through agent, not a direct MCP probe).
4. Chat: “read google/ax README” → tool `github_get_file_contents`.
5. Logs: `kubectl -n lab04-alwayson logs -f deploy/alwayson` — look for `mcp server connected`, `observed fact stored`, `reflection pass done`.
6. EGO stays degraded (`ego:0.8.3` OCI not found); do not “fix” it in this lab.

Stop the Codespace when done to save quota; cluster disks remain.

---

## Topology — Lab 04 Pod (now)

```mermaid
flowchart TB
  subgraph Operator["Operator / Codespace"]
    PF["kubectl port-forward<br/>8090 → Pod:8090"]
    Browser["Browser / curl<br/>127.0.0.1:8090"]
  end

  subgraph Pod["Pod lab04-alwayson/alwayson<br/>uid 65532 · RO rootfs"]
    Agent["alwayson binary<br/>UI + MCP listen 127.0.0.1:8090"]
    Route["mcp/route<br/>allowlisted tools only"]
    Client["mcp/client"]
    Analyzer["analyzer → remember"]
    K8sChild["stdio child<br/>kubernetes-mcp-server<br/>--config k8s-mcp.toml · port=\"\""]
    GHChild["stdio child<br/>github-mcp-server<br/>stdio --read-only --tools=…"]
  end

  subgraph Cluster["kind-abox"]
    API["kube-apiserver"]
    SA["ServiceAccount lab04-alwayson<br/>read pods/ns/nodes/events"]
    GW["agentgateway-external:443"]
    XRay["X-Ray HTTPS<br/>/mcp/t/lab04-pod"]
    Mem["mem.lab04-pod"]
    Cat["lab04-catalog"]
  end

  Browser --> PF --> Agent
  Agent --> Route --> Client
  Client -->|stdio| K8sChild
  Client -->|stdio| GHChild
  Client -->|HTTPS + trusted CA| GW --> XRay
  K8sChild -->|KUBECONFIG tokenFile| API
  Agent -->|--kubeconfig lab04-abox| API
  SA --> API
  Analyzer --> Client
  XRay --> Mem
  XRay --> Cat
```

Data flow for a chat tool call:

```mermaid
sequenceDiagram
  participant U as UI /api/chat
  participant A as alwayson
  participant R as mcp/route
  participant C as mcp/client
  participant K as k8s/github child or X-Ray
  U->>A: user message
  A->>R: model picks server_tool
  R->>R: allowlist + context/owner pins
  R->>C: CallTool
  C->>K: MCP tools/call
  K-->>C: result (untrusted, bounded)
  C-->>R: project
  R-->>A: tool event
  A-->>U: SSE tool + text + done
```

---

## Topology — local Lab 02 / demo (before)

Host process, separate MCP HTTP servers on loopback, local X-Ray snapshot server, learning kind cluster.

```mermaid
flowchart TB
  subgraph Host["Laptop / local host"]
    Browser2["Browser<br/>127.0.0.1:18114"]
    Agent2["./bin/alwayson<br/>--mcp-listen 127.0.0.1:18114"]
    Route2["mcp/route"]
    Client2["mcp/client<br/>HTTP only to loopback"]
    K8sHTTP["kubernetes-mcp-server<br/>127.0.0.1:18097/mcp"]
    GHHTTP["github-mcp-server http<br/>127.0.0.1:18096/mcp"]
    XRayLocal["xray serve-snapshots<br/>127.0.0.1:18087/mcp"]
  end

  subgraph Learn["kind-alwayson-learn"]
    Shop["namespace shop<br/>demo workloads"]
    AdminKC["kubeconfig often cluster-admin<br/>Secret denied only in MCP TOML"]
  end

  Browser2 --> Agent2 --> Route2 --> Client2
  Client2 -->|http://127.0.0.1| K8sHTTP
  Client2 -->|http://127.0.0.1| GHHTTP
  Client2 -->|http://127.0.0.1| XRayLocal
  K8sHTTP --> AdminKC --> Shop
  Agent2 -->|--context kind-alwayson-learn| Shop
```

---

## Side-by-side comparison

| Dimension | Local (Lab 02 / demo) | Lab 04 Pod (Prompt 01) |
|---|---|---|
| Where the binary runs | Host `./bin/alwayson` | Container image `alwayson-lab04:<commit>` in `kind-abox` |
| Cluster | `kind-alwayson-learn` | Instructor abox `kind-abox` + Flux OCI `releases-ax-studio:1.0.8` |
| UI / agent MCP | `127.0.0.1:18114` on the host | `127.0.0.1:8090` **inside** the Pod; reach via port-forward |
| Public exposure | None (loopback) | None (no Service/Ingress) |
| K8s MCP transport | **HTTP** loopback `:18097` | **stdio** child; TOML `port=""` keeps stdio |
| GitHub MCP transport | **HTTP** loopback `:18096`, broad `--toolsets` | **stdio** child; narrow `--tools=` (3 tools) so `tools/list` ≪ 64 KiB |
| X-Ray | Local plaintext HTTP `127.0.0.1:18087` | In-cluster **HTTPS** via agentgateway + egress CA; tenant `lab04-pod` |
| Identity to kube-apiserver | Host kubeconfig (often admin); MCP TOML denies Secret | Dedicated SA + ConfigMap kubeconfig `tokenFile`; RBAC denies secrets/exec/write |
| Secrets | Env on host (`GEMINI_API_KEY`, …) | Namespace Secrets `lab04-xray` / `lab04-gemini` / `lab04-github`; stdio children get **replaced** env (no Gemini/X-Ray inheritance) |
| Catalog / memory | Local catalog file / maps under `.xray-learn` | Remote maps `lab04-catalog` + `mem.lab04-pod` |
| GitHub scope examples | `agent-substrate`, `triageagent-dev` (broader tool list) | Exact owners `google/ax`, `triageagent-dev/alwayson` |
| Opt-in stdio | Client refused arbitrary commands | `--lab04-pod-mcp` + exact argv allowlist only |
| What “through agent” means | Chat → route → HTTP MCP on host | Chat → route → stdio/HTTPS MCP **from inside** the Pod |

### What stayed the same

- Same Go agent: watch Warning events → analyzer → optional Decisions → reflection/chat.
- Same security idea: loopback listener, Host/Origin guard, `--mcp-allow-tools`, GitHub owner pin, no `update_code_graph` from the agent path.
- Same official MCP versions: kubernetes `v0.1.3`, GitHub `v2.3.0`.

### What actually changed for Lab 04

1. **Process boundary** — agent is no longer a privileged host process next to Docker; it is a non-root Pod with RO filesystem.
2. **MCP wiring** — upstream K8s/GitHub moved from sibling HTTP servers to **in-image stdio** children; X-Ray moved from local HTTP to **gateway HTTPS**.
3. **Trust** — kube identity is SA-scoped; X-Ray uses a non-admin tenant token and trusted CA mount (`SSL_CERT_FILE`).
4. **Frame budget** — GitHub must advertise only three tools; raising the 64 KiB client frame limit was rejected.

---

## Useful kubectl while the experiment runs

```bash
# Sessions
kubectl -n lab04-alwayson logs deploy/alwayson | grep -E 'mcp server (connected|unavailable)'

# Observed → memory
kubectl -n lab04-alwayson logs deploy/alwayson | grep 'observed fact stored'

# Image identity
kubectl -n lab04-alwayson get pod -o jsonpath='{.items[0].spec.containers[0].image}{"\n"}{.items[0].status.containerStatuses[0].imageID}{"\n"}'

# EGO (expected unhealthy until a later prompt)
kubectl get helmrelease -n ego ego -o wide 2>/dev/null
kubectl -n flux-system get kustomization releases
```

Do not rotate X-Ray via `make alwayson-xray`. Do not touch Lab 03 Codespace/cluster.
