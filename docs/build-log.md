# Build log

## Prompt 00 — Workspace and bootstrap

Date: 2026-12-03

### Decision

The learning implementation lives in `/Users/dstekanov/Documents/own_projects/alwayson-learn` (module `github.com/dstekanov/alwayson-learn`). `git init` created a local `main` branch. There is no remote and no commit.

The reference clone stays at `/Users/dstekanov/Documents/own_projects/alwayson`.

| Item | Recorded value |
|---|---|
| HEAD | `62aaf8a03bf51bdeebd91e55744934779d35d4ca` |
| License | Apache License 2.0 (`LICENSE` in the reference clone) |
| Uncommitted reference files left as found | `internal/controller/controller.go`, `internal/controller/event_test.go` |

This slice is a flags-only process. `--log-level` defaults to `info`. `--log-format` defaults to `console`. Logs go to stderr through zerolog. The binary logs one startup line and exits. It has no kube flags, opens no port, and does not create a cluster.

Go `1.27.4` and `github.com/rs/zerolog v1.35.1` match the reference module. The toolchain download is the local module cache, not a replacement of `/usr/local/go`.

### Observed result

Toolchain:

```text
go version go1.27.4 darwin/arm64
GOROOT=/Users/dstekanov/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.27.4.darwin-arm64
```

`go mod tidy` recorded a direct require of `github.com/rs/zerolog v1.35.1`.

Logger tests failed first on a stub that discarded every record (6 failures: rejected levels, rejected format, case, JSON, console, warn). CLI tests then failed on a stub that returned exit 0 (7 failures). After the implementation, `make test`, `make vet`, and `make build` exited 0:

```text
ok  	github.com/dstekanov/alwayson-learn/cmd/alwayson	0.434s
ok  	github.com/dstekanov/alwayson-learn/internal/logger	(cached)
go vet ./...
go build -trimpath -o bin/alwayson ./cmd/alwayson
```

`./bin/alwayson` from that build:

```text
--log-format=console --log-level=info
2026-12-03T16:25:43-06:00 INF alwayson learning bootstrap ready
exit:0

--log-format=json --log-level=info
{"level":"info","time":"2026-12-03T16:25:43-06:00","message":"alwayson learning bootstrap ready"}
exit:0

--log-level=nope
alwayson: invalid --log-level "nope" (want trace, debug, info, warn, or error)
exit:1

--log-format=yaml
alwayson: invalid --log-format "yaml" (want json or console)
exit:1

--kubeconfig=/tmp/config
flag provided but not defined: -kubeconfig
exit:2

controller
alwayson: unexpected arguments: controller
exit:1

-h
usage lists -log-level and -log-format
exit:0
```

The help test originally looked for `--log-level` in the usage text. Go's `flag` package prints one dash there, and the test now asserts that spelling. The double-dash invocations above were already accepted.

After these commands, the reference HEAD and the two uncommitted files were unchanged.

### Limitations

- No Kubernetes client, informer, or controller. `docker-desktop` was not selected. No kind cluster exists.
- The system Go binary remains 1.23.5. This module selects 1.27.4 only when built from this directory.
- `zerolog.TimeFieldFormat` is process-global.
- The level whitelist is the flag contract (`trace`, `debug`, `info`, `warn`, `error`). zerolog also recognizes names such as `warning`, `panic`, and `disabled`; those are rejected here.
- Transitive `golang.org/x/sys v0.29.0` comes from zerolog v1.35.1. The reference module's full graph uses a newer `x/sys` because it has other dependencies. This slice does not copy that graph.
- The repo has no commit and no remote.

### Next step

Stop. Prompt 01 is skill step 1: watch `events.k8s.io/v1` Events. That slice needs its own approval, and a cluster would be `kind create cluster --name alwayson-learn` (context `kind-alwayson-learn`) only after that approval.

## Prompt 01 — events.k8s.io/v1 informer

Date: 2026-12-03

### Decision

This is skill step 1 from `alwayson/skills/build-always-on-agent`: watch Events, log them, and stay running. Dedup, MCP, issues, and Gemini stay out.

`internal/controller` builds one `SharedInformerFactory` and registers only `events.k8s.io/v1` Events. `WithNamespace` is set when `--namespace` is non-empty. Add, update, and delete handlers decode the object and write one log line. `Event.Regarding` is the involved object, `Event.Note` is the message, and `Event.Series.Count` is the count. When `Series` is absent the log uses `DeprecatedCount`.

`--skip-info` defaults to true. It drops Normal adds. Warnings stay at warn. Normal update and delete stay at debug. Lifecycle lines stay at info.

Flags are kubeconfig, context, namespace, resync, log-level, log-format, and skip-info. `resync` of 0 disables periodic resync. An empty namespace watches all namespaces. SIGINT and SIGTERM cancel the informer context; `Run` then shuts the factory down.

### Observed result

`make test`, `make vet`, and `make build` exited 0:

```text
ok  	github.com/dstekanov/alwayson-learn/cmd/alwayson	(cached)
ok  	github.com/dstekanov/alwayson-learn/internal/config	(cached)
ok  	github.com/dstekanov/alwayson-learn/internal/controller	(cached)
ok  	github.com/dstekanov/alwayson-learn/internal/kube	0.907s
ok  	github.com/dstekanov/alwayson-learn/internal/logger	(cached)
go vet ./...
go build -trimpath -o bin/alwayson ./cmd/alwayson
```

The controller package had already passed in the same session (2.071s) before that cached run. The fake-client test created a Warning in namespace `learn` and read it back from the log: `op=add`, `type=Warning`, `reason=BackOff`, `count=4` from `Series` while `DeprecatedCount` was 1, `note=accepted warning`, Regarding `Pod/learn/web-0`. The same test's list and watch actions were only `events.k8s.io/v1` `events`, namespace `learn`. A Normal add, a Warning in namespace `other`, a core/v1 Event, and a Pod did not appear in that log. `Run` returned after cancel and logged `shutdown requested`.

Live cluster, created for this slice and left running:

| Item | Recorded value |
|---|---|
| Cluster | `kind create cluster --name alwayson-learn` |
| Node image | `kindest/node:v1.37.0` |
| Context | `kind-alwayson-learn` |
| Server | `https://127.0.0.1:62961` |
| kubectl current context after the run | `docker-desktop` (restored; that context was not used) |

Accepted event, logged in the same second it was created:

```text
WRN accepted warning for the learning gate controller=events count=4 event.name=learn-warning event.namespace=alwayson-learn involved.kind=Pod involved.name=web-0 involved.namespace=alwayson-learn note="accepted warning for the learning gate" op=add reason=BackOff type=Warning
```

Filtered event. `learn-normal` is a Normal `Pulled` event in `alwayson-learn` with note `filtered normal event`. `kubectl get events.events.k8s.io` shows it. The controller log has no `Pulled` line and no `filtered normal event` line. A second start listed the events already in the namespace, logged the two Warnings again, and still omitted the Normal add.

Namespace scope. `other-warning` is a Warning `Failed` in `alwayson-other`. The cluster also has kube-system Warnings (`FailedScheduling`, `Unhealthy`). None of those lines are in the controller log. The process was started with `--namespace=alwayson-learn`.

Resource type. On the fake client, the only list/watch pair is `events.k8s.io/v1`, and a core/v1 Event object stayed in the core store. On this Kubernetes 1.37 apiserver the two Event endpoints show the same objects. A create with `apiVersion: v1` named `core-only` reads back as `events.k8s.io/v1`, type Warning, reason `CoreOnly`, and the informer logged it. The controller still registered one GVR. This apiserver serves an Event written through either endpoint on that GVR.

Shutdown, both after `event cache synced`:

```text
SIGINT   exit 0, log "shutdown requested", process gone
SIGTERM  exit 0, log "shutdown requested", process gone
```

The SIGTERM check used an empty namespace, `alwayson-sigterm`, then deleted that namespace. `alwayson-learn` and `alwayson-other` still hold the events above.

### Informer, webhook, and polling

The informer listed `alwayson-learn`, delivered adds for objects already stored, logged `event cache synced`, and then waited. `resync` was 0, so it did not ask again on a timer. Creating `learn-warning` produced the log line in the same second. The second start replayed the stored Warnings before it printed `event cache synced`. Cancelling the context closed that watch and the process exited.

A CI webhook is the provider calling an HTTP endpoint when a run changes. The listener does not hold the connection, and a process that starts later does not receive the events it missed unless it also lists. This controller's second start did receive the events that were still in the API, because the informer lists before it watches.

Polling, such as `gh run list` on a minute timer, returns a snapshot on the poller's clock. A run that starts and finishes between polls is absent from both snapshots. The informer delivered the add when the apiserver sent it, and the Normal event remained visible to `kubectl` while `--skip-info` kept it out of the log. Those are different layers: the watch namespace decides what is delivered, and `--skip-info` decides which delivered Normal adds are written.

### Limitations

- No dedup. A repeating Warning is one log line per add or update.
- A skipped Normal add is silent. The evidence is the API object plus the missing log line.
- Handlers run on the informer goroutine and only log.
- Adds from the initial list can be logged before the `event cache synced` line. `WaitForCacheSync` returns after those handlers have run.
- The fake client does not project a core/v1 Event into `events.k8s.io/v1`. Kubernetes 1.37 does.
- `docker-desktop` was not selected. The kind cluster is still up. There is no commit.

### Next step

Stop. Skill step 2 is dedup of repeated Events. It needs its own approval.

## Prompt 02 — Deduplicate repeated Events

Date: 2026-12-03

### Decision

Repeated Events that share type, reason, involved object, note, and reporting controller collapse in an in-memory ledger, `internal/controller/dedup.go`. The window is fixed at the first observation. `--dedup` defaults on, `--dedup-window` defaults to 5m, and `--dedup-max-keys` defaults to 10000. Zero for either bound is valid and uses that default. A negative bound is rejected before the client is opened.

The first add or update of a key is logged immediately. Later callbacks inside the window increment `repeats` and produce no line. `count` stays `Event.Series.Count` when `Series` is set, otherwise `DeprecatedCount`, taken from the latest event kept on the entry. A summary is one line, message `event repeats`, with `flush` set to `expiry`, `eviction`, `delete`, or `shutdown`.

Add and update, including the informer's initial list, call `observe`. Delete emits a summary when that key has suppressed callbacks, then logs the delete itself. Namespace filtering stays on the factory. `--skip-info` still drops Normal adds before they touch the ledger. Handlers only update the map under its mutex and log after releasing it.

Shutdown order: cancel the context, `factory.Shutdown` waits until the informer processor's callback goroutine returns, the sweep goroutine is waited next, and only then does `flush` seal the ledger and emit shutdown summaries. A sealed `observe` can still log a late event, and it does not store a key. The same `finish` path runs when the cache fails to sync.

The reference clone was not modified. Its HEAD is still `62aaf8a03bf51bdeebd91e55744934779d35d4ca`.

### Observed result

Fresh `go test -count=1 ./...`, then `make vet`, `make build`, and `go test -race` on every package. All exited 0:

```text
ok  	github.com/dstekanov/alwayson-learn/cmd/alwayson	1.712s
ok  	github.com/dstekanov/alwayson-learn/internal/config	0.990s
ok  	github.com/dstekanov/alwayson-learn/internal/controller	1.798s
ok  	github.com/dstekanov/alwayson-learn/internal/kube	0.909s
ok  	github.com/dstekanov/alwayson-learn/internal/logger	0.526s
go vet ./...
go build -trimpath -o bin/alwayson ./cmd/alwayson
ok  	github.com/dstekanov/alwayson-learn/internal/config	1.383s
ok  	github.com/dstekanov/alwayson-learn/internal/controller	3.999s
ok  	github.com/dstekanov/alwayson-learn/cmd/alwayson	2.478s
ok  	github.com/dstekanov/alwayson-learn/internal/kube	1.542s
ok  	github.com/dstekanov/alwayson-learn/internal/logger	2.083s
```

The race lines are the second block. Controller tests covered distinct keys, the exact 5m boundary, summary counts, disabled mode, a cap of one key, concurrent observe and sweep, a sweep blocked across cancel, an informer callback blocked across cancel, a list error that fails cache sync, and one summary rather than two.

Live run on the existing kind cluster. Context `kind-alwayson-learn`, namespace `alwayson-learn`, `--dedup-window=2s`. kubectl's current context was `docker-desktop` before and after. No cluster was created or deleted. The three Events were deleted afterward.

List replay logged the two Warnings and skipped the Normal `Pulled` event. The backoff update raised `series.count` from 2 to 5 and produced no line. Two seconds after the first line, one summary was written. SIGINT then logged shutdown and did not write a second summary.

```text
WRN dedup learning gate backoff   op=add    involved.name=web-0 count=2
WRN dedup learning gate distinct  op=add    involved.name=web-1 count=2 reason=Failed
INF event cache synced, watching events.k8s.io/v1
WRN event repeats                 op=update involved.name=web-0 count=5 repeats=1 flush=expiry
INF shutdown requested
```

`dedup learning gate normal` was present in the API and absent from the log. The connected line recorded `dedup=true`, `dedupWindow=2000` (2s in milliseconds), and `dedupMaxKeys=10000`.

### Limitations

- The ledger is process memory. A clean SIGINT or SIGTERM flushes summaries first. A crash or SIGKILL does not. The next process lists current Events and logs a new first line; that line's `count` is still the API series count, and `repeats` starts over.
- At 10000 keys the least recently updated key is evicted. If it had suppressed callbacks, that eviction writes its summary. A later repeat of the evicted key is a new first line.
- A note that changes on each update is a different key, so it does not collapse.
- The sweep ticker is half the window, clamped to 1s–30s. A loop that stops just after the last repeat waits for the next tick, or for shutdown, before the expiry summary. A loop that is still firing emits the summary on the next callback once `firstSeen+window` is reached.
- client-go cancels an in-flight list when the context is cancelled and discards that list instead of waiting for the RPC. `finish` waits for callbacks that have already entered the handler. It cannot see a list the reflector has already abandoned.
- Adds from the initial list can still be logged before `event cache synced`.
- `docker-desktop` was not selected. The kind cluster is still up. There is no commit. MCP, Gemini, and x-ray are not in this slice.

### Next step

Stop. Prompt 03 is the MCP client and the alwayson MCP server. It needs its own approval.

## Prompt 03 — MCP client and alwayson MCP server

Date: 2026-12-04

### Decision

The host process now embeds two MCP roles that do not share the informer or the dedup ledger. `internal/mcp/client` is a named registry of upstream sessions. `internal/mcp/server` serves Streamable HTTP at `/mcp` and exposes only `get_version`. The tool returns build identity: version, commit, build date, and Go version. It does not return the Kubernetes context or API server address.

The SDK is `github.com/modelcontextprotocol/go-sdk` v1.9.0, the same release the reference module uses. No newer release is on the module proxy. `golang.org/x/sync` v0.23.0 was selected from the module cache because the SDK imports `errgroup` and the v0.22.0 zip that module selection would otherwise request is not cached. v0.23.0 is cached and satisfies the SDK. These transitive modules were also already cached: `github.com/google/jsonschema-go` v0.4.3, `github.com/segmentio/encoding` v0.5.4, `github.com/segmentio/asm` v1.1.3, and `github.com/yosida95/uritemplate/v3` v3.0.2.

`go mod tidy` also tries to load the SDK's own tests. Those tests import `golang.org/x/tools` v0.47.0 and `github.com/golang-jwt/jwt/v5` v5.3.1. Those zips are not in the cache. They were not downloaded. This module's build, vet, and tests do not compile those SDK tests.

Flags, all defaulting so an old command line is unchanged:

| Flag | Default | Contract |
|---|---|---|
| `--mcp-server` | empty | Repeatable `name=http://127.0.0.1:port[/path]`, `name=http://[::1]:port[/path]`, or `name=cmd:<binary> mcp-stdio`. An empty HTTP path becomes `/mcp`. |
| `--mcp-header` | empty | Repeatable `name:Key=Value`. The flag's `String` method and the logs omit the value. `Authorization`, `Cookie`, and header names containing token, secret, password, or api-key are rejected. |
| `--mcp-listen` | empty | `127.0.0.1:port` or `[::1]:port`. Port 0 is a free port. Empty disables the server. |
| `--mcp-timeout` | 15s | One dial, `tools/list`, or `tools/call`. |
| `--mcp-probe` | false | Dials the listener this process just bound, lists tools, calls `get_version`, and calls `get_issues`. |

HTTP URLs must be literal loopback addresses, with no userinfo, query, or fragment. The HTTP client sets `Proxy` to refuse a proxy, `DialContext` to refuse a non-loopback destination, and `CheckRedirect` to refuse every redirect. The server rejects a `Host` that is not a literal loopback address on the bound port, and rejects an `Origin` that is not `http` on that same host. Header values are not written into rejection bodies.

Stdio runs only when the resolved argv matches this process's executable plus the fixed argument `mcp-stdio`, or a test allowlist entry with fixed arguments and a fixed environment. The child environment replaces the parent environment. `alwayson mcp-stdio` serves `get_version` on stdin and stdout and does not open Kubernetes or a port.

Request bodies, response bodies, and stdio frames are capped at 64 KiB before the SDK decodes them. A tool result that still exceeds that size after a successful read is discarded.

Dials run in goroutines. `Controller.Run` does not wait for them. A refused upstream is logged at warn and left out of the registry. Shutdown cancels dials, closes each `ClientSession`, and shuts the HTTP listener with a 5 second budget. The dedup flush stays inside the controller.

### Observed result

`GOPROXY=off go test -count=1 ./...`, `go vet ./...`, `make build`, and `go test -race -count=1 ./...` exited 0. The race run failed once because two dials wrote to one `bytes.Buffer` through zerolog. The client and server now take a mutex around their own log writes. The race run after that fix exited 0:

```text
ok  	github.com/dstekanov/alwayson-learn/cmd/alwayson	2.723s
ok  	github.com/dstekanov/alwayson-learn/internal/config	2.247s
ok  	github.com/dstekanov/alwayson-learn/internal/controller	3.256s
ok  	github.com/dstekanov/alwayson-learn/internal/kube	2.204s
ok  	github.com/dstekanov/alwayson-learn/internal/logger	2.410s
ok  	github.com/dstekanov/alwayson-learn/internal/mcp/client	3.696s
ok  	github.com/dstekanov/alwayson-learn/internal/mcp/server	2.933s
```

The HTTP round trip and the stdio helper both reported the protocol version stored on the session. In these runs that value was `2026-07-28`. The tests accept any version in `mcp.SupportedProtocolVersions()` and log the one the session returned.

`tools/list` returned only `get_version`. `get_version` with `{"unexpected": true}` returned `IsError` and did not enter the handler. `get_issues` returned the SDK's unknown-tool failure. A closed loopback port left the other session usable. A redirect, including one whose target was also loopback, was not followed. `HTTP_PROXY` was set and received no request. An oversized tool result did not appear in the error text. Cancelling a blocked tool returned. After shutdown the bound port refused connections. A fake-client run with a down `--mcp-server` still logged one Warning, suppressed the repeat inside the dedup window, and reached `shutdown requested`.

Live run on the existing kind cluster. Context argument `kind-alwayson-learn`, namespace `alwayson-learn`. kubectl's current context was `docker-desktop` before and after. No Event was created or deleted. Port 1 on `127.0.0.1` refused the connection, so it was the unavailable upstream. The header value `learn-header-value` is absent from the log.

```text
INF mcp server listening          listen=127.0.0.1:58546 path=/mcp
INF connected to cluster          mcpListen=127.0.0.1:58546 mcpServers=[down] mcpProbe=true
WRN mcp server unavailable        server=down err=dial tcp 127.0.0.1:1: connect: connection refused
INF mcp server connected          server=probe transport=http protocolVersion=2026-07-28 tools=[get_version]
INF mcp tools listed              protocolVersion=2026-07-28 tools=[get_version]
INF mcp probe get_version         version=dev commit=unknown buildDate=unknown goVersion=go1.27.4 protocolVersion=2026-07-28
WRN mcp probe call failed         tool=get_issues err=unknown tool "get_issues"
INF event cache synced, watching events.k8s.io/v1
INF shutdown requested
```

The `get_version` record has no `apiServer` field. After SIGINT the listener at `127.0.0.1:58546` refused a new connection. The refused dial's SDK error names the method `initialize` because that dial never produced a session. The connected probe session is the one that recorded `2026-07-28`.

### Host, client, and server

The host is `cmd/alwayson`. It owns flags, the Kubernetes client, the informer, the dedup ledger, the registry, and the listener. The client is `internal/mcp/client`: one `mcp.Client` named `alwayson-learn`, and one `mcp.ClientSession` per upstream that connects. The server is `internal/mcp/server`: one `mcp.Server` named `alwayson-learn` with the single typed tool. The transport is Streamable HTTP, or stdio for the approved helper. The session is the object `Client.Connect` returns after discovery; its `InitializeResult.ProtocolVersion` is the negotiated version. The tool schema is the JSON Schema `AddTool` infers from `struct{}` in and `version.Info` out. `tools/list` advertises that schema. The handler is separate and runs only after the arguments validate.

### Limitations

- `go mod tidy` does not finish offline. It wants `golang.org/x/tools` v0.47.0 and `github.com/golang-jwt/jwt/v5` v5.3.1 for the SDK's own tests. Those modules were not downloaded. Building and testing this module does not need them.
- The HTTP server is stateless, which is how this SDK accepts protocol `2026-07-28`. There is no durable `Mcp-Session-Id` to delete. Client `Close` ends the client session. `http.Server.Shutdown` closes the listener and the in-flight POSTs.
- A body that fits in 64 KiB is still decoded by the SDK. The cap is on the bytes read, and again on the decoded tool result before the caller keeps it.
- The refused-dial error text from the SDK includes the loopback URL. Userinfo and bearer tokens are stripped. Credential header names are rejected before use.
- Every redirect is refused, including a redirect that stays on loopback. `HTTP_PROXY` is not consulted.
- `--mcp-listen=:8090` and non-loopback upstream URLs are rejected. A later slice that names a non-local server has to widen that check.
- Stdio cannot run an arbitrary command. The only production command is this binary with the argument `mcp-stdio`.
- `get_issues`, events, services, health, dependencies, usage, x-ray, and Gemini are not in this slice.
- The dedup ledger is still process memory. Adds from the initial list can still be logged before `event cache synced`.
- `docker-desktop` was not selected. The kind cluster is still up. There is no commit.

### Next step

Stop. Prompt 04 is the x-ray client. It needs its own approval.

## Prompt 04 — X-Ray client, graph and memory

Date: 2026-12-04

### Decision

The reference clone stayed at `62aaf8a03bf51bdeebd91e55744934779d35d4ca`. The files read there were `internal/xray/client.go`, `remember.go`, `memory.go`, `parse.go`, `catalog.go`, and `internal/analyzer/analyzer.go` plus `resolver.go`. Its ingest queue is non-blocking, and its `Remember` looks up an existing note before it writes. This slice does not copy its `forget` path and does not copy its pod-hash service heuristic.

The X-Ray source that was built is the local checkout at `71259c04be9cc7657409224867ebe07da906fcaa` (`github.com/triageagent-dev/x-ray/v2`, tree clean, `vcs.modified=false`). `CGO_ENABLED=0 go build -o bin/xray ./cmd/xray` with `GOTOOLCHAIN=go1.27.4` wrote `alwayson-learn/bin/xray`. `xray graph version` prints `dev`. The module line in the binary is `v2.0.0-20261111134130-71259c04be9c`. That checkout was not modified. `GOPROXY=off` could not build it; the missing modules were downloaded from the public proxy. The first plain `xray version` invocation started the memory server and exited because that server requires OAuth unless `--dev` is set. The graph subcommand is the one this slice runs.

The local mode is `xray graph serve-snapshots -writable`. Live `xray graph serve` does not register `remember`. The memory server stores `MemoryCell` objects and its MCP fails closed without a bearer token, which this process still rejects as a credential header. `serve-snapshots` on loopback with no `-auth-token-file` asks for no credential.

| Process | Address | Storage |
|---|---|---|
| `llama-server` 0.9.0, commit `cd959bae9`, already installed by Homebrew | `127.0.0.1:18091` | model file below |
| `bin/xray graph serve-snapshots` | `127.0.0.1:18086/mcp` | `.xray-learn/maps/` |

Homebrew's current formula is 1.1.0. The installed 0.9.0 binary was left as it is. Ports 18090 and 18085 were already taken by another lab's llama-server and x-ray, and those processes were not touched. `~/.xray-maps` was not used.

The embedding model is `nomic-embed-text-v1.5.Q8_0.gguf` from `nomic-ai/nomic-embed-text-v1.5-GGUF` revision `0188c9bf409793f810680a5a431e7b899c46104c`. Size 146146432. SHA-256 `3e24342164b3d94991ba9692fdc0dd08e3fd7362e0aacc396a9a5c54a544c3b7`, which is the Hugging Face `x-linked-etag`. A byte-identical file was already on disk, so it was copied into `.xray-learn/models/` instead of downloaded again. llama.cpp returned a 768-dimension vector. X-Ray truncates that to 256. Both `servicemap` and `serve-snapshots` used `-embedding-model nomic-embed-text`, `-embedding-dims 256`, `-embedding-max-input-chars 8192`, and `-embedding-max-input-tokens 2048`. The server log says the notes map is `session` and the default TTL is `7d`.

`internal/xray` calls the Prompt 03 registry. It does not dial and it does not import the X-Ray module. `search_graph`, `get_graph_node`, `remember`, and `recall` are the tools it uses. `update_code_graph` and `forget` are refused in `callOnce` even though `tools/list` advertises them. A service lookup is `get_graph_node` on `catalog//catalog.catalog.json::<involved name>`. A missing node, and a node whose name is not that string, stays unknown. Tier, team, and blast radius are read only from `attrs` when the value parses. `calls` and `called_by` are the dependency lists. Blast radius is logged on the ingest path and is not written into the note.

`remember` has no map argument. Before a write, the client reads the map name from the `remember` tool description (`the "session" map`) and refuses the write when it is not `--xray-memory-map`. It then searches `map=session` for `attr=evidence=<Event UID>`. A search error skips the write. A hit whose qn is in the session map and whose node attr matches the UID skips the write. Otherwise `remember` is called once. The UID is marked attempted before that call, so a timeout is not retried in the same process. Reads may be tried three times. The note's attrs are `workspace`, `cluster`, `evidence`, `type=event`, and `about` when a service matched. Workspace defaults to the kube context. Cluster is the API server address.

The informer still logs and dedups on its own goroutine. `HandleWarning` only enqueues, with a queue of 32. A full queue drops the Warning. The worker is one goroutine. Shutdown cancels that goroutine and then closes MCP sessions. Dedup flush does not wait on X-Ray.

### Observed result

`go test -count=1 ./...` and `go vet ./...` exited 0. `go test -race -count=1` on `internal/xray`, `internal/controller`, `cmd/alwayson`, and `internal/config` exited 0. `make build` rewrote `bin/alwayson`.

One embedding call to `http://127.0.0.1:18091/v1/embeddings` returned HTTP 200, model `nomic-embed-text`, 768 non-zero dimensions.

`servicemap` embedded 3 nodes and 1 edge into `.xray-learn/maps/catalog.graph.gob.gz`. `serve-snapshots` logged `remember=true`, `memoryMap=session`, `writable=true`, and `addr=127.0.0.1:18086`.

`go test -tags live -run TestLiveDiscoveryLookupAndMemory` connected with protocol `2025-11-25`. `tools/list` returned `forget`, `get_graph_impact`, `get_graph_node`, `get_graph_risk`, `get_graph_stats`, `recall`, `remember`, `search_graph`, `search_graph_docs`, and `update_code_graph`. `web-0` resolved to qn `catalog//catalog.catalog.json::web-0`, tier 1, team `learn`, blast radius 0.4, calls `payments`. `missing-0` and `learn` stayed unknown. The note for Event UID `11111111-1111-1111-1111-111111111111` was stored in map `session` and expires `2026-12-12T05:48:21Z`. The same UID a second time logged `xray evidence already stored` and did not call `remember` again. Recall for `a container that keeps getting restarted because it will not stay up` returned the web-0 BackOff note ahead of a disk-pressure note about `queue-0`.

The catalog file hash stayed `2be7a387516ea6f97f8f0c4cfebe83509307878a102d2383b4acdf420c88d844` across that write. `session.graph.gob.gz` was created beside it. After SIGTERM the server logged `shutdown: flushing dirty worked copies`. A new process on the same directory recalled the same web-0 note, qn `session//memory/20261205T054821.072Z-warning-web-0.md::20261205T054821.072Z-warning-web-0`.

Changing `web-0` tier from `1` to `9`, rebuilding the catalog snapshot, and restarting X-Ray made `GET /node?qn=catalog//catalog.catalog.json::web-0` return tier `9`. The session note text was still the original BackOff sentence and did not mention tier. The catalog file and snapshot were then restored to tier 1, and X-Ray was started again. It registered both snapshots: catalog has 3 nodes and 1 edge, session has 2 nodes.

`./bin/alwayson --context=kind-alwayson-learn --namespace=alwayson-learn --mcp-server=xray=http://127.0.0.1:1/mcp --mcp-timeout=1s` logged `mcp server unavailable` with `connection refused` and then `event cache synced`. A Warning created in `alwayson-learn` was logged with its Event UID, and the worker logged `xray unavailable` for that UID. The process stayed up until SIGINT, which logged `shutdown requested`. The Warning was deleted. `kubectl config current-context` stayed `docker-desktop`.

### Code path

A logged Warning add or update reaches `Controller.emit`. Dedup has already dropped repeats, so the handler runs once per window. `Worker.HandleWarning` sends the summary on a buffered channel and returns. The worker calls `Discover`, then `Lookup`, then `WriteAllowed`, then `EvidenceExists`, then `RememberOnce`. `Lookup` is one `get_graph_node`. `WriteAllowed` compares the server's `remember` description with `--xray-memory-map`. `RememberOnce` performs a single `tools/call`. `recall` is the read path for a later query, including one that does not repeat the note's sentence.

### Setup, start, stop

The model file and both processes are already running. To rebuild them:

```bash
# model, if the isolated copy is missing
curl -L -o .xray-learn/models/nomic-embed-text-v1.5.Q8_0.gguf \
  https://huggingface.co/nomic-ai/nomic-embed-text-v1.5-GGUF/resolve/0188c9bf409793f810680a5a431e7b899c46104c/nomic-embed-text-v1.5.Q8_0.gguf

# embeddings
llama-server --host 127.0.0.1 --port 18091 --embeddings \
  --ctx-size 2048 --ubatch-size 2048 --parallel 1 \
  --model .xray-learn/models/nomic-embed-text-v1.5.Q8_0.gguf \
  --alias nomic-embed-text --no-webui

# catalog snapshot, then the MCP server
./bin/xray graph servicemap \
  -in testdata/xray/catalog.json -label catalog \
  -snapshot-dir .xray-learn/maps \
  -summary "synthetic services for the alwayson-learn lab: web-0, web, and payments" \
  -embedding-endpoint http://127.0.0.1:18091 \
  -embedding-model nomic-embed-text -embedding-dims 256 \
  -embedding-max-input-chars 8192 -embedding-max-input-tokens 2048

./bin/xray graph serve-snapshots \
  -snapshot-dir .xray-learn/maps -writable \
  -memory-map session -memory-ttl 7d -skills-map= \
  -addr 127.0.0.1:18086 \
  -embedding-endpoint http://127.0.0.1:18091 \
  -embedding-model nomic-embed-text -embedding-dims 256 \
  -embedding-max-input-chars 8192 -embedding-max-input-tokens 2048

# checks
curl -sS http://127.0.0.1:18091/v1/embeddings \
  -H 'Content-Type: application/json' \
  -d '{"model":"nomic-embed-text","input":"a container that keeps getting restarted"}'
ALWAYSON_XRAY_URL=http://127.0.0.1:18086/mcp \
  go test -tags live -count=1 -timeout 120s ./internal/xray -run 'TestLive'
# after SIGTERM and a new serve-snapshots on the same directory:
ALWAYSON_XRAY_URL=http://127.0.0.1:18086/mcp ALWAYSON_XRAY_PERSIST=1 \
  go test -tags live -count=1 -timeout 60s ./internal/xray -run TestLivePersistedRecall
```

Stop with SIGINT or SIGTERM on the `llama-server` and `serve-snapshots` processes. That flush writes `session.graph.gob.gz`. Do not use ports 18090 or 18085, and do not pass `-snapshot-dir` outside `.xray-learn/maps`.

### Experiment

Edit `tier` for `web-0` in `testdata/xray/catalog.json`, run `servicemap` again, and restart `serve-snapshots`. `GET /node?qn=catalog//catalog.catalog.json::web-0` shows the new tier. `TestLivePersistedRecall` still returns the original BackOff sentence. This run did that with tier 9, then put the file and the snapshot back to tier 1. Replacing the snapshot while the process was up did not refresh the in-memory catalog; the restart did.

### Limitations

- A service name is the involved object's name. `web-0` does not match the catalog entry `web`. The reference analyzer strips pod hashes and ordinals before it searches. This slice does not, so an unknown or ambiguous name stays unknown.
- `remember` runs once per Event UID per process. A failed call is not repeated until a later process finds no note.
- Blast radius and tier stay in the process log and in the catalog node. They are not fields of the session note. There is no decision model and no issue store.
- Notes expire after 7 days. `forget` is not called, including the reference's replace-after-remember path.
- The directory watch did not pick up an overwritten catalog snapshot during this run. Restart the server after `servicemap`.
- `make test` does not dial X-Ray. The live proof is `go test -tags live`.
- The kind cluster was not created or deleted. One temporary Warning was created and deleted. `docker-desktop` stayed the current kubectl context. There is no commit.

### Next step

Stop. Prompt 05 is issues and the EventAnalyzer pipeline. It needs its own approval.

## Prompt 05 — Issues and EventAnalyzer

Date: 2026-12-05

### Decision

The reference commit stayed `62aaf8a03bf51bdeebd91e55744934779d35d4ca`. Its analyzer searches by a stripped pod name, drops an unknown service as noise, treats a missing blast number as 0, and writes a fact note on every pass. This slice keeps the Prompt 04 client: one exact `get_graph_node` on `catalog//catalog.catalog.json::<involved name>`, and one fact note per workspace, cluster, and Event UID.

`internal/xray.Worker` is gone. `internal/analyzer` is the only `WarningHandler` and the only goroutine that calls `remember`. The queue is still 32. A full queue logs `analyzer enqueue dropped` and returns. After cancel, queued items are not drained and a failed `remember` is not called again.

A verified service and a known blast radius open or append an issue even when the memory write fails. The issue's `memory` field is `degraded`, and the log says the fact note was not stored. `observed fact stored` is written only after `RememberOnce` returns success, or `observed fact already stored` after an exact attribute match. An unknown service or an unknown blast stays on that path: one fact note when the write succeeds, no issue, and no invented radius.

Blast is known only when it is finite and inside `[0, 1]`. `NaN`, `Inf`, negatives, values above 1, and non-numeric text stay unknown. A value such as `40` is not divided by 100. Thresholds are `--threshold-warning=0.2` and `--threshold-critical=0.5`. `Validate` rejects a non-finite value, a value outside `[0, 1]`, and a warning threshold that is not strictly below the critical threshold. `FromBlast` is inclusive: 0.199 is info, 0.2 is warning, 0.499 is warning, 0.5 is critical. Info does not open an issue. `Clamp` and `Resolve` exist for a later decision hook. The analyzer does not call them.

The dedup failure case is type, reason, involved object, note, and reporting controller. `repeats` counts hidden informer callbacks. The evidence identity is workspace, cluster, and Event UID, matched by exact note attributes rather than search rank. `ResourceVersion` is stored as an opaque token and is not ordered. `Event.Series.Count` is the only count that can add an occurrence, and only when it is strictly greater than the count already stored for that UID. A lower count is stale and does not change the stored count or the resource version. The service incident is workspace, cluster, catalog service, reason, and involved kind, namespace, and name. The note is not part of that key.

Human ids remain `iss-N` and restart at `iss-1`. Every persisted issue note also carries `process` and `issue_ref=<process>/<id>`. Two processes can both have `iss-1` and their notes do not match. The store is process memory: at most 1024 issues, 32 occurrences each with the first kept, 256 visible event rows, and 4096 remembered series highs. The attempted-write ledger holds 4096 keys. A failed write stays for the life of the process. A stored key can be evicted, and the next delivery checks the session map before it writes. The dedup ledger stays capped at `--dedup-max-keys` (default 10000).

The MCP server on the existing Streamable HTTP listener now serves `get_version`, `get_issues`, `get_events`, and `get_services`. `get_health` is still unknown. Filters accept status, service, severity, tier, blast, workspace, cluster, and RFC3339 bounds. Relative durations are rejected. Limit defaults to 50 and cannot exceed 100. Unknown tier and unknown blast are omitted and are excluded by those filters. `calls` are returned as `downstream` and `called_by` as `upstream`.

### Observed result

`go test -count=1 ./...`, `go vet ./...`, and `make build` exited 0. `go test -race -count=1` on the analyzer, issue, MCP, controller, xray, config, and `cmd/alwayson` packages exited 0. `make test` does not include `-tags live`.

```text
ok  	github.com/dstekanov/alwayson-learn/cmd/alwayson	1.374s
ok  	github.com/dstekanov/alwayson-learn/internal/analyzer	1.758s
ok  	github.com/dstekanov/alwayson-learn/internal/config	0.864s
ok  	github.com/dstekanov/alwayson-learn/internal/controller	2.651s
ok  	github.com/dstekanov/alwayson-learn/internal/issue	1.336s
ok  	github.com/dstekanov/alwayson-learn/internal/kube	1.710s
ok  	github.com/dstekanov/alwayson-learn/internal/logger	1.810s
ok  	github.com/dstekanov/alwayson-learn/internal/mcp/client	2.073s
ok  	github.com/dstekanov/alwayson-learn/internal/mcp/server	2.295s
ok  	github.com/dstekanov/alwayson-learn/internal/xray	2.462s
go build -trimpath -o bin/alwayson ./cmd/alwayson
```

Live proof, with the existing kind context and the existing X-Ray and embedder. kubectl's current context was `docker-desktop` before and after. No cluster was created or deleted. Ports 18085, 18086, 18090, and 18091 were still listening afterward. The four events were deleted. `events.events.k8s.io` in `alwayson-learn` was empty at the end.

```bash
ALWAYSON_XRAY_URL=http://127.0.0.1:18086/mcp \
  go test -tags live -count=1 -timeout 6m -v ./internal/analyzer -run 'TestLive'
```

`TestLiveIssuePipeline` connected to `https://127.0.0.1:62961` as `kind-alwayson-learn`, process `68d4b03e41cda1b06da72fb733bfd3c8`, MCP `http://127.0.0.1:54366/mcp`, X-Ray `http://127.0.0.1:18086/mcp`. This apiserver rejects `series.count` below 2, so the first count was 2.

`p05-high-a` on Pod `web-0`, reason `LearnHigh`, series 2, then 4 inside the 3s dedup window, then back to 2. The issue stayed at two occurrences and series 4. `get_events` shows `series_count` 4 and `suppressed_callbacks` 1 for that UID. The resource versions recorded with those counts are `115319` and `115320`. They were not parsed as numbers. `p05-high-b` is a second UID and a different note, so dedup logged it, and the same issue appended a third occurrence. `p05-web` on Pod `web` (blast 0.2) opened `iss-2`. `p05-pay` on Pod `payments` (blast 0.1) was `remembered` and did not open an issue.

`get_issues` with `limit=1` returned `total` 2 and `next_offset` 1. The first page was `68d4b03e41cda1b06da72fb733bfd3c8/iss-1`, service `web-0`, severity `warning`, `event_count` 3, `series_count` 4, blast `0.4`, memory `stored`. The second page was `iss-2`, service `web`, blast `0.2`, and had no `next_offset`. `get_services` for `web-0` returned downstream `payments` and `open_issue_count` 1. `payments` returned blast `0.1`, upstream `web-0`, and `open_issue_count` 0.

`TestLiveThresholdExperiment` used the same catalog and `--threshold-critical=0.4`. Process `d407a63e870d6db354faefb6f4be8ce0` opened its own `iss-1` at `critical` for `web-0`. That ref is not the ref from the first process.

### Code path

A logged Warning or a dedup summary reaches `Controller.notify`. `HandleWarning` only enqueues. The analyzer goroutine calls `Discover`, then `Lookup`. A missing node, or a node whose name is not the involved name, is `unknown_service`. A node with no usable blast is `unknown_blast`. Both can write one fact note and do not open an issue. A known blast below 0.2 writes the fact note and stops. At or above 0.2, `rememberFact` either finds the exact `type=event` note for this workspace, cluster, and UID, or calls `RememberOnce` once. `OpenOrAppend` runs after that attempt, including when the attempt failed. The first occurrence of a UID then writes one issue note whose attrs include `process` and `issue_ref`. A later higher series count appends an occurrence and does not write another fact note or another issue note.

### Experiment

The live test above is the experiment. To repeat the threshold change against a new event without rebuilding the catalog:

```bash
./bin/alwayson \
  --context=kind-alwayson-learn \
  --namespace=alwayson-learn \
  --mcp-listen=127.0.0.1:0 \
  --mcp-server=xray=http://127.0.0.1:18086/mcp \
  --xray-map=catalog \
  --xray-memory-map=session \
  --threshold-warning=0.2 \
  --threshold-critical=0.4 \
  --dedup-window=15s \
  --log-format=console --log-level=info
```

Create one `events.k8s.io/v1` Warning whose `regarding.name` is `web-0` and whose `series.count` is at least 2. Blast 0.4 then opens at `critical`. The same event with `--threshold-critical=0.5` opens at `warning`. Delete the Event afterward. Do not restart the processes on ports 18085, 18086, 18090, or 18091.

### Limitations

- The issue store, event log, and attempted-write ledger are process memory. A restart mints a new process id and starts again at `iss-1`. Old session notes remain until the 7-day TTL. This slice does not call `forget` and does not adopt an old `iss-1`.
- A failed `remember` is not retried in this process. A failed existence check is not a write, so a later delivery may read again. If the attempted-write ledger is full of failures, further notes are skipped and a verified issue still opens with `memory=degraded`.
- `web-0` does not resolve to `web`. There is no pod-hash stripping and no semantic service search.
- Blast, team, and tier are not attributes of the fact note or the issue note. They stay on the ingest record and in the MCP view when the catalog supplied them.
- `get_services` lists nodes this process has resolved. It does not refresh from X-Ray and it does not list the whole catalog.
- Time filters are RFC3339. `15m`, a calendar date, and a timezone are rejected. Page size cannot exceed 100.
- This Kubernetes 1.37 apiserver rejects an Event whose `series.count` is below 2. The live stale case was therefore 4 followed by 2.
- After SIGINT, an in-flight X-Ray call returns and queued warnings are dropped. Dedup shutdown summaries that arrive after cancel do not open issues.
- No Gemini call, no reflection, no close, and no merge. There is no commit.

### Next step

Stop. Prompt 06 is the Gemini decision model. It needs its own approval.

## Prompt 06 — Gemini decision model

Date: 2026-12-05

### Checkpoint

Prompt 00–05 had no commit. Before this slice, one local commit recorded that tree:

| Item | Recorded value |
|---|---|
| Commit | `8be383e573d82096020f0dc98999dce5685c3681` |
| Subject | Record prompts 00-05 before the Gemini decision slice. |
| Files | 47 paths: source, tests, `docs/build-log.md`, `go.mod`, `go.sum`, `testdata/xray/catalog.json`, and the agent instructions |
| Excluded | `bin/alwayson`, `bin/xray`, `.xray-learn/` (model file and graph snapshots) |
| Remote | none |

The staged diff was reviewed. The only token-like text is the kube test fixture `token: fake` in `internal/kube/client_test.go`, aimed at `https://alpha.example:6443` and `https://beta.example:6443`. No `.env`, pem, kubeconfig file, model file, or lab snapshot was staged. `git config` was not changed. The commit author was supplied for that command from the identity already present on the reference clone's history. No push.

The reference clone remains `62aaf8a03bf51bdeebd91e55744934779d35d4ca`. `agent-engineering-from-scratch ` was not modified.

### Decision

`gemini-decision-1` is called only through the Decisions API, `POST /v1beta/decisions`, as one choice question whose options are `info`, `warning`, and `critical`. The client is `google.golang.org/genai` v1.79.1's interactions client. `genai.NewClient` is not used. That constructor reads `GEMINI_API_KEY`, `GOOGLE_GEMINI_BASE_URL`, and `GOOGLE_GENAI_USE_VERTEXAI`, and it can select Vertex application-default credentials. This process pins `https://generativelanguage.googleapis.com/`, API version `v1beta`, and an API key passed by the caller. Redirects are refused. SDK retries are set to strategy `none`, so a 500 is one request.

The model call is on a second goroutine with a queue of 32. Ingest still opens the issue before that call. `StartingSeverity` is the blast-threshold rank and is not overwritten. `ApplyDecision` writes only when the issue generation is still the generation that was queued and no decision has been recorded. A new occurrence increments generation and does not enqueue another decision. A result for an older generation is logged as `stale` and does not change severity.

The payload is the struct `DecisionInput`: generation, workspace, service name, team, tier when known, upstream, downstream, reason, involved object, bounded event reason/note/count, and up to eight history rows. A history row is `issue_ref`, `reason`, `object`, and `when` from another issue in this process. It is not an x-ray note body. Derived issue notes and recalled prose are not fields of the struct, so they are not removed by a regular expression. The payload is not logged at any level.

`probability` is `probabilities[choice]`. `confidence` is the provider's confidence. Both must be present, finite, and inside `[0, 1]`. The three probability keys must be exactly the closed set, the values must sum to 1 within 0.001, the choice must be the highest probability with alphabetical tie-break, and confidence must match the selected probability within 0.000001. A missing number stays missing. It is not stored as 0, and confidence is not copied into probability. The local reason, only after that validation, is `selected choice <choice>`. Usage counters are copied only when the response includes them.

Before the call, the process reserves one request and a conservative token estimate (`len(json)/2 + 400`, capped at 8192) against a budget of 32 requests and 50000 input tokens. A failed call and a response with no usage keep that reservation. The visible severity stays at the starting rank when the client is off, the auth mode is not `apikey`, the key is empty, the queue is full, the budget is exhausted, the call times out or is cancelled, or the response is invalid. `issue.Clamp` then allows the stored rank to move by at most one step.

`--gemini` defaults off and does not read `GEMINI_API_KEY`. `--gemini-auth` defaults to `apikey`. `adc` and `auto` record `decisions unavailable` and do not construct a client. `--decisions-severity` defaults on but has no effect until `--gemini` is on. `--decision-model` accepts only `gemini-decision-1`. `--decision-timeout` defaults to 20s.

No Flash-Lite, reflection, chat, or live call was added.

### Observed result

`go test -count=1 ./...`, `go vet ./...`, and `make build` exited 0. `go test -race -count=1` on gemini, analyzer, issue, config, MCP server, and `cmd/alwayson` exited 0. `make test` does not include `-tags live` and does not call Gemini.

```text
ok  	github.com/dstekanov/alwayson-learn/cmd/alwayson	2.283s
ok  	github.com/dstekanov/alwayson-learn/internal/analyzer	2.053s
ok  	github.com/dstekanov/alwayson-learn/internal/config	0.703s
ok  	github.com/dstekanov/alwayson-learn/internal/controller	3.841s
ok  	github.com/dstekanov/alwayson-learn/internal/gemini	1.127s
ok  	github.com/dstekanov/alwayson-learn/internal/issue	0.562s
ok  	github.com/dstekanov/alwayson-learn/internal/kube	1.591s
ok  	github.com/dstekanov/alwayson-learn/internal/logger	1.686s
ok  	github.com/dstekanov/alwayson-learn/internal/mcp/client	1.925s
ok  	github.com/dstekanov/alwayson-learn/internal/mcp/server	2.111s
ok  	github.com/dstekanov/alwayson-learn/internal/xray	2.657s
```

The loopback transport test recorded one `POST /v1beta/decisions` for a warning choice. `probability` and `confidence` were both 0.81 and did not share storage. A 500 was one request. A response with no `usage` object left the token pointers nil. A missing probability, a missing confidence, a confidence of 0.2 against a selected probability of 0.81, and the alias `warn` were rejected with empty scores. An equal 0.4 tie between `info` and `warning` accepted only `info`. A redirect was not followed. With `GEMINI_API_KEY=env-secret-key`, `GOOGLE_GEMINI_BASE_URL=http://127.0.0.1:1`, and `GOOGLE_GENAI_USE_VERTEXAI=true` set in the test process, the request still used the literal test key and the httptest host. The log did not contain the key or the payload.

Analyzer tests, with trace logging enabled, covered a disabled client, a critical start clamped to warning when the fake choice was `info`, a timeout, an invalid choice, a one-request budget, a one-token budget, a failed request counted against the next issue, a recall blocked on the decision goroutine while a second issue still opened, a generation mismatch that dropped `critical`, a full queue, cancellation, and an append that did not call the decider again. The trace log did not contain the event note `payload-must-stay-out-of-logs`.

Live run on the existing kind cluster and the existing X-Ray at `127.0.0.1:18086`. kubectl's current context was `docker-desktop` before and after. No cluster was created or deleted. The events were deleted. `events.events.k8s.io` in `alwayson-learn` was empty at the end.

```bash
ALWAYSON_XRAY_URL=http://127.0.0.1:18086/mcp \
  go test -tags live -count=1 -timeout 6m -v ./internal/analyzer -run 'TestLive'
```

`TestLiveIssuePipeline` and `TestLiveThresholdExperiment` passed again. With `--gemini` off, `get_issues` now includes `"decision":{"fallback":"gemini disabled","generation":1,"state":"fallback"}`. Severity stayed the blast rank: `web-0` warning, `web` warning, `payments` remembered only.

`TestLiveFakeDecisionDoesNotCallGemini` used a deterministic fake, not the network. Process `21a195abc8743286156650c9c75a10b2`. Event `p06-fake` on `web-0`, series 2 then 4. `get_issues` showed `starting_severity` `warning`, `severity` `critical`, and `decision.verdict` `critical` with probability and confidence both 0.81. The decider was called once. The log had no `generativelanguage.googleapis.com` line. This is local pipeline acceptance. It is not live model acceptance.

Real Gemini remains blocked. No API key was read from the user environment, and no request was sent to Google. The proposed smoke, still waiting for a separate approval, is at most two billed requests and a $0.05 ceiling. At the published paid price of $0.10 per 1M input tokens, the local input cap is far under that ceiling. A fake or loopback response is not a substitute for that approval.

### Code path

A created issue is stored with `Generation` 1 and `Severity` equal to `StartingSeverity`. `offerDecision` either records the fallback immediately or enqueues `{id, generation}`. The decision goroutine re-reads the issue, loads typed history, builds `DecisionInput`, reserves budget, and calls `Decide` with a 20s context. `ApplyDecision` holds the store mutex and writes the clamped severity only for that generation. `get_issues` adds a `decision` object beside the existing `severity` and `starting_severity` fields. Blast radius stays on the issue view and stays out of the decision object.

### Experiment

The timeout and the clamp are the demonstration that the model is not the source of truth. From this directory:

```bash
go test -count=1 -v ./internal/analyzer -run 'TestFakeDecisionClampsAndLeavesStartingSeverity|TestTimeoutMalformedAndBudgetLeaveTheIssueOpen/timeout'
```

The clamp test starts from blast 0.5, so the starting rank is `critical`. The fake choice is `info`. The stored severity is `warning`, and `StartingSeverity` is still `critical`. Change `scored(issue.Info, 0.7, 0.4)` to `scored(issue.Critical, 0.7, 0.7)` and the stored severity becomes `critical` as well, while the starting field stays `critical`. The timeout subtest never receives a choice, and both ranks stay `warning`.

To see the same split on the local cluster without a Gemini call, leave `--gemini` off:

```bash
./bin/alwayson \
  --context=kind-alwayson-learn \
  --namespace=alwayson-learn \
  --mcp-listen=127.0.0.1:0 \
  --mcp-server=xray=http://127.0.0.1:18086/mcp \
  --xray-map=catalog \
  --xray-memory-map=session \
  --log-format=console --log-level=info
```

Create one Warning whose `regarding.name` is `web-0` and whose `series.count` is at least 2. `get_issues` shows `severity` and `starting_severity` both `warning`, and `decision.state` `fallback`. Delete the Event afterward. Do not pass `--gemini` until the live model approval names the key, the account, the endpoint, the synthetic event, and the $0.05 ceiling.

### Limitations

- The issue store is still process memory. A restart mints a new process id and starts again at `iss-1`. A decision is not reloaded from x-ray.
- History is other open issues in this process. X-Ray `recall` is not a decision input. A note that says `Starting severity is warning` can still be stored for a person; it is not copied into `DecisionInput`.
- An append while a decision is in flight drops that result. The issue keeps the starting rank for the rest of the process, because append does not ask again.
- With `--gemini` off, every new issue records `decision.state=fallback` and `fallback=gemini disabled`. The visible rank does not change.
- `go.mod` requires `google.golang.org/genai v1.79.1`. `go mod tidy` did not keep the Vertex ADC libraries, because this slice does not call `genai.NewClient`.
- The live model call, the credential, and the spend are not accepted yet. Loopback and fake results do not prove a Google response.
- No reflection, no close, and no merge. Prompt 06 is not committed.

### Next step

Stop. Prompt 07 is the reflection loop. It needs its own approval. A real `gemini-decision-1` call also needs its own approval.

## Prompt 06B — Live Gemini decision verification

Date: 2026-12-05

### Decision

The owner approved one smoke on an authorized account, with synthetic lab data, at most two `gemini-decision-1` requests, and a $0.05 ceiling. The credential was present in the local `.env` file. Its value was not printed. The file is gitignored.

Before the call, the current Decisions API page was read again. A choice answer returns `choice`, `probabilities`, and `confidence` as separate fields. The docs define confidence as the probability of the top outcome, and the pinned SDK comment says the same thing (`p_max`). They do not say the server rejects a response, or that a client must discard the choice, when the two encoded numbers are not identical. The parser no longer returns `ErrInconsistent` for that difference. Both numbers are still stored separately, and both must be present and inside `[0, 1]`. The closed set, the alphabetical tie-break, and the sum-to-1 check stay.

Retries stayed off. The process used the pinned Developer API origin and `models/gemini-decision-1`. No other model was called.

### Observed result

One process, context argument `kind-alwayson-learn`, namespace `alwayson-learn`, X-Ray `127.0.0.1:18086`. kubectl's current context was `docker-desktop` before and after. One synthetic Warning, `p06b-smoke`, reason `LearnDecision`, involved Pod `web-0`, series 2, then series 4. The event was deleted. The namespace's `events.events.k8s.io` list was empty afterward. The listener on `127.0.0.1:18106` was gone.

The provider call logged:

| Field | Value |
|---|---|
| Model | `models/gemini-decision-1` |
| HTTP attempts | 1 |
| Input tokens | 242 |
| Output tokens | 0 |
| Client latency | 290.6 ms |
| Analyzer latency | 290 ms |
| Estimated cost | 242 / 1,000,000 × $0.10 = $0.0000242 |

`StartingSeverity` was `warning` (catalog blast 0.4, thresholds 0.2 and 0.5). The model verdict was `info`. `Clamp` did not pull it back: `info` is one rank below `warning`, so the stored severity is `info` and the log says `clamp` false. Probability and confidence were both `0.6207479139967257` in this response. They were recorded as separate fields.

`get_issues` for process `9753e950f9f65969d409f12f07294eda`:

| Field | Value |
|---|---|
| `issue_ref` | `9753e950f9f65969d409f12f07294eda/iss-1` |
| `service` | `web-0` |
| `starting_severity` | `warning` |
| `severity` | `info` |
| `decision.state` | `applied` |
| `decision.generation` | 1 |
| `decision.verdict` | `info` |
| `decision.model` | `models/gemini-decision-1` |
| `decision.probability` | `0.6207479139967257` |
| `decision.confidence` | `0.6207479139967257` |
| `event_count` | 2 |
| `series_count` | 4 |

The series update from 2 to 4 appended a second occurrence at `2026-12-05T23:37:46Z`. The Gemini client logged one `decisions` line, at `17:37:44`, and no second one. The append did not call the model.

`go test -count=1 ./...` and `go vet ./...` exited 0 after the confidence-check change. Those tests do not call Google.

```text
ok  	github.com/dstekanov/alwayson-learn/cmd/alwayson	2.466s
ok  	github.com/dstekanov/alwayson-learn/internal/analyzer	1.640s
ok  	github.com/dstekanov/alwayson-learn/internal/config	1.742s
ok  	github.com/dstekanov/alwayson-learn/internal/controller	2.380s
ok  	github.com/dstekanov/alwayson-learn/internal/gemini	1.809s
ok  	github.com/dstekanov/alwayson-learn/internal/issue	1.088s
ok  	github.com/dstekanov/alwayson-learn/internal/kube	0.698s
ok  	github.com/dstekanov/alwayson-learn/internal/logger	1.905s
ok  	github.com/dstekanov/alwayson-learn/internal/mcp/client	2.325s
ok  	github.com/dstekanov/alwayson-learn/internal/mcp/server	2.526s
ok  	github.com/dstekanov/alwayson-learn/internal/xray	2.110s
```

### Code path

The Warning was deduplicated, resolved to catalog service `web-0`, remembered, and opened at `warning`. The decision worker sent one choice question. The response selected `info`. `Clamp(warning, info)` is `info`. `ApplyDecision` wrote that rank for generation 1 and left `StartingSeverity` at `warning`. The later series count of 4 incremented the generation and did not enqueue another decision.

### Limitations

- This smoke was one request. The approved ceiling was two requests and $0.05. Spend on the published input price was a fraction of a cent. Total tokens were not on the success log; input and output tokens were.
- In this particular response, probability and confidence were the same number. The client now keeps them when they differ, as long as each is inside `[0, 1]`.
- The request body was not copied into the log or into this record.
- No reflection and no Prompt 07.

### Next step

Stop. Prompt 07 needs its own approval.

