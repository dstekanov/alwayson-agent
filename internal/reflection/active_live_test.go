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
		if model.Model == "gemini-3.8-flash" && model.Requests > 0 {
			reflected = true
			t.Logf("reflection requests=%d input=%d output=%d thinking=%d unknown=%d cost_status=%s", model.Requests, model.Input, model.Output, model.Thinking, model.UnknownUsage, model.CostStatus)
		}
	}
	if !reflected {
		t.Fatal("no gemini-3.8-flash usage was recorded")
	}
	_ = rec
	if after := kubectlContext(t); after != before {
		t.Fatalf("kubectl context changed from %s to %s", before, after)
	}
	if strings.Contains(string(mustJSON(meter.Snapshot())), key) {
		t.Fatal("usage snapshot contains the API key")
	}
}
