# Verification record

Run on 2026-12-14. All commands exited successfully.

| Command | Result |
| --- | --- |
| `go test ./... -count=1` | PASS; all packages passed or reported no test files. Output: [`test-full.txt`](test-full.txt). |
| `GOTOOLCHAIN=auto go test -count=1 -v ./internal/lab05 -args -lab05-temporal-test-address=127.0.0.1:7233` | PASS against the existing Temporal Server; SDK tests and real-server duplicate-open test passed. Output: [`test-temporal-server.txt`](test-temporal-server.txt). |
| `go vet ./...` | PASS, no diagnostics. |
| `make build` | PASS, built `bin/alwayson`. |
| `go build -trimpath -o ./bin/lab05-status ./cmd/lab05-status` | PASS. |

Selected toolchains and service versions:

- Local Go: `go1.27.4 darwin/arm64`.
- Codespace Go: `go1.27.4 linux/amd64` (selected from module toolchain; installed Go 1.27.3 was left unchanged).
- Temporal Go SDK: `v1.52.0`.
- Temporal server image: `docker.io/temporalio/temporal:1.10.2@sha256:ab03d4a30532dab7c630599232e4c85b860e8bc874e0d3cb839855d7c373ac00`.
- Kubernetes server: `v1.37.0`.

Duplicate-open test result: Temporal returned the already-running execution with the same Workflow ID and Run ID for a second start. The test verified that no second open run was created; the workflow-specific IDs are in `test-temporal-server.txt`.
