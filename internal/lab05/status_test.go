package lab05

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/testsuite"
)

var temporalTestAddress = flag.String("lab05-temporal-test-address", "", "run the duplicate-booking test against this Temporal server")

func TestStatusWorkflowDoesNotRunActivityBeforeTimer(t *testing.T) {
	start := time.Date(2026, time.December, 14, 19, 0, 0, 0, time.UTC)
	request := validRequest(start.Add(-time.Second), 5*time.Minute)
	env := new(testsuite.WorkflowTestSuite).NewTestWorkflowEnvironment()
	env.SetStartTime(start)

	activityStarted := false
	prematureCheckRan := false
	prematureActivity := false
	env.SetOnActivityStartedListener(func(_ *activity.Info, _ context.Context, _ converter.EncodedValues) {
		activityStarted = true
	})
	env.RegisterDelayedCallback(func() {
		prematureCheckRan = true
		prematureActivity = activityStarted
	}, request.Delay-time.Second)
	env.RegisterActivityWithOptions(func(context.Context, CollectStatusInput) (StatusSnapshot, error) {
		return StatusSnapshot{}, nil
	}, activity.RegisterOptions{Name: ActivityName})

	env.ExecuteWorkflow(StatusWorkflow, request)
	if !env.IsWorkflowCompleted() || env.GetWorkflowError() != nil {
		t.Fatalf("workflow did not complete successfully: %v", env.GetWorkflowError())
	}
	if !prematureCheckRan {
		t.Fatal("pre-due callback did not run")
	}
	if prematureActivity {
		t.Fatal("collection Activity started before the timer expired")
	}
}

func TestStatusWorkflowRunsActivityAfterTimerAndReturnsSnapshot(t *testing.T) {
	start := time.Date(2026, time.December, 14, 19, 0, 0, 0, time.UTC)
	request := validRequest(start.Add(-3*time.Second), 5*time.Minute)
	expectedDue := start.Add(request.Delay)
	env := new(testsuite.WorkflowTestSuite).NewTestWorkflowEnvironment()
	env.SetStartTime(start)
	var activityStartedAt time.Time
	env.SetOnActivityStartedListener(func(_ *activity.Info, _ context.Context, _ converter.EncodedValues) {
		activityStartedAt = env.Now()
	})
	snapshot := StatusSnapshot{
		Namespace: request.Namespace,
		Target:    request.Target,
		TargetStatus: DeploymentStatus{
			ObservedGeneration: 8,
			Replicas:           2,
			UpdatedReplicas:    2,
			ReadyReplicas:      2,
			AvailableReplicas:  2,
		},
		MarkerConfigMap:       request.MarkerConfigMap,
		MarkerKey:             request.MarkerKey,
		MarkerValue:           "after-worker-outage",
		MarkerResourceVersion: "42",
		ObservedAt:            expectedDue.Add(time.Second),
	}
	env.RegisterActivityWithOptions(func(context.Context, CollectStatusInput) (StatusSnapshot, error) {
		return snapshot, nil
	}, activity.RegisterOptions{Name: ActivityName})

	env.ExecuteWorkflow(StatusWorkflow, request)
	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("workflow failed: %v", err)
	}
	if activityStartedAt.Before(expectedDue) {
		t.Fatalf("Activity started at %s, before due_at %s", activityStartedAt, expectedDue)
	}
	var result StatusResult
	if err := env.GetWorkflowResult(&result); err != nil {
		t.Fatal(err)
	}
	if !result.DueAt.Equal(expectedDue) {
		t.Fatalf("due_at=%s, want workflow.Now()+delay=%s", result.DueAt, expectedDue)
	}
	if !result.RequestedAt.Equal(request.RequestedAt) {
		t.Fatalf("requested_at=%s, want original client timestamp %s", result.RequestedAt, request.RequestedAt)
	}
	if result.Observation.MarkerValue != "after-worker-outage" || result.Observation.TargetStatus.ReadyReplicas != 2 {
		t.Fatalf("unexpected collected result: %+v", result.Observation)
	}
}

func TestStatusWorkflowRejectsInvalidInput(t *testing.T) {
	env := new(testsuite.WorkflowTestSuite).NewTestWorkflowEnvironment()
	request := validRequest(time.Date(2026, 12, 14, 19, 0, 0, 0, time.UTC), 0)
	env.ExecuteWorkflow(StatusWorkflow, request)
	if err := env.GetWorkflowError(); err == nil || !strings.Contains(err.Error(), "delay must be positive") {
		t.Fatalf("expected invalid delay error, got %v", err)
	}
}

func TestStatusWorkflowPropagatesActivityFailure(t *testing.T) {
	env := new(testsuite.WorkflowTestSuite).NewTestWorkflowEnvironment()
	env.RegisterActivityWithOptions(func(context.Context, CollectStatusInput) (StatusSnapshot, error) {
		return StatusSnapshot{}, errors.New("synthetic collection failure")
	}, activity.RegisterOptions{Name: ActivityName})
	env.ExecuteWorkflow(StatusWorkflow, validRequest(time.Date(2026, 12, 14, 19, 0, 0, 0, time.UTC), time.Second))
	if err := env.GetWorkflowError(); err == nil || !strings.Contains(err.Error(), "synthetic collection failure") {
		t.Fatalf("expected Activity failure to propagate, got %v", err)
	}
}

func TestCollectStatusActivityReadsDeploymentAndMarker(t *testing.T) {
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "demo-web", Namespace: "default", Generation: 8},
		Status: appsv1.DeploymentStatus{
			ObservedGeneration: 8,
			Replicas:           2,
			UpdatedReplicas:    2,
			ReadyReplicas:      2,
			AvailableReplicas:  2,
			Conditions: []appsv1.DeploymentCondition{{
				Type: appsv1.DeploymentAvailable, Status: corev1.ConditionTrue, Reason: "MinimumReplicasAvailable",
			}},
		},
	}
	marker := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "lab05-marker-test", Namespace: "default", ResourceVersion: "17"},
		Data:       map[string]string{"marker": "synthetic-live-value"},
	}
	clientset := fake.NewSimpleClientset(deployment, marker)
	collector := NewStatusCollector(clientset)
	input := CollectStatusInput{
		Namespace:       "default",
		Target:          TargetResource{APIVersion: "apps/v1", Kind: "Deployment", Name: "demo-web"},
		MarkerConfigMap: "lab05-marker-test",
		MarkerKey:       "marker",
	}
	got, err := collector.CollectStatusActivity(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	if got.MarkerValue != "synthetic-live-value" || got.MarkerResourceVersion != "17" {
		t.Fatalf("marker was not collected: %+v", got)
	}
	if got.TargetStatus.ReadyReplicas != 2 || got.TargetStatus.ObservedGeneration != 8 || len(got.TargetStatus.Conditions) != 1 {
		t.Fatalf("Deployment status was not collected: %+v", got.TargetStatus)
	}
	if got.ObservedAt.IsZero() {
		t.Fatal("observed_at is missing")
	}
	for _, action := range clientset.Actions() {
		if action.GetVerb() != "get" {
			t.Fatalf("Activity performed non-read-only Kubernetes action %q", action.GetVerb())
		}
	}
}

func TestDuplicateOpenBookingAtTemporalServer(t *testing.T) {
	if strings.TrimSpace(*temporalTestAddress) == "" {
		t.Skip("set -lab05-temporal-test-address to verify duplicate protection against a real Temporal Server")
	}
	temporalClient, err := client.Dial(client.Options{HostPort: *temporalTestAddress, Namespace: "default"})
	if err != nil {
		t.Fatalf("dial Temporal test server: %v", err)
	}
	defer temporalClient.Close()

	request := validRequest(time.Now().UTC(), time.Hour)
	request.RequestID = fmt.Sprintf("duplicate-open-%d", time.Now().UnixNano())
	workflowID := WorkflowIDForRequest(request.RequestID)
	startOptions := client.StartWorkflowOptions{
		ID:                       workflowID,
		TaskQueue:                "lab05-status-duplicate-test",
		WorkflowIDConflictPolicy: enums.WORKFLOW_ID_CONFLICT_POLICY_FAIL,
		WorkflowIDReusePolicy:    enums.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE,
	}
	firstRun, err := temporalClient.ExecuteWorkflow(context.Background(), startOptions, WorkflowName, request)
	if err != nil {
		t.Fatalf("start first open workflow: %v", err)
	}
	t.Logf("first open booking workflow_id=%s run_id=%s", firstRun.GetID(), firstRun.GetRunID())
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := temporalClient.TerminateWorkflow(ctx, workflowID, firstRun.GetRunID(), "test cleanup", nil); err != nil {
			t.Logf("terminate isolated duplicate-test execution: %v", err)
		}
	}()

	secondRun, duplicateErr := temporalClient.ExecuteWorkflow(context.Background(), startOptions, WorkflowName, request)
	var alreadyStarted *serviceerror.WorkflowExecutionAlreadyStarted
	if errors.As(duplicateErr, &alreadyStarted) {
		t.Log("Temporal Server rejected the duplicate open booking")
		return
	}
	if duplicateErr != nil {
		t.Fatalf("second open booking returned unexpected error: %v", duplicateErr)
	}
	if secondRun.GetRunID() != firstRun.GetRunID() {
		t.Fatalf("second open booking created another Run ID: first=%s second=%s", firstRun.GetRunID(), secondRun.GetRunID())
	}
	description, err := temporalClient.DescribeWorkflowExecution(context.Background(), workflowID, secondRun.GetRunID())
	if err != nil {
		t.Fatalf("describe reused open execution: %v", err)
	}
	if got := description.GetWorkflowExecutionInfo().GetStatus(); got != enums.WORKFLOW_EXECUTION_STATUS_RUNNING {
		t.Fatalf("reused execution status=%s, want RUNNING", got)
	}
	t.Logf("Temporal Server returned the same open execution for the duplicate: workflow_id=%s run_id=%s", secondRun.GetID(), secondRun.GetRunID())
}

func validRequest(requestedAt time.Time, delay time.Duration) StatusRequest {
	return StatusRequest{
		RequestID:       "lab05-status-test",
		Namespace:       "default",
		Target:          TargetResource{APIVersion: "apps/v1", Kind: "Deployment", Name: "demo-web"},
		RequestedAt:     requestedAt,
		Delay:           delay,
		MarkerConfigMap: "lab05-marker-test",
		MarkerKey:       "marker",
	}
}
