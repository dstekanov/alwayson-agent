package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"net/http"
	"sync"

	"github.com/rs/zerolog"
	"k8s.io/client-go/kubernetes"

	"github.com/dstekanov/alwayson-learn/internal/analyzer"
	"github.com/dstekanov/alwayson-learn/internal/config"
	"github.com/dstekanov/alwayson-learn/internal/controller"
	"github.com/dstekanov/alwayson-learn/internal/gemini"
	"github.com/dstekanov/alwayson-learn/internal/issue"
	"github.com/dstekanov/alwayson-learn/internal/kube"
	"github.com/dstekanov/alwayson-learn/internal/logger"
	mcpclient "github.com/dstekanov/alwayson-learn/internal/mcp/client"
	mcpserver "github.com/dstekanov/alwayson-learn/internal/mcp/server"
	"github.com/dstekanov/alwayson-learn/internal/observe"
	"github.com/dstekanov/alwayson-learn/internal/version"
	"github.com/dstekanov/alwayson-learn/internal/xray"
)

// connector opens the Kubernetes client for a parsed flag set.
// Tests pass a fake client. main passes dialCluster.
type connector func(kube.Options) (kubernetes.Interface, kube.Cluster, error)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "mcp-stdio" {
		os.Exit(runStdio(os.Stderr))
	}
	// SIGINT and SIGTERM cancel the informer, the MCP client sessions, and
	// the MCP listener. Each one finishes on its own.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stderr, dialCluster))
}

// runStdio is the only child process this binary is allowed to spawn.
// It serves get_version on stdin and stdout and does not open Kubernetes or a port.
func runStdio(stderr io.Writer) int {
	log, err := logger.NewWithWriter("info", "json", stderr)
	if err != nil {
		fmt.Fprintf(stderr, "alwayson: %v\n", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err = mcpserver.RunStdio(ctx, version.Current(), log)
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, io.EOF) && !stdioClosed(err) {
		fmt.Fprintln(stderr, "alwayson: mcp stdio failed")
		return 1
	}
	return 0
}

func stdioClosed(err error) bool {
	if err == nil {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "eof") || strings.Contains(msg, "closed") || strings.Contains(msg, "broken pipe")
}

func dialCluster(opts kube.Options) (kubernetes.Interface, kube.Cluster, error) {
	cfg, cluster, err := kube.LoadRESTConfig(opts)
	if err != nil {
		return nil, kube.Cluster{}, err
	}
	client, err := kube.NewClientset(cfg)
	if err != nil {
		return nil, kube.Cluster{}, err
	}
	return client, cluster, nil
}

// run parses flags, watches events.k8s.io/v1 until ctx is cancelled, and
// returns the process exit code. 0 is success, help, or a clean shutdown.
// 1 is a rejected value or a failed watch. 2 is a flag parse error.
func run(ctx context.Context, args []string, stderr io.Writer, connect connector) int {
	fs := flag.NewFlagSet("alwayson", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := config.Default()
	cfg.AddFlags(fs)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "alwayson: unexpected arguments: %s\n", strings.Join(fs.Args(), " "))
		return 1
	}
	if err := cfg.Validate(); err != nil {
		fmt.Fprintf(stderr, "alwayson: %v\n", err)
		return 1
	}

	log, err := logger.NewWithWriter(cfg.LogLevel, cfg.LogFormat, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "alwayson: %v\n", err)
		return 1
	}

	client, cluster, err := connect(kube.Options{
		Kubeconfig: cfg.Kubeconfig,
		Context:    cfg.Context,
	})
	if err != nil {
		fmt.Fprintf(stderr, "alwayson: %v\n", err)
		return 1
	}

	issues := issue.NewStore()
	eventLog := observe.NewEventLog(0)
	services := observe.NewServiceCache(0)
	var mcpSrv *mcpserver.Server
	if cfg.MCPListen != "" {
		mcpSrv = mcpserver.New(cfg.MCPListen, version.Current(), log, mcpserver.Sources{
			Issues:   issues,
			Events:   eventLog,
			Services: services,
		})
		if err := mcpSrv.Start(ctx); err != nil {
			log.Error().Str("err", err.Error()).Msg("mcp listen failed")
			fmt.Fprintf(stderr, "alwayson: %s\n", err.Error())
			return 1
		}
		defer mcpSrv.Wait()
	}

	ns := cfg.Namespace
	if ns == "" {
		ns = "all"
	}
	dedupWindow := cfg.EffectiveDedupWindow()
	dedupMaxKeys := cfg.EffectiveDedupMaxKeys()
	serverNames := make([]string, len(cfg.MCPServers))
	for i, server := range cfg.MCPServers {
		serverNames[i] = server.Name
	}
	listenAddr := ""
	if mcpSrv != nil {
		listenAddr = mcpSrv.Addr()
	}
	log.Info().
		Str("context", cluster.Context).
		Str("server", cluster.Server).
		Str("namespace", ns).
		Dur("resync", cfg.Resync).
		Bool("skipInfo", cfg.SkipInfo).
		Bool("dedup", cfg.Dedup).
		Dur("dedupWindow", dedupWindow).
		Int("dedupMaxKeys", dedupMaxKeys).
		Str("mcpListen", listenAddr).
		Strs("mcpServers", serverNames).
		Bool("mcpProbe", cfg.MCPProbe).
		Dur("mcpTimeout", cfg.EffectiveMCPTimeout()).
		Float64("thresholdWarning", cfg.ThresholdWarning).
		Float64("thresholdCritical", cfg.ThresholdCritical).
		Bool("gemini", cfg.Gemini).
		Str("geminiAuth", cfg.GeminiAuth).
		Bool("decisionsSeverity", cfg.DecisionsSeverity).
		Dur("decisionTimeout", cfg.EffectiveDecisionTimeout()).
		Msg("connected to cluster")

	specs := mcpSpecs(cfg)
	var sessions *mcpclient.Manager
	if len(specs) > 0 {
		sessions = mcpclient.Dial(ctx, specs, log, mcpclient.Options{Timeout: cfg.EffectiveMCPTimeout()})
	}
	workspace := cfg.Workspace
	if strings.TrimSpace(workspace) == "" {
		workspace = cluster.Context
	}
	var pipeline *analyzer.Analyzer
	defer func() {
		if pipeline != nil {
			pipeline.Wait()
		}
		if sessions != nil {
			if err := sessions.Close(); err != nil {
				log.Warn().Str("err", err.Error()).Msg("mcp client close")
			}
		}
	}()
	if cfg.XRayEnabled() {
		decisions, decider, reason := prepareDecider(cfg, log)
		var err error
		pipeline, err = analyzer.New(analyzer.Options{
			Client:          xray.New(sessions, cfg.XRayServer, cfg.XRayMap, cfg.XRayMemoryMap, log),
			Store:           issues,
			Events:          eventLog,
			Services:        services,
			Workspace:       workspace,
			Cluster:         cluster.Server,
			Warning:         cfg.ThresholdWarning,
			Critical:        cfg.ThresholdCritical,
			Decider:         decider,
			Decisions:       decisions,
			DisabledReason:  reason,
			DecisionTimeout: cfg.EffectiveDecisionTimeout(),
		}, log)
		if err != nil {
			fmt.Fprintf(stderr, "alwayson: %v\n", err)
			return 1
		}
		pipeline.Start(ctx)
		log.Info().
			Str("xrayServer", cfg.XRayServer).
			Str("xrayMap", cfg.XRayMap).
			Str("xrayMemoryMap", cfg.XRayMemoryMap).
			Str("workspace", workspace).
			Str("cluster", cluster.Server).
			Str("process", pipeline.Process()).
			Float64("thresholdWarning", cfg.ThresholdWarning).
			Float64("thresholdCritical", cfg.ThresholdCritical).
			Bool("decisions", decisions).
			Str("decisionFallback", reason).
			Msg("event analyzer started")
	}
	var probeWG sync.WaitGroup
	if cfg.MCPProbe {
		probeWG.Add(1)
		go func() {
			defer probeWG.Done()
			runProbe(ctx, mcpSrv, cfg.EffectiveMCPTimeout(), log)
		}()
	}
	defer probeWG.Wait()

	var warnings controller.WarningHandler
	if pipeline != nil {
		warnings = pipeline
	}
	events, err := controller.New(client, controller.Options{
		Namespace:    cfg.Namespace,
		Resync:       cfg.Resync,
		SkipInfo:     cfg.SkipInfo,
		Dedup:        cfg.Dedup,
		DedupWindow:  dedupWindow,
		DedupMaxKeys: dedupMaxKeys,
		Warnings:     warnings,
	}, log)
	if err != nil {
		fmt.Fprintf(stderr, "alwayson: %v\n", err)
		return 1
	}
	if err := events.Run(ctx); err != nil {
		log.Error().Err(err).Msg("controller stopped")
		fmt.Fprintf(stderr, "alwayson: %v\n", err)
		return 1
	}
	return 0
}

// lookupGeminiKey reads GEMINI_API_KEY only after --gemini and apikey auth
// have both been selected. Tests replace it so the real environment is not read.
var lookupGeminiKey = func() string {
	return strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
}

func prepareDecider(cfg config.Config, log zerolog.Logger) (bool, analyzer.Decider, string) {
	if !cfg.Gemini {
		return false, nil, "gemini disabled"
	}
	if !cfg.DecisionsSeverity {
		return false, nil, "decisions disabled"
	}
	if cfg.GeminiAuth != "apikey" {
		return false, nil, "decisions unavailable"
	}
	key := lookupGeminiKey()
	if key == "" {
		return false, nil, "gemini unavailable"
	}
	client, err := gemini.New(key, log)
	if err != nil {
		log.Warn().Str("component", "gemini").Msg("gemini client unavailable")
		return false, nil, "gemini unavailable"
	}
	return true, analyzer.GeminiDecider{Client: client}, ""
}

func mcpSpecs(cfg config.Config) []mcpclient.ServerSpec {
	headers := map[string]http.Header{}
	for _, header := range cfg.MCPHeaders {
		if headers[header.Server] == nil {
			headers[header.Server] = make(http.Header)
		}
		headers[header.Server].Add(header.Key, header.Value)
	}
	specs := make([]mcpclient.ServerSpec, 0, len(cfg.MCPServers))
	for _, server := range cfg.MCPServers {
		specs = append(specs, mcpclient.ServerSpec{
			Name:    server.Name,
			URL:     server.URL,
			Command: append([]string(nil), server.Command...),
			Headers: headers[server.Name].Clone(),
		})
	}
	return specs
}

// runProbe dials the listener this process just bound. It records the protocol
// version the session actually negotiated, calls get_version and get_issues,
// then calls get_health, which this server does not expose.
func runProbe(ctx context.Context, srv *mcpserver.Server, timeout time.Duration, log zerolog.Logger) {
	if srv == nil || srv.URL() == "" || ctx.Err() != nil {
		return
	}
	pctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	probe := mcpclient.Dial(pctx, []mcpclient.ServerSpec{{
		Name: "probe",
		URL:  srv.URL(),
	}}, log, mcpclient.Options{Timeout: timeout})
	if probe == nil {
		return
	}
	defer func() { _ = probe.Close() }()
	probe.Wait(pctx)
	plog := log.With().Str("component", "mcp-client").Str("server", "probe").Logger()
	if !probe.HasServer("probe") {
		plog.Warn().Msg("mcp probe unavailable")
		return
	}
	protocol, _ := probe.ProtocolVersion("probe")
	tools, err := probe.ListTools(pctx, "probe")
	if err != nil {
		plog.Warn().Str("err", err.Error()).Msg("mcp probe list failed")
		return
	}
	names := make([]string, len(tools))
	for i, tool := range tools {
		names[i] = tool.Name
	}
	plog.Info().Str("protocolVersion", protocol).Strs("tools", names).Msg("mcp tools listed")
	info, err := probe.GetVersion(pctx, "probe")
	if err != nil {
		plog.Warn().Str("tool", "get_version").Str("err", err.Error()).Msg("mcp probe call failed")
	} else {
		plog.Info().
			Str("tool", "get_version").
			Str("protocolVersion", protocol).
			Str("version", info.Version).
			Str("commit", info.Commit).
			Str("buildDate", info.BuildDate).
			Str("goVersion", info.GoVersion).
			Msg("mcp probe get_version")
	}
	_, err = probe.CallTool(pctx, "probe", "get_issues", map[string]any{})
	if err != nil {
		plog.Warn().Str("tool", "get_issues").Str("err", err.Error()).Msg("mcp probe call failed")
	} else {
		plog.Info().Str("tool", "get_issues").Msg("mcp probe get_issues")
	}
	_, err = probe.CallTool(pctx, "probe", "get_health", map[string]any{})
	if err == nil {
		plog.Error().Str("tool", "get_health").Msg("mcp probe expected the call to fail")
		return
	}
	plog.Warn().Str("tool", "get_health").Str("err", err.Error()).Msg("mcp probe call failed")
}
