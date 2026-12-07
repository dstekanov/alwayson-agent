# Trial runbook

Batch 3 added a second process. It uses the existing kind context `kind-alwayson-learn` when that API answers, the learn X-Ray on `127.0.0.1:18086`, and the learn embedder on `127.0.0.1:18091`. It does not change kubectl's current context and it does not stop the other lab's processes on ports 18085, 18090, or 18095.

On 2026-12-06 the kind node container came back after Docker Desktop was started, and the apiserver was still not accepting connections. `kubectl --context kind-alwayson-learn` gets EOF from `https://127.0.0.1:62961`. The current context stays `docker-desktop`.

## Batch 3 process

| Item | Value |
|---|---|
| PID | 13514 |
| Binary | `bin/alwayson` |
| Listen | `127.0.0.1:18111` |
| UI | `http://127.0.0.1:18111/` |
| MCP | `http://127.0.0.1:18111/mcp` |
| X-Ray | `http://127.0.0.1:18086/mcp` (PID 18600) |
| Embedder | `http://127.0.0.1:18091` (PID 18053) |
| Context flag | `kind-alwayson-learn` |
| Namespace | `alwayson-learn` |
| Catalog | file first, then x-ray refresh (3 nodes, source `xray`) |
| Log | `/tmp/alwayson-learn-trial/b3.log` |
| Stop | `kill -TERM 13514` |

With no `--model-limit`, caps are rpm 20, rph 200, rpd 500, tpm 200000, tph 1000000, tpd 2000000, and 30 voice minutes per day. Cost per day stays unlimited. `0` on a field is unlimited. The all-unlimited learning profile is `--model-limit=default=rpm:0,rph:0,rpd:0,tpm:0,tph:0,tpd:0,vpd:0,cpd:0`. A process started before this change keeps the caps it was built with until it is restarted. The first reflection check waits 10 minutes. Usage snapshots reload after the x-ray dial finishes.

## Batch 2 process

PID 22739 on `127.0.0.1:18110` was still running and was not stopped.

## Batch 2 details

| Item | Value |
|---|---|
| PID | 22739 |
| Binary | `bin/alwayson` |
| Listen | `127.0.0.1:18110` |
| UI | `http://127.0.0.1:18110/` |
| MCP | `http://127.0.0.1:18110/mcp` |
| X-Ray | `http://127.0.0.1:18086/mcp` (PID 18600) |
| Embedder | `http://127.0.0.1:18091` (PID 18053) |
| Context flag | `kind-alwayson-learn` |
| Namespace | `alwayson-learn` |
| Catalog file | `testdata/xray/catalog.json` |
| Log | `/tmp/alwayson-learn-trial/b2.log` |
| Stop | `kill -TERM 22739` |

Chat prompt `prompt:chat-system-prompt`, version `p10-1`, digest `b4dcd47040ac82813b8d335cc26b93730652a0217705f3f5acbaa6f41cd760a2`.

Reflection prompt `prompt:reflection-system-prompt`, version `p07-1`, digest `2f42ed09c59f6648cfb2d6d4cca5f142d006983816eeca4e35888d1da9bb8d01`. The first reflection check waits 10 minutes.

During this run `kubectl --context kind-alwayson-learn` could not reach `https://127.0.0.1:62961`. The UI and catalog still answer from the file snapshot. If `kill -TERM 22739` closes the port and the process stays, the informer is waiting on that API; `kill -KILL 22739` stops that owned process.

## Build

```bash
make build
```

## Start

From this directory, with `GEMINI_API_KEY` in the environment and port `18110` free:

```bash
./bin/alwayson \
  --context kind-alwayson-learn \
  --namespace alwayson-learn \
  --mcp-listen 127.0.0.1:18110 \
  --mcp-server=xray=http://127.0.0.1:18086/mcp \
  --catalog-file testdata/xray/catalog.json \
  --gemini \
  --reflection \
  --reflection-prompt-seed=docs/reflection-system-prompt.md \
  --reflection-start-delay=10m \
  --chat-prompt-seed=docs/chat-system-prompt.md \
  --log-format json \
  --log-level info
```

A second start with the same chat seed file does not replace the stored chat prompt.

## Checks

```bash
kubectl config current-context
curl -sS http://127.0.0.1:18110/api/config
curl -sS 'http://127.0.0.1:18110/api/dependencies?name=web-0&direction=down&depth=1'
curl -sS http://127.0.0.1:18110/api/health
```

## Local tests from Batch 2

```bash
go test -count=1 ./...
go test -race -count=1 ./internal/catalog ./internal/chat ./internal/ui ./internal/mcp/server ./internal/reflection ./internal/prompt
go vet ./...
node --test internal/ui/static/markdown.test.mjs internal/ui/static/graph.test.mjs
```

## Lab 02 demo

Reflection in this demo uses the model that submitted, not the process default:

```text
--reflection-model=gemini-3-flash-preview
```

The process default remains `gemini-3.8-flash`. Do not omit the flag if the pass should use the model that completed.

Official servers, started by the operator and not by an arbitrary shell inside alwayson:

```text
kubernetes-mcp-server v0.1.3
  --config /tmp/alwayson-learn-mcp/k8s.toml
  read_only = true, toolsets = ["core"], bind_address = 127.0.0.1, port = 18097
  kubeconfig contains only context kind-alwayson-learn

github-mcp-server 2.3.0
  http --read-only --listen-host 127.0.0.1 --port 18096 --toolsets repos,git
  GITHUB_PERSONAL_ACCESS_TOKEN is an environment variable of that process
```

alwayson then dials `http://127.0.0.1:18097/mcp` and `http://127.0.0.1:18096/mcp`. Chat sees a tool only when `--mcp-allow-tools` names it. A server named `github` also needs `--mcp-github-owner`.

The Lab 02 process listens on `127.0.0.1:18113`. Stop that process with `kill -TERM` on its pid. Leave the processes on `18110` and `18111` running. kubectl's current context stays `docker-desktop`.

The learn embedder is `llama-server` 0.9.0 on `127.0.0.1:18091`, using `.xray-learn/models/nomic-embed-text-v1.5.Q8_0.gguf` and the alias `nomic-embed-text`. Leave the other lab's embedder on `18090` alone. With `18091` up, `search_graph` and `recall` return notes. A reflection can still submit with `memory_written=0` when the notes it finds are outside the open issue.
