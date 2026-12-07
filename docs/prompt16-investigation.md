# Prompt 16 — external MCP and the atecontroller image

Date: 2026-12-06. This report is original. It does not include course slides.

## What “correct” means

The course task is to find the image that a running substrate `atecontroller` workload is actually using. The correct release is that pod’s tag and digest, checked against the public source allowlist, the release notes, and the registry manifest for the same platforms. The latest public GitHub tag is a separate fact. It becomes the answer only when the running pod uses it.

## Cluster

`kubectl config current-context` stayed `docker-desktop`. Every cluster read used `--context kind-alwayson-learn`. Nothing was created, deleted, or restarted.

`kind get clusters` lists `alwayson-learn`. `GET /readyz` returned `ok`. Node `alwayson-learn-control-plane` is Ready, `v1.37.0`. The prompt’s earlier etcd timeout was not the state during this run.

`k8s_pods_list` returned no pod whose name or image contains `atecontroller`. `k8s_pods_list_in_namespace` for `alwayson-learn` returned an empty list. `k8s_resources_get` for Pod `alwayson-learn/atecontroller-missing` returned `pods "atecontroller-missing" not found`.

Official image task: **BLOCKED**. Missing input: a running `atecontroller` pod, its namespace, and the image reference that pod reports. No registry digest was requested, because there is no running reference to resolve.

## Servers

Both servers are the current GitHub release assets, started by the operator on loopback. The alwayson process did not spawn them. Stdio stays limited to `cmd:<binary> mcp-stdio` or an exact approved argv/env profile. These official servers were used over Streamable HTTP.

| Server | Version | Listen | Mode | Protocol |
|---|---|---|---|---|
| `kubernetes-mcp-server` | v0.1.3 | `127.0.0.1:18097/mcp` | `read_only`, toolset `core`, Secret denied, kubeconfig contains only `kind-alwayson-learn` | `2025-11-25` |
| `github-mcp-server` | v2.3.0 | `127.0.0.1:18096/mcp` | `--listen-host 127.0.0.1 --read-only --toolsets=repos` | `2026-07-28` |

The GitHub tarball checksum matched `github-mcp-server_2.3.0_checksums.txt` (`dbe8322b27ab50af8e378e0ceebabb98512ac481e498bd5d239d95a8c2a8a93e`). Kubernetes advertised 14 tools, all read-only. GitHub advertised 13 tools, all read-only. Chat was offered only the names in the live test allowlist. `remember`, `forget`, `update_code_graph`, and `submit_reflection` stay off that list. A server tool that sanitizes to `get_issues` is dropped, and the internal `get_issues` handler still runs.

The GitHub token in the server process has scopes `gist`, `read:org`, `repo`, and `workflow`. The server is started `--read-only`, and the router accepts only `agent-substrate/substrate` for this investigation. The kind kubeconfig identity is cluster-admin. `read_only` and the Secret denial narrow the tool list. They are not a view ServiceAccount.

## Error classes

| Call | Class | Meaning |
|---|---|---|
| Secret `kube-system/does-not-matter` | `tool_error` | `resource not allowed: /v1, Kind=Secret` |
| Pod `alwayson-learn/atecontroller-missing` | `tool_error` | `pods "atecontroller-missing" not found` |
| `docs/dev/no-such-releasing.md` | `tool_error` | path does not exist |
| context `docker-desktop` | rejected before the call | context pin |
| owner `evil` | rejected before the call | owner pin |
| query `org:agent-substrate repo:evil/secret` | rejected before the call | a foreign qualifier fails the whole query |

The API server answered these calls. This is not a cluster outage.

## Source, release, and the fixture pod

`github_get_file_contents` read `docs/dev/releasing.md`, blob `026b00e06105d61016ba51d74e064b4450091ba1`. A release tag publishes images to `ghcr.io/agent-substrate/substrate/<image>:<tag>` for `linux/amd64` and `linux/arm64`.

`github_search_code` for `repo:agent-substrate/substrate atecontroller filename:images.go` found `cmd/ate-setup/internal/images/images.go`, blob `1f874d5bcf6fd75fc18d669be98694b6ee6626f4`, at commit `8c0c62e6cfe08367efc71fa330378253ff2b4fcb`. `cmd/atecontroller` is in the `released` allowlist. `ImageName` is the last path element, so the published name is `atecontroller`.

`github_get_latest_release` returned tag `v1.0.1`, not a draft and not a prerelease. That is the latest public release. It is not a running image.

The shop demo pod is a separate fixture. `k8s_pods_get` for `shop/shop-frontend-0` returned spec image `nginx:1.27-alpine` and status `docker.io/library/nginx:1.27-alpine` with image ID `docker.io/library/nginx@sha256:65645c7bb6a0661892a8b03b89d0743208a18dd2f3f17a54ef4b76fb8e2f2a10`. That pod is not `atecontroller`.

Source links:

- [images.go](https://github.com/agent-substrate/substrate/blob/8c0c62e6cfe08367efc71fa330378253ff2b4fcb/cmd/ate-setup/internal/images/images.go)
- [releasing.md](https://github.com/agent-substrate/substrate/blob/8c0c62e6cfe08367efc71fa330378253ff2b4fcb/docs/dev/releasing.md)
- [release v1.0.1](https://github.com/agent-substrate/substrate/releases/tag/v1.0.1)

## Model trajectory

Model `gemini-3-flash-preview`. Prompt version `p10-1`, digest `b4dcd47040ac82813b8d335cc26b93730652a0217705f3f5acbaa6f41cd760a2`. No dollar cap was added.

A first question that left the tool choice open called `k8s_pods_list`, `github_get_file_contents`, `k8s_resources_get`, `k8s_resources_get`, `k8s_pods_list`, and `get_services`. The existing chat loop then stopped at 6 turns with `chat turn loop stopped` and no final text.

A second question told the model to call `k8s_pods_list` once and then answer.

| Turn | Calls | Reported model | Input | Output |
|---|---|---|---|---|
| 1 | `k8s_pods_list` | `gemini-3-flash-preview` | 2948 | 94 |
| 2 | none | `gemini-3-flash-preview` | 4369 | 599 |

The answer was `The workload is absent.` Totals: 7317 input tokens, 693 output tokens.

## Reference

Reference `62aaf8a` accepts `name=cmd:<arbitrary arguments>` and, without `--mcp-allow-tools`, offers every tool the server lists. This process accepts loopback HTTP and `cmd:<binary> mcp-stdio`, and a server with no allowlist is not offered to the model. Internal X-Ray, Decision, and reflection tools were not replaced.

## Checks

`go test -count=1 ./...` exited 0. `go vet ./...` exited 0. `go test -race -count=1` on `internal/mcp/...`, `internal/chat`, `internal/config`, and `cmd/alwayson` exited 0. `make build` wrote `bin/alwayson`. The live tests above used `-tags live`.

There is no commit and no push. Prompt 17 was not started.
