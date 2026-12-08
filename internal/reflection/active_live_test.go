//go:build live

package reflection

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/dstekanov/alwayson-learn/internal/catalog"
	"github.com/dstekanov/alwayson-learn/internal/gemini"
	"github.com/dstekanov/alwayson-learn/internal/issue"
	mcpclient "github.com/dstekanov/alwayson-learn/internal/mcp/client"
	"github.com/dstekanov/alwayson-learn/internal/observe"
	"github.com/dstekanov/alwayson-learn/internal/prompt"
	"github.com/dstekanov/alwayson-learn/internal/usage"
	"github.com/dstekanov/alwayson-learn/internal/xray"
)

func TestLiveActiveIssueReflection(t *testing.T) {
	before := kubectlContext(t)
	if before != "docker-desktop" {
		t.Fatalf("kubectl context = %s", before)
	}
	key := loadEnvKey(t, "../../.env")
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	kindErr := exec.Command("kubectl", "--context", "kind-alwayson-learn", "--request-timeout=8s", "get", "--raw=/readyz").Run()
	if kindErr != nil {
		t.Logf("BLOCKER kind API is not ready: %v", kindErr)
	} else {
		t.Log("kind API answered readyz")
	}
	log := zerolog.New(os.Stderr)
	mgr := mcpclient.Dial(ctx, []mcpclient.ServerSpec{{Name: "xray", URL: "http://127.0.0.1:18086/mcp"}}, log, mcpclient.Options{Timeout: 15 * time.Second})
	t.Cleanup(func() { _ = mgr.Close() })
	mgr.Wait(ctx)
	client := xray.New(mgr, "xray", "catalog", "session", log)
	loader := prompt.New(prompt.Options{Store: prompt.XRay{Client: client}, Map: "session", Key: "reflection-system-prompt", TTL: time.Minute, Log: log})
	loaded, err := loader.Load(ctx)
	if err != nil || loaded.Status != prompt.StatusOK {
		t.Logf("BLOCKER x-ray prompt load status=%s err=%v", loaded.Status, err)
	} else {
		t.Logf("xray prompt version=%s hash=%s source=%s", loaded.Version, loaded.Hash, loaded.Source)
	}
	rawPrompt, err := os.ReadFile("../../docs/reflection-system-prompt.md")
	if err != nil {
		t.Fatal(err)
	}
	referencePrompt := strings.TrimSpace(string(rawPrompt))
	gen, err := gemini.NewGenerator(key, log)
	if err != nil {
		t.Fatal(err)
	}
	store := issue.NewStore()
	meter := usage.New(usage.Config{Namespace: "alwayson-learn", Workspace: "kind-alwayson-learn", Log: zerolog.Nop()})
	health := NewHealthStore()
	runner := New(Config{
		Model: gemini.GenerateModel, Workspace: "kind-alwayson-learn", Cluster: "https://127.0.0.1:62961",
		MemoryMap: "session", Now: time.Now,
		PassTimeout: 6 * time.Minute, CallTimeout: 2 * time.Minute,
		IssueDebounce: time.Second, CriticalBypass: true,
		MaxTurns: 10, MaxToolCalls: 16,
		Prompts: textPrompt{prompt.Loaded{Status: prompt.StatusOK, Text: referencePrompt, Hash: prompt.Hash(referencePrompt), Source: "reference-file"}},
	}, Deps{
		Model: GeminiModel{Gen: gen}, Memory: client, Issues: store, Events: observe.NewEventLog(0),
		Services: observe.NewServiceCache(0), Health: health, Usage: meter,
	}, log)
	store.OnChange(runner.NotifyIssueChange)
	runner.ctx = ctx
	t.Cleanup(runner.stopDebounce)
	now := time.Now().UTC()
	opened := store.OpenOrAppend(issue.Key{
		Workspace: "kind-alwayson-learn", Cluster: "https://127.0.0.1:62961", Service: "web-0", Reason: "LearnRestart",
		InvolvedKind: "Pod", InvolvedNamespace: "alwayson-learn", InvolvedName: "web-0",
	}, "live", issue.ServiceInfo{Name: "web-0"}, issue.EventRef{EventUID: "live-active-1", Count: 2, Reason: "LearnRestart"}, issue.Critical, now)
	deadline := time.Now().Add(7 * time.Minute)
	var rec HealthRecord
	for time.Now().Before(deadline) {
		_, records, _ := health.Health()
		if len(records) > 0 {
			if trigger, _ := records[0]["trigger"].(string); trigger == triggerIssueChange {
				break
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	status, records, _ := health.Health()
	if len(records) == 0 {
		t.Fatal("issue change did not start a reflection pass")
	}
	t.Logf("status=%s trigger=%v summary=%v source=%v error=%v submitted=%v", status, records[0]["trigger"], records[0]["summary"], records[0]["summary_source"], records[0]["last_error"], records[0]["submitted"])
	t.Logf("usage=%s", mustJSON(meter.Snapshot()))
	if records[0]["trigger"] != triggerIssueChange {
		t.Fatalf("trigger = %v", records[0]["trigger"])
	}
	t.Logf("trajectory=%v", records[0]["trajectory"])
	if status == statusFailed || records[0]["submitted"] != true {
		t.Fatalf("reflection did not finish: status=%s submitted=%v error=%v", status, records[0]["submitted"], records[0]["last_error"])
	}
	if status == statusReviewed {
		summary, _ := records[0]["summary"].(string)
		if claimsHealthy(summary, FactsFromIssues("current", []issue.Issue{opened.Issue})) {
			t.Fatal("reviewed a healthy claim while a critical issue is open")
		}
	}
	if records[0]["submitted"] != true && records[0]["memory_written"] != nil {
		if n, ok := records[0]["memory_written"].(float64); ok && n > 0 {
			t.Fatal("memory was written without a validated submit")
		}
	}
	snap := meter.Snapshot()
	var reflected bool
	for _, model := range snap.Models {
		if model.Model == gemini.GenerateModel && model.Requests > 0 {
			reflected = true
			t.Logf("reflection requests=%d input=%d output=%d thinking=%d unknown=%d cost_status=%s", model.Requests, model.Input, model.Output, model.Thinking, model.UnknownUsage, model.CostStatus)
		}
	}
	if !reflected {
		t.Fatal("no " + gemini.GenerateModel + " usage was recorded")
	}
	_ = rec
	if after := kubectlContext(t); after != before {
		t.Fatalf("kubectl context changed from %s to %s", before, after)
	}
	if strings.Contains(string(mustJSON(meter.Snapshot())), key) {
		t.Fatal("usage snapshot contains the API key")
	}
}

// TestLiveFlashPreviewReflection checks gemini-3-flash-preview on the
// existing loop. It does not change the default reflection model.
func TestLiveFlashPreviewReflection(t *testing.T) {
	before := kubectlContext(t)
	if before != "docker-desktop" {
		t.Fatalf("kubectl context = %s", before)
	}
	key := loadEnvKey(t, "../../.env")
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	log := zerolog.New(os.Stderr)
	mgr := mcpclient.Dial(ctx, []mcpclient.ServerSpec{{Name: "xray", URL: "http://127.0.0.1:18086/mcp"}}, log, mcpclient.Options{Timeout: 15 * time.Second})
	t.Cleanup(func() { _ = mgr.Close() })
	mgr.Wait(ctx)
	client := xray.New(mgr, "xray", "catalog", "session", log)
	loader := prompt.New(prompt.Options{Store: prompt.XRay{Client: client}, Map: "session", Key: "reflection-system-prompt", TTL: time.Minute, Log: log})
	loaded, loadErr := loader.Load(ctx)
	if loadErr != nil || loaded.Status != prompt.StatusOK {
		t.Logf("BLOCKER x-ray prompt load status=%s err=%v", loaded.Status, loadErr)
	} else {
		t.Logf("xray prompt version=%s hash=%s source=%s bytes=%d", loaded.Version, loaded.Hash, loaded.Source, len(loaded.Text))
	}
	rawPrompt, err := os.ReadFile("../../docs/reflection-system-prompt.md")
	if err != nil {
		t.Fatal(err)
	}
	referencePrompt := strings.TrimSpace(string(rawPrompt))
	gen, err := gemini.NewGenerator(key, log)
	if err != nil {
		t.Fatal(err)
	}
	probeCtx, probeCancel := context.WithTimeout(ctx, 2*time.Minute)
	probeStart := time.Now()
	probe, probeErr := gen.Generate(probeCtx, gemini.GenerateRequest{
		Model:  "gemini-3-flash-preview",
		System: "You may call get_issues to read open issues.",
		Turns:  []gemini.Turn{{Role: "user", Text: "Call get_issues once, then stop."}},
		Tools: []gemini.Tool{{
			Name: "get_issues", Description: "Read open issues for this workspace.",
			Schema: map[string]any{"type": "object", "properties": map[string]any{"limit": map[string]any{"type": "integer"}}},
		}},
	})
	probeCancel()
	names := make([]string, 0, len(probe.Calls))
	for _, call := range probe.Calls {
		names = append(names, call.Name)
	}
	t.Logf("tool probe mode=AUTO elapsed_ms=%d err=%v reported=%s calls=%v input=%d output=%d thinking=%d", time.Since(probeStart).Milliseconds(), probeErr, probe.ReportedModel, names, probe.InputTokens, probe.OutputTokens, probe.ThinkingTokens)
	if probeErr != nil || len(probe.Calls) == 0 {
		t.Fatalf("gemini-3-flash-preview did not demonstrate tool calling: err=%v calls=%v", probeErr, names)
	}
	nodes, err := catalog.LoadFile("../../testdata/xray/catalog.json", "catalog")
	if err != nil {
		t.Fatal(err)
	}
	cat := catalog.NewStore()
	cat.Replace(catalog.Snapshot{Source: "file", Map: "catalog", Nodes: nodes})
	store := issue.NewStore()
	events := observe.NewEventLog(0)
	now := time.Now().UTC()
	opened := store.OpenOrAppend(issue.Key{
		Workspace: "kind-alwayson-learn", Cluster: "https://127.0.0.1:62961", Service: "web-0", Reason: "LearnRestart",
		InvolvedKind: "Pod", InvolvedNamespace: "alwayson-learn", InvolvedName: "web-0",
	}, "live", issue.ServiceInfo{Name: "web-0"}, issue.EventRef{EventUID: "live-flash-1", Count: 4, Reason: "LearnRestart"}, issue.Critical, now)
	events.Observe(observe.EventRecord{
		Workspace: "kind-alwayson-learn", Cluster: "https://127.0.0.1:62961", UID: "live-flash-1",
		Reason: "LearnRestart", Message: "synthetic warning for the model check", Service: "web-0",
		InvolvedKind: "Pod", InvolvedNamespace: "alwayson-learn", InvolvedName: "web-0", SeriesCount: 4, LastSeen: now,
	})
	run := func(name string, loaded prompt.Loaded, meter *usage.Tracker) {
		t.Helper()
		health := NewHealthStore()
		runner := New(Config{
			Model: "gemini-3-flash-preview", Workspace: "kind-alwayson-learn", Cluster: "https://127.0.0.1:62961",
			MemoryMap: "session", Now: time.Now, PassTimeout: 5 * time.Minute, CallTimeout: 2 * time.Minute,
			MaxTurns: 10, MaxToolCalls: 16,
			Prompts: textPrompt{loaded},
		}, Deps{
			Model: GeminiModel{Gen: gen}, Memory: client, Issues: store, Events: events,
			Services: observe.NewServiceCache(0), Catalog: cat, Health: health, Usage: meter,
		}, log)
		rec, runErr := runner.RunPass(ctx, triggerManual)
		status, _, _ := health.Health()
		t.Logf("%s status=%s submitted=%v source=%s summary=%q err=%v duration_ms=%d turns=%d tools=%d requests=%d input=%d output=%d cost=%.6f reported=%s memory_written=%d",
			name, status, rec.Submitted, rec.SummarySource, rec.Summary, runErr, rec.Duration.Milliseconds(), rec.Turns, rec.ToolCalls, rec.Requests, rec.InputTokens, rec.OutputTokens, rec.EstimatedCost, rec.ReportedModel, rec.MemoryWritten)
		t.Logf("%s trajectory=%s", name, strings.Join(rec.Trajectory, " | "))
		t.Logf("%s usage=%s", name, mustJSON(meter.Snapshot()))
		if runErr != nil || !rec.Submitted || status == statusFailed {
			t.Fatalf("%s reflection did not submit: status=%s err=%v", name, status, runErr)
		}
		if claimsHealthy(rec.Summary, FactsFromIssues("current", []issue.Issue{opened.Issue})) && rec.SummarySource != "deterministic" {
			t.Fatalf("%s claimed healthy while a critical issue is open: %s", name, rec.Summary)
		}
		if strings.Contains(string(mustJSON(meter.Snapshot())), key) {
			t.Fatal("usage snapshot contains the API key")
		}
	}
	run("reference-prompt", prompt.Loaded{Status: prompt.StatusOK, Text: referencePrompt, Hash: prompt.Hash(referencePrompt), Source: "reference-file"}, usage.New(usage.Config{Namespace: "alwayson-learn", Workspace: "flash-preview-reference", Log: zerolog.Nop()}))
	if loadErr != nil || loaded.Status != prompt.StatusOK || strings.TrimSpace(loaded.Text) == "" {
		t.Fatal("x-ray reflection prompt is not available for the second pass")
	}
	run("xray-prompt", loaded, usage.New(usage.Config{Namespace: "alwayson-learn", Workspace: "flash-preview-xray", Log: zerolog.Nop()}))
	if after := kubectlContext(t); after != before {
		t.Fatalf("kubectl context changed from %s to %s", before, after)
	}
}
