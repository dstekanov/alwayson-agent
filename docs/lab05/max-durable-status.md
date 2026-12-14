# Lab 05 — MAX durable Temporal status workflow

## Design

`StatusWorkflow` owns only deterministic orchestration. It validates the request, retains the client-supplied `requested_at`, calculates `due_at` from `workflow.Now()`, registers a status query, and waits with a Temporal timer. After the timer fires, it schedules `CollectStatusActivity` with a two-minute schedule-to-close timeout, a 30-second start-to-close timeout, and at most three attempts.

The Activity uses the existing `client-go` dependency and the explicit `kind-abox` context. It performs read-only GETs for the target `apps/v1 Deployment` and the synthetic marker ConfigMap. The result contains Deployment status, marker value and resource version, and `observed_at`. The workflow function contains no wall-clock calls or Kubernetes/network access.

The worker listens on `lab05-status`. A stable SHA-256-derived Workflow ID is based on `request_id`; the CLI checks for an existing open execution, and start requests set `WorkflowIDConflictPolicy=FAIL` and `WorkflowIDReusePolicy=REJECT_DUPLICATE`. The real-server test accepts either an explicit already-started error or the same existing Run ID, but fails if a second run is created. No provider authentication, LLM calls, or second Temporal server is involved.

## Dependency and toolchain

The implementation pins `go.temporal.io/sdk v1.52.0`. The SDK declares Go 1.26.0; the application module declares Go 1.27.4. The Lab05 Codespace's installed Go is 1.27.3 with `GOTOOLCHAIN=auto`, so builds must report the selected toolchain and leave `/usr/local/go` unchanged. SDK v1.52.0 raises gRPC from 1.82.1 to 1.83.2; `go test`, `go vet`, and `go build` verify the resulting dependency graph.

## CLI

Build from the repository root:

```sh
go build -trimpath -o ./bin/lab05-status ./cmd/lab05-status
```

Forward Temporal gRPC privately inside the Lab05 Codespace:

```sh
kubectl --context kind-abox -n temporal port-forward --address 127.0.0.1 svc/temporal 7233:7233
```

Start the worker in a separate terminal:

```sh
./bin/lab05-status worker \
  --temporal-address 127.0.0.1:7233 \
  --temporal-namespace default \
  --task-queue lab05-status \
  --kube-context kind-abox \
  --kubeconfig /workspaces/abox/bootstrap/abox-config
```

Create a unique synthetic ConfigMap, then schedule a request. Each run uses a fresh UTC suffix:

```sh
suffix=$(date -u +%Y%m%d-%H%M%S)
request_id="lab05-${suffix}"
marker_configmap="lab05-marker-${suffix}"
kubectl --context kind-abox -n temporal create configmap "$marker_configmap" \
  --from-literal="marker=before-${suffix}"

./bin/lab05-status schedule \
  --request-id "$request_id" \
  --namespace temporal \
  --target-kind Deployment \
  --target-name temporal \
  --marker-configmap "$marker_configmap" \
  --marker-key marker \
  --delay 5m
```

Query the workflow while it is open and retrieve the structured result after completion:

```sh
./bin/lab05-status query --request-id "$request_id"
./bin/lab05-status result --request-id "$request_id" --wait-timeout 10m
```

For Event History JSON, run the Temporal CLI inside the existing Temporal Pod:

```sh
kubectl --context kind-abox -n temporal exec deploy/temporal -- temporal workflow show \
  --workflow-id <workflow-id> --run-id <run-id> --output json
```

## Automated verification

The SDK test suite checks that no Activity starts before the timer, that it starts at or after the workflow-time due point, that status and marker data reach the result, that invalid input is rejected, and that Activity failure reaches the workflow result. A fake Kubernetes client verifies the Activity only issues GET operations.

The duplicate-open test is an integration test against a real Temporal Server. It uses a unique test ID and task queue, accepts an explicit `WorkflowExecutionAlreadyStarted` response or verifies that the server returned the same open Run ID, then terminates only that test execution. Run it from the repository root while the private 7233 port-forward is active:

```sh
go test -count=1 -v ./internal/lab05 \
  -args -lab05-temporal-test-address=127.0.0.1:7233
```

## Live restart experiment

1. Create a fresh synthetic marker ConfigMap and start the worker.
2. Schedule one request with the real `5m` delay. Record request ID, Workflow ID, Run ID, `requested_at`, and the workflow query's `due_at`.
3. Save History checkpoint 1 after `TimerStarted`; assert no `ActivityTaskScheduled` exists yet.
4. Stop only the owned worker. Change the ConfigMap marker to a new synthetic value after scheduling.
5. Wait for the timer to expire. While the worker remains stopped, save History checkpoint 2; assert `TimerFired` exists and no collection Activity has been scheduled.
6. Restart the same worker on `lab05-status`. Retrieve the result and save History checkpoint 3 after `WorkflowExecutionCompleted`.
7. Verify the same Workflow ID and Run ID completed, the result contains the changed marker, `observed_at >= due_at`, and the history shows one completed collection Activity.

Activity retries are bounded but an Activity can execute more than once after a failure. The experiment reports the observed number of attempts; it does not claim exactly-once external side effects.

## Evidence

Sanitized run evidence is stored under `docs/lab05/evidence/`. It contains only the synthetic request, result, Temporal histories, timestamps, and command/test summaries. Kubeconfig contents, credentials, and environment dumps are excluded.

## Live results — 2026-12-14

**PASS.** On the existing Lab05 Codespace, the five-minute workflow stayed open while its worker was stopped. Temporal fired the timer during the outage; the same Workflow ID and Run ID completed after the worker restarted. Its single completed collection Activity returned the changed synthetic marker and live `Deployment/temporal` status (`1/1` ready).

The request preserved client `requested_at=2026-12-14T20:43:17.995751972Z`; `due_at=2026-12-14T20:48:18.024824887Z` came from `workflow.Now()`. Temporal history recorded `TimerStarted` at `20:43:18.042238878Z`, `TimerFired` at `20:48:18.044386675Z`, Activity scheduled/started/completed at `20:48:57.861544138Z` / `20:48:57.861923346Z` / `20:48:57.880225116Z`, and `WorkflowExecutionCompleted` at `20:48:57.892850393Z`. The result's `observed_at` is `20:48:57.878056639Z`, after `due_at`.

The real-server duplicate test confirmed a second start returned the same open Run ID; no second execution was created. The worker was stopped at `20:43:56Z`, restarted at `20:48:57Z`, and stopped after completion at `20:49:34Z`.

The deployed Temporal image was `docker.io/temporalio/temporal:1.10.2`, digest `sha256:ab03d4a30532dab7c630599232e4c85b860e8bc874e0d3cb839855d7c373ac00`; Kubernetes server was `v1.37.0`. The selected Go toolchain was `go1.27.4`; the application uses Temporal Go SDK `v1.52.0`. Full tests, the real-server duplicate test, `go vet ./...`, `make build`, and the standalone CLI build passed.

Always-on remains blocked by the previously observed missing `alwayson-anthropic` ConfigMap. This did not block the Temporal workflow, and no model/provider call was made. The environment and cluster remain intact.

See [`evidence/timeline.md`](evidence/timeline.md), [`evidence/commands.txt`](evidence/commands.txt), and the saved [Temporal histories](evidence/).
