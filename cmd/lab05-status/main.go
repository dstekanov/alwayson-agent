// Command lab05-status runs or operates the durable Temporal status workflow.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/rs/zerolog"
	"go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	sdklog "go.temporal.io/sdk/log"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"github.com/dstekanov/alwayson-learn/internal/kube"
	"github.com/dstekanov/alwayson-learn/internal/lab05"
)

type commonOptions struct {
	temporalAddress   string
	temporalNamespace string
	taskQueue         string
	logLevel          string
}

type workerOptions struct {
	commonOptions
	kubeContext string
	kubeconfig  string
}

type scheduleOptions struct {
	commonOptions
	requestID       string
	namespace       string
	targetKind      string
	targetName      string
	markerConfigMap string
	markerKey       string
	delay           string
}

type requestOptions struct {
	commonOptions
	requestID   string
	waitTimeout time.Duration
}

type temporalLogger struct {
	logger zerolog.Logger
}

func main() {
	logger := newLogger("info")
	if err := run(os.Args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		logger.Error().Err(err).Msg("lab05 status command failed")
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("expected one of: worker, schedule, query, result")
	}
	switch args[0] {
	case "worker":
		return runWorker(args[1:])
	case "schedule":
		return runSchedule(args[1:])
	case "query":
		return runQuery(args[1:])
	case "result":
		return runResult(args[1:])
	default:
		return fmt.Errorf("unknown command %q (want worker, schedule, query, or result)", args[0])
	}
}

func addCommonFlags(fs *flag.FlagSet, opts *commonOptions) {
	fs.StringVar(&opts.temporalAddress, "temporal-address", "127.0.0.1:7233", "Temporal gRPC endpoint")
	fs.StringVar(&opts.temporalNamespace, "temporal-namespace", "default", "Temporal namespace")
	fs.StringVar(&opts.taskQueue, "task-queue", "lab05-status", "Temporal task queue")
	fs.StringVar(&opts.logLevel, "log-level", "info", "log level: trace, debug, info, warn, or error")
}

func parseFlags(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	return nil
}

func runWorker(args []string) error {
	fs := flag.NewFlagSet("worker", flag.ContinueOnError)
	opts := workerOptions{}
	addCommonFlags(fs, &opts.commonOptions)
	fs.StringVar(&opts.kubeContext, "kube-context", "kind-abox", "explicit Kubernetes context")
	fs.StringVar(&opts.kubeconfig, "kubeconfig", "", "kubeconfig path; empty uses the normal client-go search path")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	logger, err := configuredLogger(opts.logLevel)
	if err != nil {
		return err
	}
	if opts.kubeContext != "kind-abox" {
		return errors.New("Lab05 worker requires --kube-context=kind-abox")
	}

	restConfig, _, err := kube.LoadRESTConfig(kube.Options{Kubeconfig: opts.kubeconfig, Context: opts.kubeContext})
	if err != nil {
		return fmt.Errorf("load Kubernetes configuration: %w", err)
	}
	kubeClient, err := kube.NewClientset(restConfig)
	if err != nil {
		return err
	}
	temporalClient, err := dialTemporal(opts.commonOptions, logger)
	if err != nil {
		return err
	}
	defer temporalClient.Close()

	statusWorker := worker.New(temporalClient, opts.taskQueue, worker.Options{})
	statusWorker.RegisterWorkflowWithOptions(lab05.StatusWorkflow, workflow.RegisterOptions{Name: lab05.WorkflowName})
	collector := lab05.NewStatusCollector(kubeClient)
	statusWorker.RegisterActivityWithOptions(collector.CollectStatusActivity, activity.RegisterOptions{Name: lab05.ActivityName})
	if err := statusWorker.Start(); err != nil {
		return fmt.Errorf("start Temporal worker: %w", err)
	}
	logger.Info().Str("task_queue", opts.taskQueue).Str("kube_context", opts.kubeContext).Msg("Lab05 Temporal worker started")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
	statusWorker.Stop()
	logger.Info().Msg("Lab05 Temporal worker stopped")
	return nil
}

func runSchedule(args []string) error {
	fs := flag.NewFlagSet("schedule", flag.ContinueOnError)
	opts := scheduleOptions{}
	addCommonFlags(fs, &opts.commonOptions)
	fs.StringVar(&opts.requestID, "request-id", "", "stable caller request ID")
	fs.StringVar(&opts.namespace, "namespace", "default", "Kubernetes namespace")
	fs.StringVar(&opts.targetKind, "target-kind", "Deployment", "target resource kind (Deployment in this slice)")
	fs.StringVar(&opts.targetName, "target-name", "", "target Deployment name")
	fs.StringVar(&opts.markerConfigMap, "marker-configmap", "", "synthetic marker ConfigMap name")
	fs.StringVar(&opts.markerKey, "marker-key", "marker", "marker ConfigMap data key")
	fs.StringVar(&opts.delay, "delay", "5m", "durable Temporal timer duration")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	logger, err := configuredLogger(opts.logLevel)
	if err != nil {
		return err
	}
	delay, err := time.ParseDuration(opts.delay)
	if err != nil {
		return fmt.Errorf("parse delay: %w", err)
	}
	request := lab05.StatusRequest{
		RequestID:       opts.requestID,
		Namespace:       opts.namespace,
		Target:          lab05.TargetResource{APIVersion: "apps/v1", Kind: opts.targetKind, Name: opts.targetName},
		RequestedAt:     time.Now().UTC(),
		Delay:           delay,
		MarkerConfigMap: opts.markerConfigMap,
		MarkerKey:       opts.markerKey,
	}
	if err := lab05.ValidateRequest(request); err != nil {
		return err
	}

	temporalClient, err := dialTemporal(opts.commonOptions, logger)
	if err != nil {
		return err
	}
	defer temporalClient.Close()
	workflowID := lab05.WorkflowIDForRequest(request.RequestID)
	if err := ensureNoOpenWorkflow(context.Background(), temporalClient, workflowID); err != nil {
		return err
	}
	run, err := temporalClient.ExecuteWorkflow(context.Background(), client.StartWorkflowOptions{
		ID:                       workflowID,
		TaskQueue:                opts.taskQueue,
		WorkflowIDConflictPolicy: enums.WORKFLOW_ID_CONFLICT_POLICY_FAIL,
		WorkflowIDReusePolicy:    enums.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE,
	}, lab05.StatusWorkflow, request)
	if err != nil {
		return fmt.Errorf("start workflow %s: %w", workflowID, err)
	}

	booking := struct {
		RequestID   string    `json:"request_id"`
		WorkflowID  string    `json:"workflow_id"`
		RunID       string    `json:"run_id"`
		RequestedAt time.Time `json:"requested_at"`
		DueAt       time.Time `json:"due_at"`
		Phase       string    `json:"phase"`
	}{
		RequestID:   request.RequestID,
		WorkflowID:  run.GetID(),
		RunID:       run.GetRunID(),
		RequestedAt: request.RequestedAt,
	}
	workflowStatus, err := waitForWorkflowStatus(context.Background(), temporalClient, workflowID, 15*time.Second)
	if err != nil {
		logger.Warn().Err(err).Str("workflow_id", workflowID).Msg("workflow started; status query is not ready yet")
		booking.Phase = "started"
	} else {
		booking.DueAt = workflowStatus.DueAt
		booking.Phase = workflowStatus.Phase
	}
	return writeJSON(os.Stdout, booking)
}

func runQuery(args []string) error {
	opts, logger, err := parseRequestCommand("query", args)
	if err != nil {
		return err
	}
	temporalClient, err := dialTemporal(opts.commonOptions, logger)
	if err != nil {
		return err
	}
	defer temporalClient.Close()
	status, err := waitForWorkflowStatus(context.Background(), temporalClient, lab05.WorkflowIDForRequest(opts.requestID), opts.waitTimeout)
	if err != nil {
		return err
	}
	return writeJSON(os.Stdout, status)
}

func runResult(args []string) error {
	opts, logger, err := parseRequestCommand("result", args)
	if err != nil {
		return err
	}
	temporalClient, err := dialTemporal(opts.commonOptions, logger)
	if err != nil {
		return err
	}
	defer temporalClient.Close()
	ctx, cancel := context.WithTimeout(context.Background(), opts.waitTimeout)
	defer cancel()
	var result lab05.StatusResult
	if err := temporalClient.GetWorkflow(ctx, lab05.WorkflowIDForRequest(opts.requestID), "").Get(ctx, &result); err != nil {
		return fmt.Errorf("get workflow result: %w", err)
	}
	return writeJSON(os.Stdout, result)
}

func parseRequestCommand(name string, args []string) (requestOptions, zerolog.Logger, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	opts := requestOptions{waitTimeout: 10 * time.Minute}
	addCommonFlags(fs, &opts.commonOptions)
	fs.StringVar(&opts.requestID, "request-id", "", "request ID used to derive the Workflow ID")
	fs.DurationVar(&opts.waitTimeout, "wait-timeout", opts.waitTimeout, "maximum wait for the query/result")
	if err := parseFlags(fs, args); err != nil {
		return opts, zerolog.Logger{}, err
	}
	if strings.TrimSpace(opts.requestID) == "" {
		return opts, zerolog.Logger{}, errors.New("--request-id is required")
	}
	logger, err := configuredLogger(opts.logLevel)
	return opts, logger, err
}

func waitForWorkflowStatus(ctx context.Context, temporalClient client.Client, workflowID string, timeout time.Duration) (lab05.WorkflowStatus, error) {
	deadline := time.Now().Add(timeout)
	for {
		queryCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		encoded, err := temporalClient.QueryWorkflow(queryCtx, workflowID, "", lab05.StatusQueryName)
		if err == nil {
			var status lab05.WorkflowStatus
			err = encoded.Get(&status)
			cancel()
			if err == nil {
				return status, nil
			}
		} else {
			cancel()
		}
		if time.Now().After(deadline) {
			return lab05.WorkflowStatus{}, fmt.Errorf("query workflow %s: %w", workflowID, err)
		}
		select {
		case <-ctx.Done():
			return lab05.WorkflowStatus{}, ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func ensureNoOpenWorkflow(ctx context.Context, temporalClient client.Client, workflowID string) error {
	description, err := temporalClient.DescribeWorkflowExecution(ctx, workflowID, "")
	if err != nil {
		var notFound *serviceerror.NotFound
		if errors.As(err, &notFound) {
			return nil
		}
		return fmt.Errorf("check existing workflow %s: %w", workflowID, err)
	}
	info := description.GetWorkflowExecutionInfo()
	if info != nil && info.Status == enums.WORKFLOW_EXECUTION_STATUS_RUNNING {
		return fmt.Errorf("request already has an open workflow: workflow_id=%s run_id=%s", workflowID, info.GetExecution().GetRunId())
	}
	return nil
}

func dialTemporal(opts commonOptions, logger zerolog.Logger) (client.Client, error) {
	if strings.TrimSpace(opts.temporalAddress) == "" || strings.TrimSpace(opts.temporalNamespace) == "" || strings.TrimSpace(opts.taskQueue) == "" {
		return nil, errors.New("Temporal address, namespace, and task queue are required")
	}
	temporalClient, err := client.Dial(client.Options{
		HostPort:  opts.temporalAddress,
		Namespace: opts.temporalNamespace,
		Logger:    sdklog.With(temporalLogger{logger: logger}, "component", "temporal"),
	})
	if err != nil {
		return nil, fmt.Errorf("connect to Temporal: %w", err)
	}
	return temporalClient, nil
}

func configuredLogger(level string) (zerolog.Logger, error) {
	parsed, err := zerolog.ParseLevel(strings.ToLower(strings.TrimSpace(level)))
	if err != nil || parsed == zerolog.Disabled {
		return zerolog.Logger{}, fmt.Errorf("invalid log level %q", level)
	}
	return zerolog.New(os.Stderr).Level(parsed).With().Timestamp().Logger(), nil
}

func newLogger(level string) zerolog.Logger {
	logger, err := configuredLogger(level)
	if err != nil {
		return zerolog.New(os.Stderr).With().Timestamp().Logger()
	}
	return logger
}

func (l temporalLogger) Debug(msg string, keyvals ...any) {
	l.write(zerolog.DebugLevel, msg, keyvals...)
}
func (l temporalLogger) Info(msg string, keyvals ...any) { l.write(zerolog.InfoLevel, msg, keyvals...) }
func (l temporalLogger) Warn(msg string, keyvals ...any) { l.write(zerolog.WarnLevel, msg, keyvals...) }
func (l temporalLogger) Error(msg string, keyvals ...any) {
	l.write(zerolog.ErrorLevel, msg, keyvals...)
}

func (l temporalLogger) write(level zerolog.Level, msg string, keyvals ...any) {
	event := l.logger.WithLevel(level)
	if event == nil {
		return
	}
	for i := 0; i < len(keyvals); i += 2 {
		key := fmt.Sprint(keyvals[i])
		if i+1 == len(keyvals) {
			event.Interface(key, "")
			continue
		}
		event.Interface(key, keyvals[i+1])
	}
	event.Msg(msg)
}

func writeJSON(w io.Writer, value any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(value)
}
