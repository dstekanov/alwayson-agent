# Shop demo runbook

Tested on 2026-12-06 from this repository. kubectl's current context stayed `docker-desktop`. Every cluster command uses `--context kind-alwayson-learn`.

The demo X-Ray is a second snapshot server. It does not replace the server on `127.0.0.1:18086`, and it does not import notes into SQLite. Ports `18085`, `18090`, `18095`, `18100`, and `18102` belong to another lab and stay untouched.

## This run

| Piece | Value |
|---|---|
| kind | v0.33.0, cluster `alwayson-learn`, node `kindest/node:v1.37.0` |
| Kubernetes | server v1.37.0, client v1.37.3, API `https://127.0.0.1:62961` |
| Embeddings | `llama-server` 0.9.0, PID 49764, `127.0.0.1:18091`, alias `nomic-embed-text` |
| Original X-Ray at demo time | `bin/xray graph serve-snapshots`, PID 18600, `127.0.0.1:18086`, maps `.xray-learn/maps/` |
| Demo X-Ray at demo time | PID 75026, `127.0.0.1:18087`, maps `.xray-learn/demo-maps/` |
| X-Ray binary at demo time | `bin/xray`, `graph version` prints `dev`, source `71259c04be9cc7657409224867ebe07da906fcaa` |
| Kubernetes MCP | v0.1.3, PID 17032, `127.0.0.1:18097` |
| GitHub MCP | 2.3.0, PID 17012, `127.0.0.1:18096` |
| Demo agent | PID 76565, `http://127.0.0.1:18114/` |
| Existing agents left running | PIDs 22739, 13514, 25475 on `18110`, `18111`, `18113` |

Those X-Ray PIDs are the demo-day processes. Prompt 18 replaced both listeners. The processes now on those ports are in the next section. Do not signal PID 18600 or 75026.

`./bin/xray graph version` prints `dev` because that binary was built without a version ldflag. The module string recorded when it was built is `v2.0.0-20261111134130-71259c04be9c`. `bin/xray` is the rollback binary. The listeners use `bin/xray-v2.12.0`.

## Current X-Ray after Prompt 18

Checked 2026-12-06 14:31 `-06:00`. kubectl's current context was `docker-desktop`. Both listeners are `bin/xray-v2.12.0` (`graph version` prints `v2.12.0`, commit `1173cbb7335e6eeb4a2896a3ba600f87d33a53d5`). SHA-256 `bd5f5f032b927d1c686f847626d6bc829d9d0d9516afd9555d3d642b4550c1f4`. There is no `-store-path` and no `-store`. Notes stay in the snapshot files of the working copy.

| Port | PID | Snapshot directory |
|---|---|---|
| `127.0.0.1:18086` | 82668 | `.xray-learn/v212-run/maps` |
| `127.0.0.1:18087` | 81829 | `.xray-learn/v212-run/demo-maps` |

The original directories `.xray-learn/maps` and `.xray-learn/demo-maps` are not open by either process. Quiesced copies are in `.xray-learn/backup-v212-20261206/`. The agents on `18110` (PID 22739) and `18114` (PID 28198) were not restarted.

To start the demo listener again, use the working copy and the v2.12.0 binary. Do not point `bin/xray` and `bin/xray-v2.12.0` at the same directory.

```bash
./bin/xray-v2.12.0 graph serve-snapshots \
  -snapshot-dir .xray-learn/v212-run/demo-maps -writable \
  -memory-map session -memory-ttl 7d -skills-map= \
  -addr 127.0.0.1:18087 \
  -embedding-endpoint http://127.0.0.1:18091 \
  -embedding-model nomic-embed-text -embedding-dims 256 \
  -embedding-max-input-chars 8192 -embedding-max-input-tokens 2048
```

The course listener is the same command with `-snapshot-dir .xray-learn/v212-run/maps` and `-addr 127.0.0.1:18086`.

Rollback keeps the post-cutover notes. `SIGTERM` the v2.12.0 pid, then start `./bin/xray` with the original directory (`.xray-learn/maps` or `.xray-learn/demo-maps`). Notes written after the cutover are only in `.xray-learn/v212-run/`. Leave that directory in place. The two notes from this upgrade are `session//memory/20261206T202925.404Z-p18-cutover-18086.md::20261206T202925.404Z-p18-cutover-18086` and `session//memory/20261206T202738.849Z-p18-cutover-18087.md::20261206T202738.849Z-p18-cutover-18087`. Copying a working file back over the original is a separate choice; the rollback command above does not do it.

## Prerequisites

- Docker, with the kind node container running.
- `kind` v0.33.0 and `kubectl` that can reach context `kind-alwayson-learn`.
- `llama-server` 0.9.0 on `PATH` (`/opt/homebrew/bin/llama-server` in this run).
- `bin/xray` and `bin/alwayson` from this repo (`make build` for the agent).
- `GEMINI_API_KEY` in the environment of the agent. A GitHub server also needs `GITHUB_PERSONAL_ACCESS_TOKEN` in that same environment. The MCP server process having the token is not enough: the first demo start without it logged `github mcp bearer is unset` and `initialize` returned Unauthorized.
- The model file `.xray-learn/models/nomic-embed-text-v1.5.Q8_0.gguf` (146146432 bytes, SHA-256 `3e24342164b3d94991ba9692fdc0dd08e3fd7362e0aacc396a9a5c54a544c3b7`).

## 1. Cluster

Reuse the cluster when it is already listed:

```bash
kind get clusters
kubectl config current-context
kubectl --context kind-alwayson-learn get --raw=/readyz
```

This run printed `alwayson-learn`, `docker-desktop`, and `ok`.

Create it only when `kind get clusters` does not list `alwayson-learn`:

```bash
kind create cluster --name alwayson-learn
```

That command creates context `kind-alwayson-learn`. It does not switch kubectl's current context. `docker-desktop` is not the learning cluster.

## 2. Workloads

From the repo root. Apply the YAML files by name. `deploy/shop/catalog.json` is the X-Ray catalog, not a Kubernetes object.

```bash
kubectl --context kind-alwayson-learn apply \
  -f deploy/shop/namespace.yaml \
  -f deploy/shop/postgres.yaml \
  -f deploy/shop/backend.yaml \
  -f deploy/shop/frontend.yaml
kubectl --context kind-alwayson-learn -n shop rollout status statefulset/shop-postgres --timeout=180s
kubectl --context kind-alwayson-learn -n shop rollout status statefulset/shop-backend --timeout=180s
kubectl --context kind-alwayson-learn -n shop rollout status statefulset/shop-frontend --timeout=180s
```

Images: `postgres:16-alpine` and `nginx:1.27-alpine`. Postgres uses `POSTGRES_HOST_AUTH_METHOD=trust` and a ClusterIP Service. The port is not published on the host.

Startup dependency and runtime calls are different:

- `shop-postgres-0` is the only process that accepts PostgreSQL connections.
- `shop-backend-0` has an init container, `wait-for-postgres`, that runs `pg_isready -h shop-postgres -p 5432` and exits. The main container is nginx. After Ready, `/proc/net/tcp` in that container had no socket on port 5432. Its page says it does not open a database connection.
- `shop-frontend-0` has an init container that waits until `http://shop-backend/` answers. The main nginx proxies HTTP to `shop-backend`. It does not contact PostgreSQL.

Checked while all three pods were Ready:

```bash
kubectl --context kind-alwayson-learn -n shop exec shop-frontend-0 -c shop-frontend -- wget -q -O - http://127.0.0.1/
```

The body was the backend page. The backend init container had terminated `Completed` with exit 0.

The first start also recorded Warning `Unhealthy` events from readiness probes. Those objects were deleted before the agent started, so the image-pull Warning would be the incident under test:

```bash
kubectl --context kind-alwayson-learn -n shop delete events.events.k8s.io --field-selector type=Warning
```

On this run the replacement of `shop-frontend-0` still emitted one new `Unhealthy` event, and the agent opened `iss-1` for it before the pull failure.

## 3. Embeddings

Leave the existing server in place when `127.0.0.1:18091` is already listening. This run did. PID 49764:

```bash
llama-server --host 127.0.0.1 --port 18091 --embeddings \
  --ctx-size 2048 --ubatch-size 2048 --parallel 1 \
  --model .xray-learn/models/nomic-embed-text-v1.5.Q8_0.gguf \
  --alias nomic-embed-text --no-webui
```

`GET http://127.0.0.1:18091/v1/models` listed `nomic-embed-text`. Do not use port `18090`.

## 4. Service map

Back up the original snapshots, then build the shop catalog only in the demo directory. The copy is the last file `remember` flushed to disk. The server on `18086` was not stopped, so it was not asked to flush again. After the demo, both original files still had these SHA-256 values:

```text
e79809d9a60908fb46baa20a2276d89bb97aea5bc2a1edd958510e1e60b651e9  .xray-learn/maps/catalog.graph.gob.gz
3d1759eae500deb4c3bf623035c17a33e08e346aa800ed048d32d3a371034647  .xray-learn/maps/session.graph.gob.gz
```

`testdata/xray/catalog.json` stayed `f6a24a21671ae22e3ffac2e01a4532cb039e884ccf5cc378653b4b9274b98ea7`.

```bash
stamp=20261206T175900
mkdir -p ".xray-learn/backup-${stamp}" .xray-learn/demo-maps
cp -p .xray-learn/maps/catalog.graph.gob.gz ".xray-learn/backup-${stamp}/"
cp -p .xray-learn/maps/session.graph.gob.gz ".xray-learn/backup-${stamp}/"
cp -p .xray-learn/maps/session.graph.gob.gz .xray-learn/demo-maps/session.graph.gob.gz

./bin/xray graph servicemap \
  -in deploy/shop/catalog.json -label catalog \
  -snapshot-dir .xray-learn/demo-maps \
  -summary "alwayson-learn demo: shop-frontend-0, shop-backend-0, shop-postgres-0, plus the learning web-0, web, and payments entries" \
  -embedding-endpoint http://127.0.0.1:18091 \
  -embedding-model nomic-embed-text -embedding-dims 256 \
  -embedding-max-input-chars 8192 -embedding-max-input-tokens 2048
```

The build wrote 6 nodes and 3 edges. Names match the Pod objects the kubelet puts on a Warning: `shop-frontend-0` calls `shop-backend-0`, which calls `shop-postgres-0`. Tiers and blast radius:

| Pod | Tier | Blast | Opens |
|---|---|---|---|
| `shop-frontend-0` | 3 | 0.30 | warning (`--threshold-warning` 0.2) |
| `shop-backend-0` | 2 | 0.45 | warning, below critical 0.5 |
| `shop-postgres-0` | 1 | 0.80 | critical |

The learning entries `web-0`, `payments`, and `web` are in the same file so the demo catalog still contains them. `testdata/xray/catalog.json` is unchanged, and the agents on `18110`, `18111`, and `18113` still read that file.

## 5. Demo X-Ray

The command below is the demo-day start. The listener now running is `bin/xray-v2.12.0` with `-snapshot-dir .xray-learn/v212-run/demo-maps`. Starting this older command while that process is up would put two writers on `.xray-learn/demo-maps` only if the port were free and the directory were the live one; do not start it against a directory another process already has open.

```bash
./bin/xray graph serve-snapshots \
  -snapshot-dir .xray-learn/demo-maps -writable \
  -memory-map session -memory-ttl 7d -skills-map= \
  -addr 127.0.0.1:18087 \
  -embedding-endpoint http://127.0.0.1:18091 \
  -embedding-model nomic-embed-text -embedding-dims 256 \
  -embedding-max-input-chars 8192 -embedding-max-input-tokens 2048
```

Log from this run: `/tmp/alwayson-learn-demo/xray.log`. It registered catalog 6 nodes and 3 edges, session 271 nodes copied from the backup, `remember=true`, `writable=true`. `GET /healthz` and `GET /ui` returned 200. `GET /node?qn=catalog//catalog.catalog.json::shop-frontend-0` returned tier 3 and blast 0.30.

There is no `-store-path`. Notes stay in `session.graph.gob.gz` in the demo directory. New notes from this incident grew that file from 219836 bytes to 258702 bytes. The original session file stayed 219836 bytes.

## 6. MCP

Both servers were already listening and were not restarted.

Kubernetes, from the earlier lab setup:

```text
kubernetes-mcp-server v0.1.3 --config /tmp/alwayson-learn-mcp/k8s.toml
read_only = true, toolsets = ["core"], bind_address = 127.0.0.1, port = 18097
kubeconfig contains only context kind-alwayson-learn
Secret is denied
```

GitHub:

```text
github-mcp-server http --read-only --listen-host 127.0.0.1 --port 18096 --toolsets repos,git
```

The demo agent listed 14 read-only tools on each. Kubernetes protocol `2025-11-25`. GitHub protocol `2026-07-28`.

## 7. Always-on

```bash
export GEMINI_API_KEY
export GITHUB_PERSONAL_ACCESS_TOKEN
./bin/alwayson \
  --context kind-alwayson-learn \
  --namespace shop \
  --mcp-listen 127.0.0.1:18114 \
  --mcp-server=xray=http://127.0.0.1:18087/mcp \
  --mcp-server=k8s=http://127.0.0.1:18097/mcp \
  --mcp-server=github=http://127.0.0.1:18096/mcp \
  --mcp-allow-tools=k8s=pods_list_in_namespace,namespaces_list,resources_list,events_list \
  --mcp-allow-tools=github=get_latest_release,list_releases,get_file_contents,get_release_by_tag,search_code \
  --mcp-github-owner=agent-substrate \
  --mcp-github-owner=triageagent-dev \
  --catalog-file deploy/shop/catalog.json \
  --xray-map=catalog \
  --gemini \
  --reflection \
  --reflection-model=gemini-3-flash-preview \
  --reflection-prompt-seed=docs/reflection-system-prompt.md \
  --reflection-start-delay=1m \
  --chat-prompt-seed=docs/chat-system-prompt.md \
  --log-format json \
  --log-level info
```

Log: `/tmp/alwayson-learn-demo/alwayson.log`. Wait until it contains `event cache synced`. The log from this run does not contain the API key or the GitHub token.

The reflection prompt was already in the copied session map, version `p07-1`, so the seed did not write. The chat prompt `p10-1` was the same. One warning on start: `usage search page is full`, so usage counters began in memory. That comes from the copied session notes. It did not block the incident.

## 8. UIs

- Always-on: `http://127.0.0.1:18114/`
- X-Ray catalog: `http://127.0.0.1:18087/ui`

This run opened both. The agent page showed `2 warning open · reviewed` and issues `iss-1` and `iss-2` for `shop-frontend-0`. `/api/graph` returned source `xray` and 6 nodes. The X-Ray page title was `X-Ray — Doc/Code Graph`, with the catalog selected, 6 nodes and 3 edges.

## 9. Image failure

After the cache is synced and the three pods are Ready:

```bash
kubectl --context kind-alwayson-learn -n shop set image \
  statefulset/shop-frontend \
  shop-frontend=example.invalid/shop-frontend:missing
```

The Pod kept the name `shop-frontend-0`. Its image became `example.invalid/shop-frontend:missing`. The kubelet wrote Warning events. The agent log recorded:

| Event | Issue | Memory |
|---|---|---|
| `Unhealthy`, series count 2, readiness connection refused | `iss-1` opened, blast 0.3, starting severity `warning` | `session//memory/20261206T180418.418Z-warning-shop-frontend-0.md::20261206T180418.418Z-warning-shop-frontend-0` |
| `Failed`, pull of `example.invalid/shop-frontend:missing`, DNS `no such host` | `iss-2` opened | `session//memory/20261206T180420.022Z-warning-shop-frontend-0.md::20261206T180420.022Z-warning-shop-frontend-0` |
| `Failed`, `ErrImagePull` | appended to `iss-2` | a second fact note |
| `Failed`, `ImagePullBackOff` | appended to `iss-2` | a third fact note |

`gemini-decision-1` applied verdict `warning` to `iss-1` in 296 ms, 284 input tokens, probability about 0.526. The same model was called for `iss-2` (372 input tokens, 197 ms). A second `Failed` event advanced the issue generation during that call, and the result was logged `fallback=stale`. `iss-2` stayed at the starting severity `warning` with no applied verdict.

Reflection on `gemini-3-flash-preview`, prompt `p07-1`:

| Pass | Trigger | Status | Memory writes | Tokens |
|---|---|---|---|---|
| 12:05:11 | `scheduled`, 2 open issues | `reviewed` | 3 | 22417 input, 1999 output |
| 12:06:04 | `issue_change`, `critical_bypass=true`, issues `iss-1` and `iss-2` | `reviewed` | 0 | 25853 input, 2514 output |

The later summary was: the shop-frontend-0 service is experiencing instability, with open warning issues for both unhealthy pod status and pod failures. Downstream services appear stable.

Chat, model `gemini-3-flash-preview`, called `k8s_resources_list` and `k8s_events_list`, then answered that the pod is trying to run `example.invalid/shop-frontend:missing` and quoted the `Failed`, `ErrImagePull`, `ImagePullBackOff`, and `Unhealthy` notes. 17047 input tokens, 642 output tokens.

```bash
curl -sS -N --max-time 130 http://127.0.0.1:18114/api/chat \
  -H 'content-type: application/json' \
  -d '{"messages":[{"role":"user","text":"shop-frontend-0 is not ready. What image is that pod trying to run, and which Kubernetes warning events explain it?"}]}'
```

## 10. Recovery

```bash
kubectl --context kind-alwayson-learn -n shop set image \
  statefulset/shop-frontend shop-frontend=nginx:1.27-alpine
```

The StatefulSet template changed to `nginx:1.27-alpine`, and its status reported that revision as current, while `shop-frontend-0` kept `example.invalid/shop-frontend:missing`. Deleting the Pod let the controller recreate the same name from the restored template:

```bash
kubectl --context kind-alwayson-learn -n shop delete pod shop-frontend-0
kubectl --context kind-alwayson-learn -n shop rollout status statefulset/shop-frontend --timeout=180s
```

The new pod was Ready, image `nginx:1.27-alpine`, and `wget` inside it returned the backend page again. A startup `Unhealthy` Warning was stored and appended to `iss-1`. `iss-1` and `iss-2` stayed open. This process does not close an issue when the pod becomes Ready.

## 11. Stop and start again

Stop the demo only. Look up the listener and signal that pid. Do not signal PIDs on `18086`, `18091`, `18110`, `18111`, or `18113`.

The demo-day processes were PID 76565 and PID 75026. The demo X-Ray now listening is PID 81829 (`bin/xray-v2.12.0`). The demo agent is PID 28198. Signal the pid that `lsof` reports, not these historical numbers, if they have changed again.

```bash
kill -TERM 76565
kill -TERM 75026
```

`SIGTERM` on the current demo X-Ray flushes `.xray-learn/v212-run/demo-maps/session.graph.gob.gz`. `.xray-learn/demo-maps` is the untouched rollback copy and is not open by that process.

Start again with `bin/xray-v2.12.0` and `-snapshot-dir .xray-learn/v212-run/demo-maps`, as in the current-listener section. Skip `servicemap` unless `deploy/shop/catalog.json` changed. The running server does not reload a catalog snapshot that is replaced on disk.

To rebuild the demo catalog, stop the `18087` process first, then write only the working copy:

```bash
./bin/xray-v2.12.0 graph servicemap \
  -in deploy/shop/catalog.json -label catalog \
  -snapshot-dir .xray-learn/v212-run/demo-maps \
  -summary "alwayson-learn demo: shop-frontend-0, shop-backend-0, shop-postgres-0, plus the learning web-0, web, and payments entries" \
  -embedding-endpoint http://127.0.0.1:18091 \
  -embedding-model nomic-embed-text -embedding-dims 256 \
  -embedding-max-input-chars 8192 -embedding-max-input-tokens 2048
```

Then start `bin/xray-v2.12.0 graph serve-snapshots` on that same directory. Do not run `servicemap` into a directory a live server still has open.

Stopping the whole learning stack is a separate choice. Order: demo agent, demo X-Ray, the agents on `18110`, `18111`, and `18113`, then the course X-Ray on `18086`, then the embedder on `18091`. Both X-Ray processes are `bin/xray-v2.12.0`. Leave the other lab's ports alone. `SIGTERM` is the flush for a snapshot server. `SIGKILL` skips that flush.

## Instructor X-Ray v2.12.0

[v2.12.0](https://github.com/triageagent-dev/x-ray/releases/tag/v2.12.0) was published 2026-12-04. The tag peels to commit `1173cbb7335e6eeb4a2896a3ba600f87d33a53d5`. [docs/graph.md](https://github.com/triageagent-dev/x-ray/blob/v2.12.0/docs/graph.md) at that tag describes four surfaces. Prompt 18 replaced the listeners with that tag. `bin/xray` (commit `71259c04`) is still on disk for rollback and is not the process on `18086` or `18087`.

| Surface | v2.12.0 | This run |
|---|---|---|
| Memory server | `xray` with no `graph` subcommand. `MemoryCell` storage, OAuth unless `--dev`, HTTP `:8080`, MCP `:8083`, bearer required. | Not started. This agent rejects a credential header, so that MCP is not the client it dials. |
| Snapshot server | `xray graph serve-snapshots`, default `127.0.0.1:8085`. `-writable` enables `remember` into the notes map. With no `-store-path` and no `-store`, notes stay in the snapshot files. | The working mode. `bin/xray-v2.12.0` on `127.0.0.1:18086` and `127.0.0.1:18087`. No token on loopback. |
| Tenant endpoint | `/mcp/t/<name>` serves map `mem.<name>`. `/mcp/admin` manages tenants. `-store-path` is the SQLite file. `-store=cells` is the Kubernetes MemoryCell store. `-require-token` turns on bearer auth. | Not passed. These are the next Lab 03 capabilities. This upgrade did not migrate notes. |
| Graph UI | `/ui` on the snapshot server. A browser with `-auth-token-file` signs in at `/login`. The cookie holds a session id. | `/ui` on `18086` and `18087` returned 200 with no token. |

The abox chart at `den-vasyliev/abox` blob `b29cb3beda905af1594107a5eadd5c197cf3ea29` (`releases/xray.yaml`, chart 2.12.0, `-store=cells -require-token`) was not deployed.

Prompt 19, 2026-12-07, adds an opt-in without changing those listeners. `--mcp-trusted-https=name=https://host:port/path` allows that exact URL for the named server. The bearer is the environment variable `MCP_<NAME>_TOKEN`, not a flag and not an argument. TLS hostname verification stays on. A non-loopback URL without that flag is still rejected, and loopback HTTP remains the default. `--reflection-rules` is off unless set. `--reflection-rule` is ignored unless the bool is set. The format is `action|ttl|reason|k=v,k=v`. A rule matches a warning only. A disposable tenant server on `127.0.0.1:18122` used `-require-token` and `/mcp/t/p19a`; it was not the server on `18086` or `18087`.

The agent UI on `18114` is this repository's process, not the X-Ray graph page.

## Usage caps after Prompt 18B

A process built from this tree, with no `--model-limit`, admits at most 20 requests per minute, 200 per hour, and 500 per day, and 200000, 1000000, and 2000000 tokens on those same windows. Voice is 30 minutes per day. Cost per day stays unlimited. `0` on one field removes that cap. The all-unlimited learning profile is:

```bash
--model-limit=default=rpm:0,rph:0,rpd:0,tpm:0,tph:0,tpd:0,vpd:0,cpd:0
```

PID 28198 was not restarted, so `18114` keeps the caps of the binary it is already running. A later restart picks up the new defaults unless this flag is set.

## Experiment

Edit `blast_radius` for `shop-frontend-0` in `deploy/shop/catalog.json`. `SIGTERM` only the process on `18087`, run `servicemap` into `.xray-learn/v212-run/demo-maps`, then start `bin/xray-v2.12.0` on that same directory. Do not write the catalog into `.xray-learn/demo-maps` or `.xray-learn/maps` while those files are the rollback copies. The process on `18086` stays up. Put the blast back to `0.30` afterward if the warning threshold demonstration should stay the same.
