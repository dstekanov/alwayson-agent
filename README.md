# alwayson-learn

A Go learning build of an always-on Kubernetes events agent. This repository is independent of the reference clone. The reference used while building is [triageagent-dev/alwayson](https://github.com/triageagent-dev/alwayson) at `62aaf8a`.

The process watches `events.k8s.io/v1`, deduplicates repeated warnings, opens an in-memory issue, asks `gemini-decision-1` for a severity, and can run a reflection pass. A loopback UI shows the catalog, events, issues, health, usage, and chat. Configuration is flags. Logs go to stderr.

## Demo

The shop demo is three StatefulSets in namespace `shop` on kind cluster `alwayson-learn`. Pod names `shop-frontend-0`, `shop-backend-0`, and `shop-postgres-0` are the catalog names, because an image-pull Warning names the Pod. The demo X-Ray is a second `serve-snapshots` process on `127.0.0.1:18087`. The agent UI is `http://127.0.0.1:18114/`. The X-Ray graph is `http://127.0.0.1:18087/ui`.

The agent is a local Go process. It is not a Pod. It watches `events.k8s.io/v1` through the kind API and keeps issues in its own memory. How that split works is in [docs/learning-session-shop-demo.md](docs/learning-session-shop-demo.md).

Commands, versions, the image failure, and the recovery are in [docs/demo-runbook.md](docs/demo-runbook.md). The build record is [docs/build-log.md](docs/build-log.md).

## Run

```bash
make build
```

`GEMINI_API_KEY` is read from the environment when `--gemini` or chat is on. It is not a flag and it is not logged. A server named `github` also reads `GITHUB_PERSONAL_ACCESS_TOKEN` from the environment.

For a reflection pass that has submitted in this lab, set the model explicitly:

```text
--reflection-model=gemini-3-flash-preview
```

The flag default remains `gemini-3.8-flash`. In this lab that default returned HTTP 503 or HTTP 504 and did not submit a reflection. The preview model above did.

Use `--context kind-alwayson-learn` for the learning cluster. That flag does not change kubectl's current context.

## External MCP

`--mcp-server` accepts a loopback URL. Chat does not see every tool on that server. `--mcp-allow-tools=server=tool,tool` names the read-only tools the model may call. A server named `github` also requires `--mcp-github-owner`.

The lab has connected two official servers this way:

- `kubernetes-mcp-server` v0.1.3, read-only, bound to `127.0.0.1:18097`
- `github-mcp-server` 2.3.0, `http --read-only`, bound to `127.0.0.1:18096`

## Test

```bash
go test -count=1 ./...
go vet ./...
node --test internal/ui/static/markdown.test.mjs internal/ui/static/graph.test.mjs internal/ui/static/health.test.mjs
```
