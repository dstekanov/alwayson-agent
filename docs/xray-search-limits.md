# X-Ray v2.12.0 search limits

Pinned source: `/Users/dstekanov/Documents/own_projects/xray-v2.12.0-src`, tag `v2.12.0`, commit `1173cbb7335e6eeb4a2896a3ba600f87d33a53d5`. This file is a local report. No upstream issue or pull request was opened, and that checkout was not edited.

## What the server does

`internal/codegraph/mcpserver/mcpserver.go` sets `defaultSearchLimit = 5`, `maxSearchLimit = 20`, and `maxSelectionLimit = 100`. `clampLimit` uses the selection cap only when the caller named an attribute or a kind. A ranked search stays at 20.

`internal/codegraph/mcpserver/readonly.go` `runSearchRO` sets `selected` from `Index.CountMatching` and then keeps at most `limit` hits. There is no `offset` or cursor argument. `selectionNote` in `results.go` tells the caller when `selected` is greater than the returned list.

`internal/codegraph/index/index.go` `Search` takes a limit `k` and, for a non-empty selection, calls `searchSelected` for the first `k` matches. It cannot skip a page.

The 65536-byte limit is not in the X-Ray server. It is this repo's MCP client, `internal/mcp/client/client.go`, `maxFrameBytes = 64 * 1024`, error `mcp result exceeds 65536 bytes`.

## Reproduction on a disposable server

Server: `bin/xray-v2.12.0 graph serve-snapshots`, `127.0.0.1:18120`, directory `.xray-learn/p19-open`. The notes were new. `18086` and `18087` were not queried for this write.

`TestLiveSearchSelectionIsNotExhaustive` wrote 105 notes with `usage_key=p19-bulk`.

| Request | selected | returned |
|---|---|---|
| `usage_key=p19-bulk`, limit 20 | 105 | 20 |
| `usage_key=p19-bulk`, limit 100 | 105 | 100 |
| `type=usage`, limit 100 | 105 | 100 |

The lean search page of 100 hits fit in the frame. `TestLiveRecallPageCanExceedTheFrame` then read one note whose text was 90000 bytes. `get_graph_node` failed with `mcp response exceeds 65536 bytes`.

The agent on `127.0.0.1:18124` loaded usage from the same server and logged `usage search truncated: selected 106, returned 100`. `acceptUsagePage` refused the page. The in-memory counters stayed. No note was deleted to hide the gap.

Prompt 18B's `selected=217` / returned 20 on `18087` is the same cut, measured on historical notes. This run did not repeat that query.

## Proposed upstream change

Not applied. Add an `offset` argument to `search_graph` for a non-empty selection. `searchSelected` should skip `offset` matches and then return `limit`, still capped by `maxSelectionLimit`. The reply should include `selected`, `offset`, and `returned`. A caller can stop when `offset + returned >= selected`. A test with 105 synthetic notes should read 100 and then 5, and the union should equal `CountMatching`.

Raising `maxSelectionLimit` does not page a set larger than the new cap, and a fatter page is more likely to cross the 64KiB client frame. The client should keep rejecting `selected > returned` until a page reports its offset and the pages cover `selected`.
