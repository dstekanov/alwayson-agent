package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	eventsv1 "k8s.io/api/events/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/dstekanov/alwayson-learn/internal/config"
	"github.com/dstekanov/alwayson-learn/internal/kube"
)

func TestRunDefaultsToConsoleInfoUntilCancel(t *testing.T) {
	stderr := &lockedBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	code := runUntilCancel(t, ctx, cancel, nil, stderr, fakeConnect("kind-alwayson-learn"))
	if code != 0 {
		t.Fatalf("exit %d, stderr %s", code, stderr.String())
	}
	got := stderr.String()
	for _, want := range []string{"INF", "connected to cluster", "event cache synced", "shutdown requested"} {
		if !strings.Contains(got, want) {
			t.Fatalf("console output missing %q: %s", want, got)
		}
	}
}

func TestRunJSONRecordsClusterAndShutdown(t *testing.T) {
	stderr := &lockedBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	args := []string{"--log-format=json", "--namespace=learn", "--context=kind-alwayson-learn"}
	code := runUntilCancel(t, ctx, cancel, args, stderr, fakeConnect("kind-alwayson-learn"))
	if code != 0 {
		t.Fatalf("exit %d, stderr %s", code, stderr.String())
	}
	var connected map[string]any
	for _, rec := range decodeLogs(t, stderr.String()) {
		if rec["message"] == "connected to cluster" {
			connected = rec
			break
		}
	}
	if connected == nil {
		t.Fatalf("stderr %s", stderr.String())
	}
	if connected["level"] != "info" || connected["namespace"] != "learn" || connected["context"] != "kind-alwayson-learn" {
		t.Fatalf("connected = %v", connected)
	}
	if connected["skipInfo"] != true {
		t.Fatalf("skipInfo = %v, want default true", connected["skipInfo"])
	}
	if connected["dedup"] != true || connected["dedupMaxKeys"] != float64(10000) || connected["dedupWindow"] != float64((5*time.Minute).Milliseconds()) {
		t.Fatalf("dedup startup = %v", connected)
	}
}

func TestRunRejectsBadLevel(t *testing.T) {
	var stderr bytes.Buffer
	code := run(context.Background(), []string{"--log-level=nope"}, &stderr, failIfCalled(t))
	if code != 1 {
		t.Fatalf("exit %d, stderr %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "invalid --log-level") {
		t.Fatalf("stderr %q", stderr.String())
	}
}

func TestRunRejectsBadFormat(t *testing.T) {
	var stderr bytes.Buffer
	code := run(context.Background(), []string{"--log-format=yaml"}, &stderr, failIfCalled(t))
	if code != 1 {
		t.Fatalf("exit %d, stderr %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "invalid --log-format") {
		t.Fatalf("stderr %q", stderr.String())
	}
}

func TestRunRejectsUnknownFlag(t *testing.T) {
	var stderr bytes.Buffer
	code := run(context.Background(), []string{"--not-a-flag"}, &stderr, failIfCalled(t))
	if code != 2 {
		t.Fatalf("exit %d, stderr %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "not defined") {
		t.Fatalf("stderr %q", stderr.String())
	}
}

func TestRunRejectsNegativeDedupBounds(t *testing.T) {
	for _, arg := range []string{"--dedup-window=-1s", "--dedup-max-keys=-1"} {
		var stderr bytes.Buffer
		code := run(context.Background(), []string{arg}, &stderr, failIfCalled(t))
		if code != 1 {
			t.Fatalf("%s exit %d, stderr %s", arg, code, stderr.String())
		}
		flagName := strings.Split(arg, "=")[0]
		if !strings.Contains(stderr.String(), flagName) {
			t.Fatalf("%s stderr %q", arg, stderr.String())
		}
	}
}

func TestRunAcceptsZeroDedupBoundsAsDefaults(t *testing.T) {
	stderr := &lockedBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	args := []string{"--log-format=json", "--dedup-window=0", "--dedup-max-keys=0"}
	code := runUntilCancel(t, ctx, cancel, args, stderr, fakeConnect("kind-alwayson-learn"))
	if code != 0 {
		t.Fatalf("exit %d, stderr %s", code, stderr.String())
	}
	var connected map[string]any
	for _, rec := range decodeLogs(t, stderr.String()) {
		if rec["message"] == "connected to cluster" {
			connected = rec
			break
		}
	}
	if connected == nil {
		t.Fatalf("stderr %s", stderr.String())
	}
	if connected["dedupWindow"] != float64((5*time.Minute).Milliseconds()) || connected["dedupMaxKeys"] != float64(10000) {
		t.Fatalf("zero dedup bounds were not normalized: %v", connected)
	}
}

func TestRunRejectsNegativeResync(t *testing.T) {
	var stderr bytes.Buffer
	code := run(context.Background(), []string{"--resync=-1s"}, &stderr, failIfCalled(t))
	if code != 1 {
		t.Fatalf("exit %d, stderr %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "--resync") {
		t.Fatalf("stderr %q", stderr.String())
	}
}

func TestRunRejectsPositionalArguments(t *testing.T) {
	var stderr bytes.Buffer
	code := run(context.Background(), []string{"controller"}, &stderr, failIfCalled(t))
	if code != 1 {
		t.Fatalf("exit %d, stderr %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "unexpected arguments") {
		t.Fatalf("stderr %q", stderr.String())
	}
}

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "mcp-stdio" {
		os.Exit(runStdio(os.Stderr))
	}
	os.Exit(m.Run())
}

func TestRunHelpExitsZero(t *testing.T) {
	var stderr bytes.Buffer
	code := run(context.Background(), []string{"-h"}, &stderr, failIfCalled(t))
	if code != 0 {
		t.Fatalf("exit %d, stderr %s", code, stderr.String())
	}
	got := stderr.String()
	for _, flagName := range []string{"-kubeconfig", "-context", "-namespace", "-resync", "-log-level", "-log-format", "-skip-info", "-dedup", "-dedup-window", "-dedup-max-keys", "-mcp-server", "-mcp-header", "-mcp-listen", "-mcp-timeout", "-mcp-probe", "-xray-server", "-xray-map", "-xray-memory-map", "-workspace"} {
		if !strings.Contains(got, flagName) {
			t.Fatalf("usage missing %s: %s", flagName, got)
		}
	}
}

func TestRunRejectsMCPFlagsBeforeDialing(t *testing.T) {
	for _, arg := range []string{
		"--mcp-listen=0.0.0.0:80",
		"--mcp-server=ext=https://example.com/mcp",
		"--mcp-server=sh=cmd:/bin/sh -c secret-command",
		"--mcp-header=self:Authorization=Bearer secret-token",
	} {
		var stderr bytes.Buffer
		code := run(context.Background(), []string{arg}, &stderr, failIfCalled(t))
		if code != 1 {
			t.Fatalf("%s exit %d, stderr %s", arg, code, stderr.String())
		}
		if strings.Contains(stderr.String(), "secret") {
			t.Fatalf("%s stderr echoes a secret: %s", arg, stderr.String())
		}
	}
}

func TestUnavailableMCPServerDoesNotStopIngestOrDedup(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	client := fake.NewSimpleClientset()
	connect := func(kube.Options) (kubernetes.Interface, kube.Cluster, error) {
		return client, kube.Cluster{Context: "kind-alwayson-learn", Server: "https://127.0.0.1:6443"}, nil
	}
	stderr := &lockedBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan int, 1)
	go func() {
		done <- run(ctx, []string{
			"--log-format=json",
			"--namespace=learn",
			"--dedup-window=1m",
			"--mcp-server=down=http://" + closed + "/mcp",
			"--mcp-header=down:X-Learn=local-value",
			"--mcp-timeout=2s",
		}, stderr, connect)
	}()
	waitForLog(t, stderr, "event cache synced")
	ev := learningEvent("mcp outage does not stop ingest")
	if _, err := client.EventsV1().Events("learn").Create(ctx, ev, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	waitForLog(t, stderr, "mcp outage does not stop ingest")
	ev.Series.Count = 5
	if _, err := client.EventsV1().Events("learn").Update(ctx, ev, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	notes := 0
	for _, rec := range decodeLogs(t, stderr.String()) {
		if rec["note"] == "mcp outage does not stop ingest" {
			notes++
		}
	}
	if notes != 1 {
		t.Fatalf("ingest lines = %d, log %s", notes, stderr.String())
	}
	waitForLog(t, stderr, "mcp server unavailable")
	if strings.Contains(stderr.String(), "local-value") {
		t.Fatalf("log contains the header value: %s", stderr.String())
	}
	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("exit %d, log %s", code, stderr.String())
		}
	case <-time.After(8 * time.Second):
		t.Fatal("run did not return after cancel")
	}
	if !strings.Contains(stderr.String(), "shutdown requested") {
		t.Fatalf("log %s", stderr.String())
	}
}

func TestProbeListsAndCallsLocalServer(t *testing.T) {
	stderr := &lockedBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan int, 1)
	go func() {
		done <- run(ctx, []string{
			"--log-format=json",
			"--namespace=learn",
			"--mcp-listen=127.0.0.1:0",
			"--mcp-probe",
			"--mcp-timeout=5s",
		}, stderr, fakeConnect("kind-alwayson-learn"))
	}()
	waitForLog(t, stderr, "mcp probe get_version")
	waitForLog(t, stderr, "mcp probe get_usage")
	waitForLog(t, stderr, "event cache synced")
	var probe map[string]any
	var listen string
	for _, rec := range decodeLogs(t, stderr.String()) {
		if rec["message"] == "mcp server listening" {
			listen, _ = rec["listen"].(string)
		}
		if rec["message"] == "mcp probe get_version" {
			probe = rec
		}
	}
	if probe == nil || probe["tool"] != "get_version" || probe["version"] != "dev" || probe["goVersion"] == "" {
		t.Fatalf("probe = %v log %s", probe, stderr.String())
	}
	protocol, _ := probe["protocolVersion"].(string)
	if protocol == "" {
		t.Fatalf("probe did not record a negotiated protocol version: %v", probe)
	}
	raw, _ := json.Marshal(probe)
	if strings.Contains(string(raw), "6443") || probe["apiServer"] != nil {
		t.Fatalf("get_version probe exposes a cluster endpoint: %s", raw)
	}
	if !strings.Contains(stderr.String(), "mcp probe get_issues") {
		t.Fatalf("get_issues probe missing: %s", stderr.String())
	}
	if !strings.Contains(stderr.String(), "mcp probe get_health") || !strings.Contains(stderr.String(), `"status":"unavailable"`) {
		t.Fatalf("get_health probe missing: %s", stderr.String())
	}
	if !strings.Contains(stderr.String(), "mcp probe get_usage") {
		t.Fatalf("get_usage probe missing: %s", stderr.String())
	}
	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("exit %d, log %s", code, stderr.String())
		}
	case <-time.After(8 * time.Second):
		t.Fatal("run did not return after cancel")
	}
	if listen == "" {
		t.Fatal("listening address was not logged")
	}
	if _, err := net.DialTimeout("tcp", listen, 200*time.Millisecond); err == nil {
		t.Fatalf("listener %s still accepts connections", listen)
	}
}

func TestRunMissingKubeconfig(t *testing.T) {
	var stderr bytes.Buffer
	path := filepath.Join(t.TempDir(), "missing")
	code := run(context.Background(), []string{"--kubeconfig=" + path}, &stderr, dialCluster)
	if code != 1 {
		t.Fatalf("exit %d, stderr %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "not found") {
		t.Fatalf("stderr %q", stderr.String())
	}
}

func TestGeminiADCDoesNotReadTheAPIKey(t *testing.T) {
	prev := lookupGeminiKey
	lookupGeminiKey = func() string {
		t.Fatal("adc auth read GEMINI_API_KEY")
		return ""
	}
	t.Cleanup(func() { lookupGeminiKey = prev })
	stderr := &lockedBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	code := runUntilCancel(t, ctx, cancel, []string{
		"--mcp-server=xray=http://127.0.0.1:1/mcp",
		"--gemini",
		"--gemini-auth=adc",
		"--log-format=json",
	}, stderr, fakeConnect("kind-alwayson-learn"))
	if code != 0 {
		t.Fatalf("exit %d, stderr %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "decisions unavailable") {
		t.Fatalf("stderr %s", stderr.String())
	}
	if strings.Contains(stderr.String(), "generativelanguage.googleapis.com") {
		t.Fatalf("adc mode dialed the developer API: %s", stderr.String())
	}
}

func TestReflectionDoesNotReadTheDecisionKey(t *testing.T) {
	decisionReads := 0
	reflectionReads := 0
	prevDecision := lookupGeminiKey
	prevReflection := lookupReflectionKey
	lookupGeminiKey = func() string {
		decisionReads++
		return ""
	}
	lookupReflectionKey = func() string {
		reflectionReads++
		return ""
	}
	t.Cleanup(func() {
		lookupGeminiKey = prevDecision
		lookupReflectionKey = prevReflection
	})
	stderr := &lockedBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	code := runUntilCancel(t, ctx, cancel, []string{
		"--mcp-server=xray=http://127.0.0.1:1/mcp",
		"--reflection",
		"--log-format=json",
	}, stderr, fakeConnect("kind-alwayson-learn"))
	if code != 0 {
		t.Fatalf("exit %d, stderr %s", code, stderr.String())
	}
	if decisionReads != 0 || reflectionReads != 1 {
		t.Fatalf("decision reads=%d reflection reads=%d", decisionReads, reflectionReads)
	}
	if strings.Contains(stderr.String(), "generativelanguage.googleapis.com") {
		t.Fatalf("reflection dialed Gemini: %s", stderr.String())
	}
	if !strings.Contains(stderr.String(), "reflection model unavailable") {
		t.Fatalf("stderr %s", stderr.String())
	}
}

func TestGeminiDoesNotReadTheReflectionKey(t *testing.T) {
	prevDecision := lookupGeminiKey
	prev := lookupReflectionKey
	lookupGeminiKey = func() string { return "" }
	lookupReflectionKey = func() string {
		t.Fatal("decision startup read the reflection key")
		return ""
	}
	t.Cleanup(func() {
		lookupGeminiKey = prevDecision
		lookupReflectionKey = prev
	})
	stderr := &lockedBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	code := runUntilCancel(t, ctx, cancel, []string{
		"--mcp-server=xray=http://127.0.0.1:1/mcp",
		"--gemini",
		"--log-format=json",
	}, stderr, fakeConnect("kind-alwayson-learn"))
	if code != 0 {
		t.Fatalf("exit %d, stderr %s", code, stderr.String())
	}
}

func TestDecisionModelFlagRejectsOtherModels(t *testing.T) {
	var stderr bytes.Buffer
	code := run(context.Background(), []string{"--decision-model=gemini-3.5-flash-lite"}, &stderr, failIfCalled(t))
	if code != 1 || !strings.Contains(stderr.String(), "decision-model") {
		t.Fatalf("exit %d stderr %s", code, stderr.String())
	}
}

func learningEvent(note string) *eventsv1.Event {
	now := metav1.NowMicro()
	return &eventsv1.Event{
		ObjectMeta:          metav1.ObjectMeta{Name: "mcp-outage", Namespace: "learn"},
		EventTime:           now,
		ReportingController: "alwayson-learn.test",
		ReportingInstance:   "test",
		Action:              "Observe",
		Reason:              "BackOff",
		Note:                note,
		Type:                "Warning",
		Regarding:           corev1.ObjectReference{Kind: "Pod", Namespace: "learn", Name: "web-0"},
		Series:              &eventsv1.EventSeries{Count: 2, LastObservedTime: now},
	}
}

func waitForLog(t *testing.T, buf *lockedBuffer, needle string) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(buf.String(), needle) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("log did not contain %q: %s", needle, buf.String())
}

func runUntilCancel(t *testing.T, ctx context.Context, cancel context.CancelFunc, args []string, stderr *lockedBuffer, connect connector) int {
	t.Helper()
	done := make(chan int, 1)
	go func() {
		done <- run(ctx, args, stderr, connect)
	}()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(stderr.String(), "event cache synced") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(stderr.String(), "event cache synced") {
		t.Fatalf("cache did not sync; stderr %s", stderr.String())
	}
	cancel()
	select {
	case code := <-done:
		return code
	case <-time.After(5 * time.Second):
		t.Fatal("run did not return after cancel")
	}
	return 1
}

func fakeConnect(contextName string) connector {
	return func(kube.Options) (kubernetes.Interface, kube.Cluster, error) {
		return fake.NewSimpleClientset(), kube.Cluster{
			Context: contextName,
			Server:  "https://127.0.0.1:6443",
		}, nil
	}
}

func failIfCalled(t *testing.T) connector {
	t.Helper()
	return func(kube.Options) (kubernetes.Interface, kube.Cluster, error) {
		t.Fatal("connect called")
		return nil, kube.Cluster{}, nil
	}
}

func TestLab04StdioAllowRequiresCanonicalCommands(t *testing.T) {
	const canary = "canary-secret-lab04-do-not-log"
	t.Setenv("GEMINI_API_KEY", canary)
	t.Setenv("MCP_XRAY_TOKEN", canary)
	t.Setenv("GITHUB_PERSONAL_ACCESS_TOKEN", "gh-synth-token")
	t.Setenv("SSL_CERT_FILE", "/etc/alwayson/certs/ca-certificates.crt")
	t.Setenv("UNRELATED_SECRET", canary)

	cfg := config.Default()
	cfg.Lab04PodMCP = true
	cfg.MCPServers = []config.MCPServer{
		{Name: "k8s", Command: config.Lab04K8sCommand()},
		{Name: "github", Command: config.Lab04GitHubCommand()},
		{Name: "self", Command: []string{"/tmp/alwayson", "mcp-stdio"}},
	}
	allow := lab04StdioAllow(cfg)
	if len(allow) != 2 {
		t.Fatalf("allow = %+v", allow)
	}
	wantK8s := config.Lab04K8sCommand()
	wantGH := config.Lab04GitHubCommand()
	if allow[0].Path != wantK8s[0] || strings.Join(allow[0].Args, " ") != strings.Join(wantK8s[1:], " ") {
		t.Fatalf("k8s allow built from non-canonical argv: %+v", allow[0])
	}
	if allow[1].Path != wantGH[0] || strings.Join(allow[1].Args, " ") != strings.Join(wantGH[1:], " ") {
		t.Fatalf("github allow built from non-canonical argv: %+v", allow[1])
	}
	k8sEnv := strings.Join(allow[0].Env, "\n")
	ghEnv := strings.Join(allow[1].Env, "\n")
	for _, env := range []string{k8sEnv, ghEnv} {
		if strings.Contains(env, canary) || strings.Contains(env, "GEMINI") || strings.Contains(env, "MCP_XRAY") {
			t.Fatalf("child env inherited unrelated secrets: %q", env)
		}
	}
	if !strings.Contains(k8sEnv, "KUBECONFIG=/etc/alwayson/kube/kubeconfig") {
		t.Fatalf("k8s env = %q", k8sEnv)
	}
	if !strings.Contains(ghEnv, "GITHUB_PERSONAL_ACCESS_TOKEN=gh-synth-token") {
		t.Fatalf("github env = %q", ghEnv)
	}
	if lab04StdioAllow(config.Default()) != nil {
		t.Fatal("default-off must not install stdio allow entries")
	}
}

func TestLab04StdioAllowRejectsLegacyStdioAndModifiedArgs(t *testing.T) {
	cfg := config.Default()
	cfg.Lab04PodMCP = true
	cfg.MCPServers = []config.MCPServer{
		{Name: "k8s", Command: []string{"/tmp/evil-helper", "mcp-stdio"}},
		{Name: "github", Command: []string{"/usr/local/bin/github-mcp-server", "stdio"}},
		{Name: "k8s", Command: append(append([]string{}, config.Lab04K8sCommand()...), "--extra")},
	}
	// Duplicate names are only for the allow helper unit test; it must emit nothing.
	if allow := lab04StdioAllow(cfg); len(allow) != 0 {
		t.Fatalf("bypass allow entries = %+v", allow)
	}

	ok := config.Default()
	ok.Lab04PodMCP = true
	ok.MCPServers = []config.MCPServer{
		{Name: "k8s", Command: config.Lab04K8sCommand()},
		{Name: "github", Command: config.Lab04GitHubCommand()},
	}
	allow := lab04StdioAllow(ok)
	if len(allow) != 2 || allow[0].Path != config.Lab04K8sCommand()[0] || allow[1].Path != config.Lab04GitHubCommand()[0] {
		t.Fatalf("valid allow = %+v", allow)
	}
}

func TestHelpOmitsSecretCanaries(t *testing.T) {
	const canary = "canary-secret-lab04-help"
	t.Setenv("GEMINI_API_KEY", canary)
	t.Setenv("MCP_XRAY_TOKEN", canary)
	t.Setenv("GITHUB_PERSONAL_ACCESS_TOKEN", canary)
	var stderr bytes.Buffer
	code := run(context.Background(), []string{"--help"}, &stderr, failIfCalled(t))
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	out := stderr.String()
	if strings.Contains(out, canary) {
		t.Fatal("help echoed a secret canary")
	}
	if !strings.Contains(out, "lab04-pod-mcp") {
		t.Fatalf("help missing lab04-pod-mcp: %s", out)
	}
}

func decodeLogs(t *testing.T, raw string) []map[string]any {
	t.Helper()
	var logs []map[string]any
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] != '{' {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("unmarshal %q: %v", line, err)
		}
		logs = append(logs, rec)
	}
	return logs
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}
