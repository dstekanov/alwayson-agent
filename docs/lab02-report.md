# Course Lab 02

Learning implementation of the always-on agent, plus a read-only Kubernetes and GitHub MCP investigation. This report is original. It does not include course slides.

## Status on 2026-12-06

[2c14124](https://github.com/dstekanov/alwayson-agent/commit/2c141246d32b) contains the read-only Kubernetes and GitHub MCP work. The shop demo is `deploy/shop/`, [demo-runbook.md](demo-runbook.md), and [learning-session-shop-demo.md](learning-session-shop-demo.md).

`kind-alwayson-learn` answers `/readyz` with `ok`. Namespace `shop` is running `shop-frontend-0`, `shop-backend-0`, and `shop-postgres-0`. The demo agent is `http://127.0.0.1:18114/`. Its X-Ray is `http://127.0.0.1:18087/mcp`, a second `serve-snapshots` process. The original maps in `.xray-learn/maps/` were not modified. Commands and the image-pull result are in [demo-runbook.md](demo-runbook.md).

The cluster still has no `atecontroller` workload. The public `v1.0.1` image comparison below is unchanged. No other cluster was queried.

## Prompt 19 on 2026-12-07

The seven audit gaps are implemented on local commit `3a29805c19f44527dbacbd1dc15d667464a3bd2f` plus uncommitted edits. The result table and the command log are in [build-log.md](build-log.md) under Prompt 19. The search-limit reproduction is in [xray-search-limits.md](xray-search-limits.md).

| Gap | Result |
|---|---|
| Learning loop | Real X-Ray write, restart, and policy read. No live model call: `GEMINI_API_KEY` was unset. |
| Remote MCP | Local TLS fixture and local tenant tokens. No abox deployment. |
| Memory lifecycle | Add, replace, expire, reject, and restart on the disposable map. |
| Service resolver | Deployment pod `web-86658cd85d-ljlvx` resolved to `web`. StatefulSet pod `web-0-0` resolved to `web-0`. |
| Retrieval limits | `selected=105` with 20 and 100 returned. A 90000-byte node exceeded 65536 bytes. Paging is not implemented upstream. |
| Predictions | Three `Failed` events became an active record with likelihood `unknown`. One event stayed insufficient. |
| Dynamic rules | Default off. One scoped rule suppressed one warning and, after expiry, the next warning opened an issue. |

`GET /api/health` on the disposable agent returned `status=unavailable` and `no reflection pass has been attempted`. That is the expected result with `--reflection=false`.

`--reflection-call-timeout` now defaults to 3 minutes. The whole-pass timeout stays 5 minutes. The public GitHub tag `agent-substrate/substrate` `v1.0.1` is still published at `2026-11-20T02:04:40Z`. No instructor workload was queried, so the running digest stays unknown.

## Prompt 19B on 2026-12-07

The live learning gate is BLOCKED. A fresh map on `127.0.0.1:18138` loaded the reflection prompt. The agent on `127.0.0.1:18140` used `gemini-3.8-flash` with a 5-minute call timeout and a 12-minute pass timeout. `gemini-decision-1` applied verdict `critical` from starting severity `warning`: 268 input tokens, latency 263 ms. Both reflection calls then returned HTTP 503 `This model is currently experiencing high demand` in under 2 seconds. The 5-minute deadline was not reached. Memory written 0. Incident B was not created. An earlier attempt on a 3-minute call had returned HTTP 504 at 178 s. The negative policy cases remain the deterministic tests named in [build-log.md](build-log.md). Lab 03 Stage 1 planning is not blocked by this gate.

## References

- This repo, published HEAD: [2c14124](https://github.com/dstekanov/alwayson-agent/commit/2c141246d32b) on `origin/main`.
- Reference implementation: [triageagent-dev/alwayson 62aaf8a](https://github.com/triageagent-dev/alwayson/commit/62aaf8a03bf51bdeebd91e55744934779d35d4ca).
- Kubernetes MCP server v0.1.3: [containers/kubernetes-mcp-server](https://github.com/containers/kubernetes-mcp-server/releases/tag/v0.1.3).
- GitHub MCP server 2.3.0, commit `c6b62954c062b3ad779f4e208716e09cb4a723e0`: [github/github-mcp-server](https://github.com/github/github-mcp-server/releases/tag/v2.3.0).
- Public source used for the image question: [agent-substrate/substrate v1.0.1](https://github.com/agent-substrate/substrate/releases/tag/v1.0.1) and `docs/dev/releasing.md` at that tree.

## What was built

One Go process. It watches Kubernetes warning events, opens an in-memory issue, calls `gemini-decision-1`, and runs reflection with `--reflection-model=gemini-3-flash-preview`. The UI and the process MCP server stay on loopback.

External tools use the existing MCP client. The client still refuses non-loopback URLs and refuses stdio commands other than the approved helper. The official servers are separate processes bound to `127.0.0.1`. Chat receives a tool only when all of these hold:

- `--mcp-allow-tools` names it
- the server marks it read-only
- the name is not a write
- a GitHub call names an owner from `--mcp-github-owner`
- a Kubernetes call does not select a different context

`remember`, `forget`, and `update_code_graph` are not offered to chat.

## Commands that ran

The Kubernetes server was v0.1.3 with `read_only = true`, toolset `core`, `bind_address = "127.0.0.1"`, port `18097`, and a kubeconfig that contains only context `kind-alwayson-learn`. Secret objects are denied in that config. The GitHub server was 2.3.0:

```text
github-mcp-server http --read-only --listen-host 127.0.0.1 --port 18096 --toolsets repos,git
```

Its token was `GITHUB_PERSONAL_ACCESS_TOKEN` in that process's environment. alwayson then used:

```text
--context kind-alwayson-learn
--namespace alwayson-learn
--mcp-listen 127.0.0.1:18113
--mcp-server=xray=http://127.0.0.1:18086/mcp
--mcp-server=k8s=http://127.0.0.1:18097/mcp
--mcp-server=github=http://127.0.0.1:18096/mcp
--mcp-allow-tools=k8s=pods_list_in_namespace,namespaces_list,resources_list,events_list
--mcp-allow-tools=github=get_latest_release,list_releases,get_file_contents,get_release_by_tag,search_code
--mcp-github-owner=agent-substrate
--mcp-github-owner=triageagent-dev
--catalog-file testdata/xray/catalog.json
--gemini
--reflection
--reflection-model=gemini-3-flash-preview
```

kubectl's current context stayed `docker-desktop`.

## Checks

| Command | Result |
|---|---|
| `make build` | `bin/alwayson` |
| `go test -count=1 ./...` | exit 0 |
| `go vet ./...` | exit 0 |
| `go test -race -count=1` on route, client, chat, config, and `cmd/alwayson` | exit 0 |
| `node --test` on markdown, graph, and health | 11 passed |

## Live path

One Warning, `p16-web0`, reason `LearnRestart`, regarding Pod `web-0`, series count 4, was created in namespace `alwayson-learn` and deleted afterward.

- The informer logged the event.
- Issue `iss-1` opened at starting severity `warning`, blast radius `0.4`. The fact note was not stored.
- `gemini-decision-1` returned verdict `info` in 301 ms, 245 input tokens, 0 output tokens. The issue severity became `info`.
- Reflection with `gemini-3-flash-preview` and stored prompt `p07-1` submitted. Status `degraded`. Six provider requests, nine tool calls, 14014 input tokens, 1071 output tokens. `memory_written=0`. `search_memory` and `recall_memory` were tool errors. The UI banner was `1 info open · degraded`. `GET /` returned 200 with `Content-Security-Policy: default-src 'self'`.

## MCP calls

Both external servers connected. Kubernetes listed 14 read-only tools on protocol `2025-11-25`. GitHub listed 14 read-only tools on protocol `2026-07-28`.

`pods_list_in_namespace` for `alwayson-learn` returned an empty list. `nodes_top` returned `metrics API is not available`. The cluster node, read with kubectl, is `alwayson-learn-control-plane`. No pod image in the cluster is `atecontroller`. At the time of that call the images present were the kind node images (`registry.k8s.io` and `docker.io/kindest`). The later shop demo added `nginx:1.27-alpine` and `postgres:16-alpine` in namespace `shop`. Namespace `alwayson-learn` still has no application pods.

Chat, model `gemini-3-flash-preview`, called `k8s_pods_list_in_namespace`, `github_get_latest_release`, and `github_get_file_contents`. It answered that `alwayson-learn` has no atecontroller pod, the latest release tag is `v1.0.1`, and the release doc lists `ate-idp-server`, `ateapi`, `atecontroller`, `atelet`, `atenet`, `ateworker-gvisor`, `ateworker-microvm`, `kubernetes-secrets`, `objectstore-plugin`, `podcertcontroller`, and `envoy-dataplane` under `ghcr.io/agent-substrate/substrate/<image>:<tag>`. That answer matches the file. The call used 9523 input tokens and 1272 output tokens.

An earlier chat called the same tools and then kept searching until the existing eight-call stop. The file body had arrived as an embedded resource and was not shown to the model. The projection now includes that text.

## atecontroller image

Official task: **BLOCKED**.

The course asks for the image running as substrate `atecontroller`. The authorized cluster does not run that workload, and the materials used here do not name an instructor namespace or a required digest. No other cluster was queried. `v1.0.1` is the latest public GitHub release, not a claim about an instructor environment.

Public registry read, manifest only, no pull:

| Tag | Result |
|---|---|
| `ghcr.io/agent-substrate/substrate/atecontroller:v1.0.1` | index `sha256:b63519a821f4c702a689caf5b1ff549a8d6134ac3da94def30c71f914a70d614` |
| linux/amd64 | `sha256:198bfaab26d40ee80838abba5c73a72a30f65cd2ee813a44567e1277553bc6ed` |
| linux/arm64 | `sha256:ebf91025c14ad12adbcae50e31c51971c47e381b4e56c563633178cdc0242473` |
| `latest` | `MANIFEST_UNKNOWN` |

## Reflection model

The reflection flag default is now `gemini-3-flash-preview`. `gemini-3.8-flash` remains available with `--reflection-model=gemini-3.8-flash`. With an open critical issue that model did not submit. The observed provider results were HTTP 503, described as high demand, and HTTP 504, `Deadline expired before operation could complete`. Those responses had no function call and no usage object. A copy of the reference client returned the same 504. One unforced call on `gemini-3-flash-preview` did return a `get_issues` call.

`gemini-3-flash-preview` is the model that submitted. Use `--reflection-model=gemini-3-flash-preview`. On 2026-12-06, with the embedder down, the reference prompt took 7 requests and about 12.0 s, and the stored prompt `p07-1` took 4 requests and about 9.9 s. Both submits were valid, status `degraded`, and `memory_written` was 0 because `search_memory` and `recall_memory` errored.

After `llama-server` 0.9.0 was started again on `127.0.0.1:18091` with the existing `nomic-embed-text` model, a direct `search_graph` and a direct `recall` returned notes and were not tool errors. `go test -tags live -run TestLiveFlashPreviewReflection` then passed in 27.5 s. Both passes submitted on `gemini-3-flash-preview` with `memory_written=0`. The reference-prompt pass called `search_memory` once with a tool error and once with `items=0 rejected_scope=5` and no error. The stored-prompt pass called `search_memory` once with `items=0 rejected_scope=5` and no error. The model did not call `recall_memory` in either pass. The pass still stops at 10 turns, 16 tool calls, a 5 minute pass timeout, and a 2 minute call timeout.

## Known gaps

- The instructor cluster that would be running `atecontroller` was not available. The public `v1.0.1` image is not that missing workload.
- The GitHub token has `repo` scope. The server is read-only and the chat allow list is two owners. The token is broader than that list.
- The learning kubeconfig user is cluster-admin. The MCP config narrows the context and denies Secret. It is not a view ServiceAccount.
- An uncommitted edit that dropped the reflection deadlines was reviewed and taken back out. The 5 minute pass timeout and the 2 minute call timeout stay.
- Voice was not given a new microphone session.
- The MCP commit `2c14124` is on `origin/main`. The shop demo is recorded in `docs/demo-runbook.md` and `docs/learning-session-shop-demo.md`. Nothing in this report was submitted as a course assignment.
