package config

import (
	"flag"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDefaultWatchesAllNamespacesAndSkipsNormalAdds(t *testing.T) {
	cfg := Default()
	if cfg.Kubeconfig != "" || cfg.Context != "" || cfg.Namespace != "" {
		t.Fatalf("connection defaults = %+v, want empty kubeconfig, context, and namespace", cfg)
	}
	if cfg.Resync != 0 {
		t.Fatalf("resync = %s, want 0", cfg.Resync)
	}
	if cfg.LogLevel != "info" || cfg.LogFormat != "console" {
		t.Fatalf("log defaults = %s %s", cfg.LogLevel, cfg.LogFormat)
	}
	if !cfg.SkipInfo {
		t.Fatal("skip-info default wants true so Normal adds are filtered")
	}
	if !cfg.Dedup || cfg.DedupWindow != 5*time.Minute || cfg.DedupMaxKeys != 10000 {
		t.Fatalf("dedup defaults = %v %s %d", cfg.Dedup, cfg.DedupWindow, cfg.DedupMaxKeys)
	}
	if cfg.XRayServer != "xray" || cfg.XRayMap != "catalog" || cfg.XRayMemoryMap != "session" || cfg.Workspace != "" {
		t.Fatalf("xray defaults = %s %s %s %q", cfg.XRayServer, cfg.XRayMap, cfg.XRayMemoryMap, cfg.Workspace)
	}
	if cfg.ThresholdWarning != 0.2 || cfg.ThresholdCritical != 0.5 {
		t.Fatalf("thresholds = %v %v", cfg.ThresholdWarning, cfg.ThresholdCritical)
	}
	if cfg.XRayEnabled() {
		t.Fatal("xray worker wants a configured --mcp-server before it starts")
	}
}

func TestParseFlags(t *testing.T) {
	fs := flag.NewFlagSet("alwayson", flag.ContinueOnError)
	cfg := Default()
	cfg.AddFlags(fs)
	err := fs.Parse([]string{
		"--kubeconfig=/tmp/learn.kubeconfig",
		"--context=kind-alwayson-learn",
		"--namespace=learn",
		"--resync=30s",
		"--log-level=debug",
		"--log-format=json",
		"--skip-info=false",
	})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Kubeconfig != "/tmp/learn.kubeconfig" || cfg.Context != "kind-alwayson-learn" || cfg.Namespace != "learn" {
		t.Fatalf("connection = %+v", cfg)
	}
	if cfg.Resync != 30*time.Second || cfg.LogLevel != "debug" || cfg.LogFormat != "json" || cfg.SkipInfo {
		t.Fatalf("parsed = %+v", cfg)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestParseDedupFlags(t *testing.T) {
	fs := flag.NewFlagSet("alwayson", flag.ContinueOnError)
	cfg := Default()
	cfg.AddFlags(fs)
	if err := fs.Parse([]string{"--dedup=false", "--dedup-window=1m", "--dedup-max-keys=50"}); err != nil {
		t.Fatal(err)
	}
	if cfg.Dedup || cfg.DedupWindow != time.Minute || cfg.DedupMaxKeys != 50 {
		t.Fatalf("parsed dedup = %v %s %d", cfg.Dedup, cfg.DedupWindow, cfg.DedupMaxKeys)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestDedupZeroUsesDefaultAndNegativeIsRejected(t *testing.T) {
	zero := Default()
	zero.DedupWindow = 0
	zero.DedupMaxKeys = 0
	if err := zero.Validate(); err != nil {
		t.Fatal(err)
	}
	if zero.EffectiveDedupWindow() != 5*time.Minute || zero.EffectiveDedupMaxKeys() != 10000 {
		t.Fatalf("effective zero = %s %d", zero.EffectiveDedupWindow(), zero.EffectiveDedupMaxKeys())
	}

	negativeWindow := Default()
	negativeWindow.DedupWindow = -time.Second
	if err := negativeWindow.Validate(); err == nil || !strings.Contains(err.Error(), "--dedup-window") {
		t.Fatalf("window error = %v", err)
	}
	negativeKeys := Default()
	negativeKeys.DedupMaxKeys = -1
	if err := negativeKeys.Validate(); err == nil || !strings.Contains(err.Error(), "--dedup-max-keys") {
		t.Fatalf("max keys error = %v", err)
	}
}

func TestParseMCPFlags(t *testing.T) {
	fs := flag.NewFlagSet("alwayson", flag.ContinueOnError)
	cfg := Default()
	cfg.AddFlags(fs)
	err := fs.Parse([]string{
		"--mcp-server=self=http://127.0.0.1:9",
		"--mcp-server=v6=http://[::1]:9/mcp",
		"--mcp-server=helper=cmd:/tmp/alwayson mcp-stdio",
		"--mcp-header=self:X-Learn=local-value",
		"--mcp-listen=127.0.0.1:0",
		"--mcp-timeout=3s",
		"--mcp-probe",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(cfg.MCPServers) != 3 {
		t.Fatalf("servers = %+v", cfg.MCPServers)
	}
	if cfg.MCPServers[0].URL != "http://127.0.0.1:9/mcp" {
		t.Fatalf("empty path was not rewritten: %q", cfg.MCPServers[0].URL)
	}
	if cfg.MCPServers[1].URL != "http://[::1]:9/mcp" {
		t.Fatalf("v6 url = %q", cfg.MCPServers[1].URL)
	}
	if len(cfg.MCPServers[2].Command) != 2 || cfg.MCPServers[2].Command[1] != "mcp-stdio" {
		t.Fatalf("command = %#v", cfg.MCPServers[2].Command)
	}
	if cfg.MCPListen != "127.0.0.1:0" || !cfg.MCPProbe || cfg.EffectiveMCPTimeout() != 3*time.Second {
		t.Fatalf("listen/probe/timeout = %q %v %s", cfg.MCPListen, cfg.MCPProbe, cfg.EffectiveMCPTimeout())
	}
	printed := fs.Lookup("mcp-header").Value.String()
	if strings.Contains(printed, "local-value") {
		t.Fatalf("header flag string includes the value: %q", printed)
	}
	if got := cfg.HeaderValues("self", "X-Learn"); len(got) != 1 || got[0] != "local-value" {
		t.Fatalf("header values = %#v", got)
	}
}

func TestMCPTimeoutZeroUsesDefaultAndNegativeIsRejected(t *testing.T) {
	zero := Default()
	zero.MCPTimeout = 0
	if err := zero.Validate(); err != nil {
		t.Fatal(err)
	}
	if zero.EffectiveMCPTimeout() != 15*time.Second {
		t.Fatalf("timeout = %s", zero.EffectiveMCPTimeout())
	}
	negative := Default()
	negative.MCPTimeout = -time.Second
	if err := negative.Validate(); err == nil || !strings.Contains(err.Error(), "--mcp-timeout") {
		t.Fatalf("error = %v", err)
	}
}

func TestMCPFlagsRejectUnsafeTargets(t *testing.T) {
	cases := []string{
		"--mcp-server=ext=https://example.com/mcp",
		"--mcp-server=name=http://localhost:9/mcp",
		"--mcp-server=user=http://token:secret@127.0.0.1:9/mcp",
		"--mcp-server=query=http://127.0.0.1:9/mcp?access_token=secret",
		"--mcp-server=dup=http://127.0.0.1:9/mcp",
		"--mcp-server=sh=cmd:/bin/sh -c something",
		"--mcp-listen=0.0.0.0:8080",
		"--mcp-listen=:8090",
		"--mcp-header=missing:X-Learn=local-value",
		"--mcp-header=self:Authorization=Bearer secret-token",
	}
	for _, arg := range cases {
		fs := flag.NewFlagSet("alwayson", flag.ContinueOnError)
		fs.SetOutput(&strings.Builder{})
		cfg := Default()
		cfg.AddFlags(fs)
		args := []string{arg}
		if strings.HasPrefix(arg, "--mcp-header=missing:") || strings.Contains(arg, "dup=") {
			args = []string{"--mcp-server=self=http://127.0.0.1:9/mcp", "--mcp-server=dup=http://127.0.0.1:8/mcp", arg}
		}
		err := fs.Parse(args)
		if err == nil {
			err = cfg.Validate()
		}
		if err == nil {
			t.Fatalf("%s was accepted", arg)
		}
		if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "Bearer") || strings.Contains(err.Error(), "access_token") {
			t.Fatalf("%s error echoes a secret: %v", arg, err)
		}
	}
}

func TestMCPAllowToolsAndGitHubOwner(t *testing.T) {
	fs := flag.NewFlagSet("alwayson", flag.ContinueOnError)
	cfg := Default()
	cfg.AddFlags(fs)
	err := fs.Parse([]string{
		"--context=kind-alwayson-learn",
		"--mcp-server=k8s=http://127.0.0.1:18097/mcp",
		"--mcp-server=github=http://127.0.0.1:18096/mcp",
		"--mcp-allow-tools=k8s=pods_list,nodes_top,resources_*",
		"--mcp-allow-tools=github=list_releases,get_file_contents",
		"--mcp-github-owner=agent-substrate",
		"--mcp-github-owner=agent-substrate/substrate",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	allow := cfg.AllowMap()
	if len(allow["k8s"]) != 3 || len(allow["github"]) != 2 || len(cfg.GitHubOwners) != 2 {
		t.Fatalf("allow=%v owners=%v", allow, cfg.GitHubOwners)
	}
	printed := fs.Lookup("mcp-allow-tools").Value.String()
	if strings.Contains(printed, "pods_list") {
		t.Fatalf("allow flag string echoes patterns: %q", printed)
	}

	missing := Default()
	fs = flag.NewFlagSet("alwayson", flag.ContinueOnError)
	fs.SetOutput(&strings.Builder{})
	missing.AddFlags(fs)
	if err := fs.Parse([]string{"--mcp-server=github=http://127.0.0.1:9/mcp"}); err != nil {
		t.Fatal(err)
	}
	if err := missing.Validate(); err == nil || !strings.Contains(err.Error(), "--mcp-github-owner") {
		t.Fatalf("error = %v", err)
	}
	star := Default()
	fs = flag.NewFlagSet("alwayson", flag.ContinueOnError)
	fs.SetOutput(&strings.Builder{})
	star.AddFlags(fs)
	if err := fs.Parse([]string{"--mcp-server=k8s=http://127.0.0.1:9/mcp", "--mcp-allow-tools=k8s=*"}); err != nil {
		t.Fatal(err)
	}
	if err := star.Validate(); err == nil {
		t.Fatal("bare * was accepted")
	}
}

func TestThresholdBounds(t *testing.T) {
	ok := Default()
	ok.ThresholdWarning = 0
	ok.ThresholdCritical = 0.5
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, cfg := range []Config{
		{ThresholdWarning: 0.5, ThresholdCritical: 0.5},
		{ThresholdWarning: 0.8, ThresholdCritical: 0.2},
		{ThresholdWarning: -0.1, ThresholdCritical: 0.5},
		{ThresholdWarning: 0.2, ThresholdCritical: 1.5},
	} {
		cfg.LogLevel, cfg.LogFormat = "info", "console"
		if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "threshold") {
			t.Fatalf("thresholds %v %v error = %v", cfg.ThresholdWarning, cfg.ThresholdCritical, err)
		}
	}
}

func TestReflectionFlagsStayOffAndSeparate(t *testing.T) {
	cfg := Default()
	if cfg.Reflection || cfg.ReflectionModel != "gemini-3-flash-preview" || cfg.ReflectionInterval != 3*time.Hour || cfg.ReflectionCheckInterval != 10*time.Minute || cfg.ReflectionMinEarlyGap != 30*time.Minute || cfg.ReflectionStaleAfter != 6*time.Hour || cfg.ReflectionTimeout != 5*time.Minute || cfg.ReflectionCallTimeout != 3*time.Minute || cfg.ReflectionStartDelay != time.Minute || cfg.ReflectionPromptKey != "reflection-system-prompt" || cfg.ReflectionPromptSeed != "" || cfg.ReflectionPromptTTL != 5*time.Minute {
		t.Fatalf("defaults = %+v", cfg)
	}
	if cfg.ReflectionMaxRequests != 0 || cfg.ReflectionMaxInputTokens != 0 || cfg.ReflectionMaxOutputTokens != 0 || cfg.ReflectionMaxCost != 0 {
		t.Fatalf("budget = %+v", cfg)
	}
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	cfg.AddFlags(fs)
	if err := fs.Parse([]string{"--reflection", "--reflection-model=gemini-3.8-flash", "--reflection-max-cost=0.01"}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if !cfg.Reflection || cfg.Gemini || cfg.ReflectionMaxCost != 0.01 || cfg.DecisionModel != "gemini-decision-1" {
		t.Fatalf("parsed = %+v", cfg)
	}
	bad := Default()
	bad.ReflectionTimeout = -time.Second
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "reflection-timeout") {
		t.Fatalf("timeout error = %v", err)
	}
}

func TestDecisionFlags(t *testing.T) {
	cfg := Default()
	if cfg.Gemini || cfg.GeminiAuth != "apikey" || cfg.DecisionModel != "gemini-decision-1" || !cfg.DecisionsSeverity || cfg.DecisionTimeout != 20*time.Second {
		t.Fatalf("defaults = %+v", cfg)
	}
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	cfg.AddFlags(fs)
	if err := fs.Parse([]string{"--gemini", "--gemini-auth=adc", "--decisions-severity=false", "--decision-timeout=5s"}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if !cfg.Gemini || cfg.GeminiAuth != "adc" || cfg.DecisionsSeverity || cfg.EffectiveDecisionTimeout() != 5*time.Second {
		t.Fatalf("parsed = %+v", cfg)
	}
	bad := Default()
	bad.DecisionModel = "gemini-3.5-flash-lite"
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "decision-model") {
		t.Fatalf("model error = %v", err)
	}
	bad = Default()
	bad.GeminiAuth = "vertex"
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "gemini-auth") {
		t.Fatalf("auth error = %v", err)
	}
	bad = Default()
	bad.DecisionTimeout = -time.Second
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "decision-timeout") {
		t.Fatalf("timeout error = %v", err)
	}
}

func TestTrustedHTTPSIsExactAndLoopbackStaysDefault(t *testing.T) {
	fs := flag.NewFlagSet("alwayson", flag.ContinueOnError)
	fs.SetOutput(&strings.Builder{})
	cfg := Default()
	cfg.AddFlags(fs)
	err := fs.Parse([]string{
		"--mcp-server=remote=https://mem.example:8443/mcp",
		"--mcp-trusted-https=remote=https://mem.example:8443/mcp",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(cfg.TrustedHTTPS) != 1 || cfg.TrustedHTTPS[0].URL != "https://mem.example:8443/mcp" {
		t.Fatalf("trusted = %+v", cfg.TrustedHTTPS)
	}
	if TokenEnvName("remote") != "MCP_REMOTE_TOKEN" {
		t.Fatal(TokenEnvName("remote"))
	}
	bad := Default()
	fs = flag.NewFlagSet("alwayson", flag.ContinueOnError)
	fs.SetOutput(&strings.Builder{})
	bad.AddFlags(fs)
	if err := fs.Parse([]string{"--mcp-server=remote=https://mem.example:8443/mcp"}); err != nil {
		t.Fatal(err)
	}
	if err := bad.Validate(); err == nil {
		t.Fatal("unlisted https host was accepted")
	}
	wrong := Default()
	fs = flag.NewFlagSet("alwayson", flag.ContinueOnError)
	fs.SetOutput(&strings.Builder{})
	wrong.AddFlags(fs)
	if err := fs.Parse([]string{
		"--mcp-server=remote=https://mem.example:8443/mcp",
		"--mcp-trusted-https=remote=https://mem.example:8443/other",
	}); err != nil {
		t.Fatal(err)
	}
	if err := wrong.Validate(); err == nil {
		t.Fatal("path mismatch was accepted")
	}
}

func TestRejectNegativeResync(t *testing.T) {
	cfg := Default()
	cfg.Resync = -time.Second
	err := cfg.Validate()
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), "--resync") {
		t.Fatalf("error %q does not name --resync", err)
	}
}

func TestLab04PodMCPStdioCommands(t *testing.T) {
	k8sFlag := "--mcp-server=k8s=cmd:/usr/local/bin/kubernetes-mcp-server --config /etc/alwayson/k8s-mcp.toml"
	ghFlag := "--mcp-server=github=cmd:/usr/local/bin/github-mcp-server stdio --read-only --tools=get_file_contents,get_latest_release,list_releases"

	fs := flag.NewFlagSet("alwayson", flag.ContinueOnError)
	cfg := Default()
	cfg.AddFlags(fs)
	err := fs.Parse([]string{
		"--lab04-pod-mcp",
		k8sFlag,
		ghFlag,
		"--mcp-server=self=cmd:/tmp/alwayson mcp-stdio",
		"--mcp-github-owner=google/ax",
		"--mcp-github-owner=triageagent-dev/alwayson",
		"--mcp-allow-tools=k8s=namespaces_list,pods_list_in_namespace,events_list",
		"--mcp-allow-tools=github=get_file_contents,get_latest_release,list_releases",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if !cfg.Lab04PodMCP {
		t.Fatal("lab04-pod-mcp default-off was not set")
	}
	if len(cfg.MCPServers) != 3 {
		t.Fatalf("servers = %+v", cfg.MCPServers)
	}
	if got := cfg.MCPServers[0].Command; len(got) != 3 || got[0] != Lab04K8sCommand()[0] {
		t.Fatalf("k8s command = %#v", got)
	}
	wantGH := Lab04GitHubCommand()
	if got := cfg.MCPServers[1].Command; !slices.Equal(got, wantGH) {
		t.Fatalf("github command = %#v, want %#v", got, wantGH)
	}
	if got := cfg.MCPServers[2].Command; len(got) != 2 || got[1] != "mcp-stdio" {
		t.Fatalf("self command = %#v", got)
	}
}

func TestLab04PodMCPRejectedWithoutFlagAndAlteredArgs(t *testing.T) {
	cases := [][]string{
		{"--mcp-server=k8s=cmd:/usr/local/bin/kubernetes-mcp-server --config /etc/alwayson/k8s-mcp.toml"},
		{"--mcp-server=github=cmd:/usr/local/bin/github-mcp-server stdio --read-only --tools=get_file_contents,get_latest_release,list_releases", "--mcp-github-owner=google/ax"},
		{"--lab04-pod-mcp", "--mcp-server=k8s=cmd:/usr/local/bin/kubernetes-mcp-server --config /tmp/other.toml"},
		{"--lab04-pod-mcp", "--mcp-server=k8s=cmd:/tmp/kubernetes-mcp-server --config /etc/alwayson/k8s-mcp.toml"},
		{"--lab04-pod-mcp", "--mcp-server=github=cmd:/usr/local/bin/github-mcp-server stdio --read-only"},
		{"--lab04-pod-mcp", "--mcp-server=github=cmd:/usr/local/bin/github-mcp-server stdio --read-only --toolsets repos", "--mcp-github-owner=google/ax"},
		{"--lab04-pod-mcp", "--mcp-server=gh=cmd:/usr/local/bin/github-mcp-server stdio --read-only --tools=get_file_contents,get_latest_release,list_releases", "--mcp-github-owner=google/ax"},
		{"--lab04-pod-mcp", "--mcp-server=k8s=cmd:/bin/sh -c id"},
		// Legacy mcp-stdio under k8s/github names must not bypass the Lab 04 allowlist.
		{"--lab04-pod-mcp", "--mcp-server=k8s=cmd:/tmp/evil-helper mcp-stdio"},
		{"--lab04-pod-mcp", "--mcp-server=github=cmd:/tmp/evil-helper mcp-stdio", "--mcp-github-owner=google/ax"},
	}
	for _, args := range cases {
		fs := flag.NewFlagSet("alwayson", flag.ContinueOnError)
		fs.SetOutput(&strings.Builder{})
		cfg := Default()
		cfg.AddFlags(fs)
		err := fs.Parse(args)
		if err == nil {
			err = cfg.Validate()
		}
		if err == nil {
			t.Fatalf("accepted %#v", args)
		}
	}
}

func TestLab04PodMCPPreservesSelfStdioUnderOtherNames(t *testing.T) {
	fs := flag.NewFlagSet("alwayson", flag.ContinueOnError)
	cfg := Default()
	cfg.AddFlags(fs)
	err := fs.Parse([]string{
		"--lab04-pod-mcp",
		"--mcp-server=self=cmd:/tmp/alwayson mcp-stdio",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(cfg.MCPServers) != 1 || cfg.MCPServers[0].Command[1] != "mcp-stdio" {
		t.Fatalf("self stdio = %+v", cfg.MCPServers)
	}
}

func TestLab04PodMCPDefaultOff(t *testing.T) {
	cfg := Default()
	if cfg.Lab04PodMCP {
		t.Fatal("lab04-pod-mcp must default off")
	}
}
