// Package lab05 implements a durable, delayed Kubernetes status workflow.
package lab05

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

const (
	WorkflowName    = "StatusWorkflow"
	ActivityName    = "CollectStatusActivity"
	StatusQueryName = "status"
)

// TargetResource identifies the resource whose status is observed.
// This first slice intentionally supports Deployment status only.
type TargetResource struct {
	APIVersion string `json:"api_version"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
}

// StatusRequest is the durable workflow input. RequestedAt is client time and
// is retained for provenance; DueAt is calculated from workflow.Now.
type StatusRequest struct {
	RequestID       string         `json:"request_id"`
	Namespace       string         `json:"namespace"`
	Target          TargetResource `json:"target"`
	RequestedAt     time.Time      `json:"requested_at"`
	Delay           time.Duration  `json:"delay"`
	MarkerConfigMap string         `json:"marker_config_map"`
	MarkerKey       string         `json:"marker_key"`
}

// WorkflowStatus is exposed by the status query while an execution is open.
type WorkflowStatus struct {
	RequestID   string    `json:"request_id"`
	WorkflowID  string    `json:"workflow_id"`
	RunID       string    `json:"run_id"`
	Phase       string    `json:"phase"`
	RequestedAt time.Time `json:"requested_at"`
	DueAt       time.Time `json:"due_at"`
}

// CollectStatusInput contains only the names needed for read-only API calls.
type CollectStatusInput struct {
	Namespace       string         `json:"namespace"`
	Target          TargetResource `json:"target"`
	MarkerConfigMap string         `json:"marker_config_map"`
	MarkerKey       string         `json:"marker_key"`
}

// DeploymentCondition is the status subset returned to the caller.
type DeploymentCondition struct {
	Type               string    `json:"type"`
	Status             string    `json:"status"`
	Reason             string    `json:"reason,omitempty"`
	Message            string    `json:"message,omitempty"`
	LastUpdateTime     time.Time `json:"last_update_time,omitempty"`
	LastTransitionTime time.Time `json:"last_transition_time,omitempty"`
}

// DeploymentStatus is copied from the live Deployment status subresource.
type DeploymentStatus struct {
	ObservedGeneration  int64                 `json:"observed_generation"`
	Replicas            int32                 `json:"replicas"`
	UpdatedReplicas     int32                 `json:"updated_replicas"`
	ReadyReplicas       int32                 `json:"ready_replicas"`
	AvailableReplicas   int32                 `json:"available_replicas"`
	UnavailableReplicas int32                 `json:"unavailable_replicas"`
	Conditions          []DeploymentCondition `json:"conditions"`
}

// StatusSnapshot is the Activity's fresh, read-only observation.
type StatusSnapshot struct {
	Namespace             string           `json:"namespace"`
	Target                TargetResource   `json:"target"`
	TargetStatus          DeploymentStatus `json:"target_status"`
	MarkerConfigMap       string           `json:"marker_config_map"`
	MarkerKey             string           `json:"marker_key"`
	MarkerValue           string           `json:"marker_value"`
	MarkerResourceVersion string           `json:"marker_resource_version"`
	ObservedAt            time.Time        `json:"observed_at"`
}

// StatusResult is stored by Temporal as the completed workflow result.
type StatusResult struct {
	RequestID   string         `json:"request_id"`
	WorkflowID  string         `json:"workflow_id"`
	RunID       string         `json:"run_id"`
	RequestedAt time.Time      `json:"requested_at"`
	DueAt       time.Time      `json:"due_at"`
	Observation StatusSnapshot `json:"observation"`
}

// WorkflowIDForRequest produces a stable, bounded Temporal ID without putting
// arbitrary request text into a server identifier.
func WorkflowIDForRequest(requestID string) string {
	// The full SHA-256 makes IDs deterministic and avoids truncation collisions.
	return "lab05-status-" + fmt.Sprintf("%x", sha256Sum([]byte(requestID)))
}

// StatusWorkflow waits on a Temporal timer before scheduling the read-only
// status Activity. It performs no network calls and uses only workflow time.
func StatusWorkflow(ctx workflow.Context, request StatusRequest) (*StatusResult, error) {
	if err := ValidateRequest(request); err != nil {
		return nil, err
	}

	info := workflow.GetInfo(ctx)
	dueAt := workflow.Now(ctx).Add(request.Delay)
	status := WorkflowStatus{
		RequestID:   request.RequestID,
		WorkflowID:  info.WorkflowExecution.ID,
		RunID:       info.WorkflowExecution.RunID,
		Phase:       "waiting",
		RequestedAt: request.RequestedAt,
		DueAt:       dueAt,
	}
	if err := workflow.SetQueryHandler(ctx, StatusQueryName, func() (WorkflowStatus, error) {
		return status, nil
	}); err != nil {
		return nil, fmt.Errorf("register status query: %w", err)
	}

	if err := workflow.NewTimer(ctx, request.Delay).Get(ctx, nil); err != nil {
		return nil, fmt.Errorf("wait for due time: %w", err)
	}

	status.Phase = "collecting"
	activityCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		ScheduleToCloseTimeout: 2 * time.Minute,
		StartToCloseTimeout:    30 * time.Second,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:    time.Second,
			BackoffCoefficient: 2,
			MaximumInterval:    5 * time.Second,
			MaximumAttempts:    3,
		},
	})
	var snapshot StatusSnapshot
	err := workflow.ExecuteActivity(activityCtx, ActivityName, CollectStatusInput{
		Namespace:       request.Namespace,
		Target:          request.Target,
		MarkerConfigMap: request.MarkerConfigMap,
		MarkerKey:       request.MarkerKey,
	}).Get(activityCtx, &snapshot)
	if err != nil {
		status.Phase = "failed"
		return nil, fmt.Errorf("collect status: %w", err)
	}

	status.Phase = "completed"
	return &StatusResult{
		RequestID:   request.RequestID,
		WorkflowID:  info.WorkflowExecution.ID,
		RunID:       info.WorkflowExecution.RunID,
		RequestedAt: request.RequestedAt,
		DueAt:       dueAt,
		Observation: snapshot,
	}, nil
}

// ValidateRequest is deterministic and safe to call from workflow code.
func ValidateRequest(request StatusRequest) error {
	if strings.TrimSpace(request.RequestID) == "" || len(request.RequestID) > 256 {
		return fmt.Errorf("request_id is required and must be at most 256 bytes")
	}
	if len(validation.IsDNS1123Label(request.Namespace)) != 0 {
		return fmt.Errorf("namespace must be a DNS-1123 label")
	}
	if request.Target.APIVersion != "apps/v1" || request.Target.Kind != "Deployment" {
		return fmt.Errorf("target must be an apps/v1 Deployment")
	}
	if len(validation.IsDNS1123Subdomain(request.Target.Name)) != 0 {
		return fmt.Errorf("target name must be a DNS subdomain")
	}
	if len(validation.IsDNS1123Subdomain(request.MarkerConfigMap)) != 0 {
		return fmt.Errorf("marker_config_map must be a DNS subdomain")
	}
	if strings.TrimSpace(request.MarkerKey) == "" {
		return fmt.Errorf("marker_key is required")
	}
	if request.RequestedAt.IsZero() {
		return fmt.Errorf("requested_at is required")
	}
	if request.Delay <= 0 {
		return fmt.Errorf("delay must be positive")
	}
	return nil
}

// StatusCollector performs read-only Kubernetes GET operations after the
// workflow timer has fired.
type StatusCollector struct {
	client kubernetes.Interface
}

func NewStatusCollector(client kubernetes.Interface) *StatusCollector {
	return &StatusCollector{client: client}
}

// CollectStatusActivity reads the target Deployment and a synthetic marker
// ConfigMap. It performs no Kubernetes writes.
func (c *StatusCollector) CollectStatusActivity(ctx context.Context, input CollectStatusInput) (StatusSnapshot, error) {
	if c == nil || c.client == nil {
		return StatusSnapshot{}, fmt.Errorf("Kubernetes client is unavailable")
	}
	if len(validation.IsDNS1123Label(input.Namespace)) != 0 {
		return StatusSnapshot{}, fmt.Errorf("namespace must be a DNS-1123 label")
	}
	if input.Target.APIVersion != "apps/v1" || input.Target.Kind != "Deployment" {
		return StatusSnapshot{}, fmt.Errorf("target must be an apps/v1 Deployment")
	}
	if len(validation.IsDNS1123Subdomain(input.Target.Name)) != 0 {
		return StatusSnapshot{}, fmt.Errorf("target name must be a DNS subdomain")
	}
	if len(validation.IsDNS1123Subdomain(input.MarkerConfigMap)) != 0 || strings.TrimSpace(input.MarkerKey) == "" {
		return StatusSnapshot{}, fmt.Errorf("marker ConfigMap and key are required")
	}

	deployment, err := c.client.AppsV1().Deployments(input.Namespace).Get(ctx, input.Target.Name, metav1.GetOptions{})
	if err != nil {
		return StatusSnapshot{}, fmt.Errorf("get Deployment %s/%s: %w", input.Namespace, input.Target.Name, err)
	}
	marker, err := c.client.CoreV1().ConfigMaps(input.Namespace).Get(ctx, input.MarkerConfigMap, metav1.GetOptions{})
	if err != nil {
		return StatusSnapshot{}, fmt.Errorf("get marker ConfigMap %s/%s: %w", input.Namespace, input.MarkerConfigMap, err)
	}
	markerValue, ok := marker.Data[input.MarkerKey]
	if !ok {
		return StatusSnapshot{}, fmt.Errorf("marker ConfigMap %s/%s has no key %q", input.Namespace, input.MarkerConfigMap, input.MarkerKey)
	}

	return StatusSnapshot{
		Namespace:             input.Namespace,
		Target:                input.Target,
		TargetStatus:          deploymentStatus(deployment.Status),
		MarkerConfigMap:       input.MarkerConfigMap,
		MarkerKey:             input.MarkerKey,
		MarkerValue:           markerValue,
		MarkerResourceVersion: marker.ResourceVersion,
		ObservedAt:            time.Now().UTC(),
	}, nil
}

func deploymentStatus(status appsv1.DeploymentStatus) DeploymentStatus {
	conditions := make([]DeploymentCondition, 0, len(status.Conditions))
	for _, condition := range status.Conditions {
		conditions = append(conditions, DeploymentCondition{
			Type:               string(condition.Type),
			Status:             string(condition.Status),
			Reason:             condition.Reason,
			Message:            condition.Message,
			LastUpdateTime:     condition.LastUpdateTime.Time,
			LastTransitionTime: condition.LastTransitionTime.Time,
		})
	}
	return DeploymentStatus{
		ObservedGeneration:  status.ObservedGeneration,
		Replicas:            status.Replicas,
		UpdatedReplicas:     status.UpdatedReplicas,
		ReadyReplicas:       status.ReadyReplicas,
		AvailableReplicas:   status.AvailableReplicas,
		UnavailableReplicas: status.UnavailableReplicas,
		Conditions:          conditions,
	}
}

func sha256Sum(input []byte) [32]byte {
	return sha256.Sum256(input)
}
