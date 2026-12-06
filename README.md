# alwayson-learn

A Go learning build of an always-on Kubernetes events agent. This repository is independent of the reference clone. The reference used while building is [triageagent-dev/alwayson](https://github.com/triageagent-dev/alwayson) at `62aaf8a`.

The process watches `events.k8s.io/v1`, deduplicates repeated warnings, opens an in-memory issue, asks `gemini-decision-1` for a severity, and can run a reflection pass. A loopback UI shows the catalog, events, issues, health, usage, and chat. Configuration is flags. Logs go to stderr.

## Run

```bash
make build
```

`GEMINI_API_KEY` is read from the environment when `--gemini` or chat is on. It is not a flag and it is not logged.

For a reflection pass that has submitted in this lab, set the model explicitly:

```text
--reflection-model=gemini-3-flash-preview
```

The flag default remains `gemini-3.8-flash`. In this lab that default returned HTTP 503 or HTTP 504 and did not submit a reflection. The preview model above did.

Use `--context kind-alwayson-learn` for the learning cluster. That flag does not change kubectl's current context.

## External MCP

`--mcp-server` accepts a loopback URL. Chat does not see every tool on that server. `--mcp-allow-tools=server=tool,tool` names the read-only tools the model may call. A server named `github` also requires `--mcp-github-owner`. The GitHub bearer token is taken from the environment, not from the command line.

The lab has connected two official servers this way:

- `kubernetes-mcp-server` v0.1.3, read-only, bound to `127.0.0.1`
- `github-mcp-server` 2.3.0, `http --read-only`, bound to `127.0.0.1`

The commands, the image investigation, and the checks are in [docs/lab02-report.md](docs/lab02-report.md). The build record is [docs/build-log.md](docs/build-log.md).

## Test

```bash
go test -count=1 ./...
go vet ./...
node --test internal/ui/static/markdown.test.mjs internal/ui/static/graph.test.mjs internal/ui/static/health.test.mjs
```
