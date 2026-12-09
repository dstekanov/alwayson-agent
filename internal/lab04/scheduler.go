// Package lab04 implements an opt-in, bounded AX report scheduler.
package lab04

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const runnerImage = "gcr.io/ax-substrate/ate-images/ax-task-runner@sha256:3a0dea6ad8b55278685db58aca6e37dc4ba04056831d45bef3aaeafdca43cac6"

type Scheduler struct {
	ctx         context.Context
	run         func(context.Context, string) error
	mu          sync.Mutex
	task, state string
	due         time.Time
}

func newScheduler(ctx context.Context, run func(context.Context, string) error) *Scheduler {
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
	kubectl, err := exec.LookPath("kubectl")
	if err != nil {
		return nil, fmt.Errorf("kubectl unavailable")
	}
	return newScheduler(ctx, func(ctx context.Context, task string) error {
		return submit(ctx, ax, kubectl, cluster, kubeconfig, task)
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
	return fmt.Sprintf("%s: %s (due %s UTC)", s.task, s.state, s.due.UTC().Format("2006-01-02 15:04:05"))
}
func (s *Scheduler) schedule(delay time.Duration) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx.Err() != nil {
		return "Scheduler is stopped"
	}
	if s.state == "pending" || s.state == "submitting" {
		return "Already scheduled: " + s.status()
	}
	s.due = time.Now().Add(delay)
	s.task = fmt.Sprintf("lab04-report-%d", time.Now().UnixNano())
	s.state = "pending"
	task := s.task
	go func() {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-s.ctx.Done():
			s.finish("cancelled")
			return
		case <-timer.C:
		}
		if s.ctx.Err() != nil {
			s.finish("cancelled")
			return
		}
		s.finish("submitting")
		ctx, cancel := context.WithTimeout(s.ctx, 2*time.Minute)
		defer cancel()
		if err := s.run(ctx, task); err != nil {
			s.finish("submission failed; inspect AX task before retrying")
			return
		}
		s.finish("submitted; verify report in AX Studio or ax ssh")
	}()
	return s.status()
}
func (s *Scheduler) finish(state string) { s.mu.Lock(); defer s.mu.Unlock(); s.state = state }

func report(raw []byte, now time.Time) ([]byte, error) {
	var pods struct {
		Items []struct {
			Status struct {
				Phase string `json:"phase"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &pods); err != nil {
		return nil, err
	}
	if pods.Items == nil {
		return nil, fmt.Errorf("missing pod items")
	}
	phases := map[string]int{}
	for _, pod := range pods.Items {
		phase := pod.Status.Phase
		if phase == "" {
			phase = "Unknown"
		}
		phases[phase]++
	}
	return json.MarshalIndent(map[string]any{"observed_at": now.UTC(), "total_pods": len(pods.Items), "pod_phases": phases}, "", "  ")
}

func manifest(task string, summary []byte) ([]byte, error) {
	return json.Marshal(map[string]any{
		"apiVersion": "ax.io/v1alpha1", "kind": "Task",
		"metadata": map[string]any{"name": task, "atespace": "default"},
		"spec": map[string]any{
			"profile": map[string]any{"image": runnerImage}, "debug": true,
			"commands": []string{"sh", "-c", `printf '%s\n' "$CLUSTER_REPORT" > /workspace/cluster-report.json && cat /workspace/cluster-report.json && sleep 600`},
			"env":      []map[string]string{{"name": "CLUSTER_REPORT", "value": string(summary)}},
		},
	})
}

func submit(ctx context.Context, ax, kubectl, cluster, kubeconfig, task string) error {
	kargs := []string{"--context", cluster}
	if kubeconfig != "" {
		kargs = append(kargs, "--kubeconfig", kubeconfig)
	}
	raw, err := exec.CommandContext(ctx, kubectl, append(kargs, "get", "pods", "-A", "-o", "json")...).Output()
	if err != nil {
		return err
	}
	summary, err := report(raw, time.Now())
	if err != nil {
		return err
	}
	data, err := manifest(task, summary)
	if err != nil {
		return err
	}
	command := func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, ax, append([]string{"--context", cluster}, args...)...)
		if kubeconfig != "" {
			cmd.Env = append(cmd.Environ(), "KUBECONFIG="+kubeconfig)
		}
		return cmd
	}
	apply := command("apply", "-f", "-")
	apply.Stdin = bytes.NewReader(data)
	if err = apply.Run(); err != nil {
		return err
	}
	return command("resume", "task", task).Run()
}
