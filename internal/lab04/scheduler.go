// Package lab04 implements an opt-in, bounded AX report scheduler.
//
// Prompt 03B: host-side booking waits until due time, then applies the
// verified ate-secret Actor Task. The Actor collects live Kubernetes data
// through MCP; the host never precomputes CLUSTER_REPORT.
package lab04

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	actorApplyScript = "scripts/lab04/apply-actor-report.sh"
	actorPollEvery   = 5 * time.Second
	actorRunTimeout  = 6 * time.Minute
)

// Scheduler books a single delayed Actor report and returns results via Command.
type Scheduler struct {
	ctx context.Context
	run func(context.Context, string) (string, error)

	mu                                              sync.Mutex
	task, state                                     string
	due                                             time.Time
	bookedAt, startedAt, finishedAt, deliveredAt    time.Time
	observedAt                                      string
	report                                          string
	detail                                          string
}

func newScheduler(ctx context.Context, run func(context.Context, string) (string, error)) *Scheduler {
	return &Scheduler{ctx: ctx, run: run, state: "idle"}
}

// New refuses other contexts. The optional kubeconfig is passed explicitly to
// kubectl and AX; no shell expansion or arbitrary user-supplied commands.
func New(ctx context.Context, cluster, kubeconfig string) (*Scheduler, error) {
	if cluster != "kind-abox" {
		return nil, fmt.Errorf("Lab 04 requires kind-abox")
	}
	ax, err := exec.LookPath("ax")
	if err != nil {
		return nil, fmt.Errorf("AX CLI unavailable")
	}
	if _, err = exec.LookPath("kubectl"); err != nil {
		return nil, fmt.Errorf("kubectl unavailable")
	}
	root, err := findRepoRoot()
	if err != nil {
		return nil, err
	}
	return newScheduler(ctx, func(ctx context.Context, task string) (string, error) {
		return dispatchActor(ctx, ax, cluster, kubeconfig, root, task)
	}), nil
}

// Command is an explicit operator command, not an LLM tool. The scheduler lives
// under the process context rather than the browser request context.
func (s *Scheduler) Command(input string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(input)) {
	case "cluster report in 5 min":
		return s.schedule(5 * time.Minute), true
	case "cluster report status":
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.status(), true
	default:
		return "", false
	}
}

func (s *Scheduler) status() string {
	if s.task == "" {
		return s.state
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %s (due %s UTC)", s.task, s.state, s.due.UTC().Format("2006-01-02 15:04:05"))
	if !s.bookedAt.IsZero() {
		fmt.Fprintf(&b, "\nbooked_at: %s", s.bookedAt.UTC().Format(time.RFC3339))
	}
	fmt.Fprintf(&b, "\ndue_at: %s", s.due.UTC().Format(time.RFC3339))
	if !s.startedAt.IsZero() {
		fmt.Fprintf(&b, "\nstarted_at: %s", s.startedAt.UTC().Format(time.RFC3339))
	}
	if s.observedAt != "" {
		fmt.Fprintf(&b, "\nobserved_at: %s", s.observedAt)
	}
	if !s.finishedAt.IsZero() {
		fmt.Fprintf(&b, "\nfinished_at: %s", s.finishedAt.UTC().Format(time.RFC3339))
	}
	if s.state == "completed" {
		if s.deliveredAt.IsZero() {
			s.deliveredAt = time.Now().UTC()
		}
		fmt.Fprintf(&b, "\ndelivered_at: %s", s.deliveredAt.UTC().Format(time.RFC3339))
	}
	if s.detail != "" {
		fmt.Fprintf(&b, "\ndetail: %s", s.detail)
	}
	if s.state == "completed" && s.report != "" {
		fmt.Fprintf(&b, "\n---\n%s", s.report)
	}
	return b.String()
}

func (s *Scheduler) schedule(delay time.Duration) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return "Scheduler is stopped"
	}
	if s.state == "pending" || s.state == "submitting" || s.state == "running" {
		return "Already scheduled: " + s.status()
	}
	now := time.Now().UTC()
	s.bookedAt = now
	s.due = now.Add(delay)
	s.startedAt, s.finishedAt, s.deliveredAt = time.Time{}, time.Time{}, time.Time{}
	s.observedAt, s.report, s.detail = "", "", ""
	s.task = fmt.Sprintf("lab04-sched-%s", now.Format("20060102-150405"))
	s.state = "pending"
	task := s.task
	go func() {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-s.ctx.Done():
			s.finish("cancelled", "", "", "context cancelled before due time")
			return
		case <-timer.C:
		}
		if s.ctx.Err() != nil {
			s.finish("cancelled", "", "", "context cancelled at due time")
			return
		}
		s.markStarted()
		ctx, cancel := context.WithTimeout(s.ctx, actorRunTimeout)
		defer cancel()
		report, err := s.run(ctx, task)
		if err != nil {
			s.finish("failed", "", "", err.Error())
			return
		}
		observed := extractObservedAt(report)
		s.finish("completed", report, observed, "")
	}()
	return s.status()
}

func (s *Scheduler) markStarted() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = "running"
	s.startedAt = time.Now().UTC()
}

func (s *Scheduler) finish(state, report, observed, detail string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = state
	s.finishedAt = time.Now().UTC()
	if report != "" {
		s.report = report
	}
	if observed != "" {
		s.observedAt = observed
	}
	if detail != "" {
		s.detail = detail
	}
}

func extractObservedAt(report string) string {
	var body struct {
		ObservedAt string `json:"observed_at"`
	}
	if err := json.Unmarshal([]byte(report), &body); err != nil {
		return ""
	}
	return body.ObservedAt
}

func findRepoRoot() (string, error) {
	if v := strings.TrimSpace(os.Getenv("LAB04_REPO_ROOT")); v != "" {
		if _, err := os.Stat(filepath.Join(v, actorApplyScript)); err != nil {
			return "", fmt.Errorf("LAB04_REPO_ROOT missing %s: %w", actorApplyScript, err)
		}
		return v, nil
	}
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	dir := wd
	for i := 0; i < 16; i++ {
		if _, err := os.Stat(filepath.Join(dir, actorApplyScript)); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", fmt.Errorf("lab04 actor scripts not found from %s (set LAB04_REPO_ROOT)", wd)
}

// dispatchActor applies the verified Gateway+Task at due time, resumes it, and
// waits for RESULT.json + cluster-report.json written inside the Actor.
func dispatchActor(ctx context.Context, ax, cluster, kubeconfig, root, task string) (string, error) {
	if err := validateTaskName(task); err != nil {
		return "", err
	}
	apply := exec.CommandContext(ctx, "bash", actorApplyScript)
	apply.Dir = root
	apply.Env = append(os.Environ(),
		"LAB04_ACTOR_TASK_NAME="+task,
		"KUBE_CONTEXT="+cluster,
	)
	if kubeconfig != "" {
		apply.Env = append(apply.Env, "KUBECONFIG="+kubeconfig)
	}
	var applyOut bytes.Buffer
	apply.Stdout = &applyOut
	apply.Stderr = &applyOut
	if err := apply.Run(); err != nil {
		return "", fmt.Errorf("apply actor task: %w: %s", err, truncate(applyOut.String(), 800))
	}

	if err := axCmd(ctx, ax, cluster, kubeconfig, "resume", "task", task).Run(); err != nil {
		return "", fmt.Errorf("resume actor task: %w", err)
	}

	deadline := time.Now().Add(actorRunTimeout)
	if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
		deadline = dl
	}
	var lastErr error
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		resultRaw, err := axSSH(ctx, ax, cluster, kubeconfig, task, "cat /workspace/RESULT.json")
		if err != nil {
			lastErr = err
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(actorPollEvery):
			}
			continue
		}
		var result struct {
			Status  string `json:"status"`
			Error   string `json:"error"`
			Schema  string `json:"schema"`
			SHA     string `json:"report_sha256"`
		}
		if err := json.Unmarshal([]byte(resultRaw), &result); err != nil {
			lastErr = fmt.Errorf("RESULT.json: %w", err)
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(actorPollEvery):
			}
			continue
		}
		if result.Status != "ok" {
			msg := result.Error
			if msg == "" {
				msg = truncate(resultRaw, 400)
			}
			return "", fmt.Errorf("actor RESULT status=%q: %s", result.Status, msg)
		}
		reportRaw, err := axSSH(ctx, ax, cluster, kubeconfig, task, "cat /workspace/cluster-report.json")
		if err != nil {
			return "", fmt.Errorf("fetch cluster-report.json: %w", err)
		}
		if !strings.Contains(reportRaw, `"source": "ax-actor-kubernetes-mcp"`) &&
			!strings.Contains(reportRaw, `"source":"ax-actor-kubernetes-mcp"`) {
			return "", fmt.Errorf("report missing actor MCP source marker")
		}
		if strings.Contains(reportRaw, "CLUSTER_REPORT") {
			return "", fmt.Errorf("refusing host-precomputed CLUSTER_REPORT content")
		}
		_ = result.SHA
		return strings.TrimSpace(reportRaw) + "\n", nil
	}
	if lastErr != nil {
		return "", fmt.Errorf("timed out waiting for actor RESULT: %w", lastErr)
	}
	return "", fmt.Errorf("timed out waiting for actor RESULT")
}

func validateTaskName(name string) error {
	if name == "" || len(name) > 63 {
		return fmt.Errorf("invalid task name length")
	}
	for i, r := range name {
		ok := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || (r == '-' && i > 0 && i < len(name)-1)
		if !ok {
			return fmt.Errorf("invalid task name %q", name)
		}
	}
	return nil
}

func axCmd(ctx context.Context, ax, cluster, kubeconfig string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, ax, append([]string{"--context", cluster, "-a", "default"}, args...)...)
	if kubeconfig != "" {
		cmd.Env = append(os.Environ(), "KUBECONFIG="+kubeconfig)
	}
	return cmd
}

func axSSH(ctx context.Context, ax, cluster, kubeconfig, task, remote string) (string, error) {
	// ax ssh <task-name> [-- command...] — not "ssh task <name>".
	cmd := axCmd(ctx, ax, cluster, kubeconfig, "ssh", task, "--", "sh", "-c", remote)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%w: %s", err, truncate(stderr.String(), 400))
	}
	return stdout.String(), nil
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
