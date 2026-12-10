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
	"slices"
	"strings"
	"syscall"
	"time"

	"net/http"
	"sync"

	"github.com/rs/zerolog"
	"google.golang.org/genai"
	"k8s.io/client-go/kubernetes"

	"github.com/dstekanov/alwayson-learn/internal/analyzer"
	"github.com/dstekanov/alwayson-learn/internal/catalog"
	"github.com/dstekanov/alwayson-learn/internal/chat"
	"github.com/dstekanov/alwayson-learn/internal/config"
	"github.com/dstekanov/alwayson-learn/internal/controller"
	"github.com/dstekanov/alwayson-learn/internal/gemini"
	"github.com/dstekanov/alwayson-learn/internal/issue"
	"github.com/dstekanov/alwayson-learn/internal/knowledge"
	"github.com/dstekanov/alwayson-learn/internal/kube"
	"github.com/dstekanov/alwayson-learn/internal/lab04"
	"github.com/dstekanov/alwayson-learn/internal/logger"
	mcpclient "github.com/dstekanov/alwayson-learn/internal/mcp/client"
	"github.com/dstekanov/alwayson-learn/internal/mcp/route"
	mcpserver "github.com/dstekanov/alwayson-learn/internal/mcp/server"
	"github.com/dstekanov/alwayson-learn/internal/observe"
	"github.com/dstekanov/alwayson-learn/internal/predict"
	"github.com/dstekanov/alwayson-learn/internal/prompt"
	"github.com/dstekanov/alwayson-learn/internal/reflection"
	"github.com/dstekanov/alwayson-learn/internal/rules"
	"github.com/dstekanov/alwayson-learn/internal/ui"
	"github.com/dstekanov/alwayson-learn/internal/usage"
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

// runStdio is the only stdio MCP child process this binary is allowed to spawn.
// The explicitly enabled Lab 04 scheduler may additionally invoke AX and kubectl.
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
	catStore := catalog.NewStore()
	if cfg.CatalogFile != "" {
		nodes, err := catalog.LoadFile(cfg.CatalogFile, cfg.XRayMap)
		if err != nil {
			fmt.Fprintf(stderr, "alwayson: %v\n", err)
			return 1
		}
		catStore.Replace(catalog.Snapshot{Source: "file", Map: cfg.XRayMap, Nodes: nodes})
		log.Info().Str("component", "catalog").Str("source", "file").Str("map", cfg.XRayMap).Int("nodes", len(nodes)).Msg("catalog loaded")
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
	workspaceHint := strings.TrimSpace(cfg.Workspace)
	if workspaceHint == "" {
		workspaceHint = cluster.Context
	}
	patterns := predict.NewBaseline(time.Hour, 3, time.Hour)
	var ruleStore *rules.Store
	if cfg.ReflectionRules {
		ruleStore = rules.New(20, time.Hour, nil)
		parsed, ttls, err := cfg.OperatorRules(workspaceHint)
		if err != nil {
			fmt.Fprintf(stderr, "alwayson: %v\n", err)
			return 1
		}
		for i, rule := range parsed {
			if _, err := ruleStore.Add(rule, ttls[i]); err != nil {
				fmt.Fprintf(stderr, "alwayson: %v\n", err)
				return 1
			}
		}
	}
	health := reflection.NewHealthStore()
	limitDefaults, limitModels, err := usage.ParseLimits(cfg.ModelLimits())
	if err != nil {
		fmt.Fprintf(stderr, "alwayson: %v\n", err)
		return 1
	}
	meter := usage.New(usage.Config{
		Defaults: limitDefaults, PerModel: limitModels,
		Namespace: cfg.Namespace, Workspace: workspaceHint,
		FlushEvery: cfg.UsageFlush, Log: log,
	})
	var mcpSrv *mcpserver.Server
	if cfg.MCPListen != "" {
		mcpSrv = mcpserver.New(cfg.MCPListen, version.Current(), log, mcpserver.Sources{
			Issues:      issues,
			Events:      eventLog,
			Services:    services,
			Catalog:     catStore,
			Health:      health,
			Usage:       meter,
			Rules:       ruleStore,
			Predictions: patterns,
			Workspace:   workspaceHint,
			Cluster:     cluster.Server,
		})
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
	for _, server := range cfg.MCPServers {
		if githubServer(server.Name) {
			if githubBearer() == "" {
				log.Warn().Str("server", server.Name).Msg("github mcp bearer is unset")
			} else {
				log.Info().Str("server", server.Name).Msg("github mcp bearer is configured")
			}
		}
	}
	specs := mcpSpecs(cfg)
	var sessions *mcpclient.Manager
	if len(specs) > 0 {
		sessions = mcpclient.Dial(ctx, specs, log, mcpclient.Options{
			Timeout:    cfg.EffectiveMCPTimeout(),
			StdioAllow: lab04StdioAllow(cfg),
		})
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
	var xrayClient *xray.Client
	if cfg.XRayEnabled() {
		decisions, decider, reason := prepareDecider(cfg, log)
		var err error
		xrayClient = xray.New(sessions, cfg.XRayServer, cfg.XRayMap, cfg.XRayMemoryMap, log)
		waitCtx, waitCancel := context.WithTimeout(ctx, cfg.EffectiveMCPTimeout())
		sessions.Wait(waitCtx)
		waitCancel()
		meter.SetMemory(xray.UsageMemory{Client: xrayClient})
		if err := meter.Load(ctx); err != nil {
			log.Warn().Str("component", "usage").Str("err", err.Error()).Msg("usage counters start from memory")
		}
		meter.Start(ctx)
		pipeline, err = analyzer.New(analyzer.Options{
			Client:          xrayClient,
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
			Usage:           meter,
			Objects:         analyzer.KubeReader{Client: client},
			Rules:           ruleStore,
			Patterns:        patterns,
			Policy:          notePolicy{client: xrayClient},
		}, log)
		if err != nil {
			fmt.Fprintf(stderr, "alwayson: %v\n", err)
			return 1
		}
		pipeline.Start(ctx)
		prepareReflection(ctx, cfg, log, health, xrayClient, issues, eventLog, services, catStore, meter, workspace, cluster.Server, ruleStore, patterns)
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
	if mcpSrv != nil {
		prepareSurface(ctx, cfg, log, mcpSrv, catStore, issues, eventLog, xrayClient, meter, workspace, sessions, cluster.Context)
		if err := mcpSrv.Start(ctx); err != nil {
			log.Error().Str("err", err.Error()).Msg("mcp listen failed")
			fmt.Fprintf(stderr, "alwayson: %s\n", err.Error())
			return 1
		}
		defer mcpSrv.Wait()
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
		Bool("reflection", cfg.Reflection).
		Str("reflectionModel", cfg.ReflectionModel).
		Bool("ui", cfg.UI && mcpSrv != nil).
		Str("chatModel", cfg.ChatModel).
		Str("voiceModel", cfg.VoiceModel).
		Msg("connected to cluster")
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

// lookupReflectionKey reads GEMINI_API_KEY only after --reflection is selected.
// It is separate from the decision lookup. Tests replace it.
var lookupReflectionKey = func() string {
	return strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
}

// lookupChatKey reads GEMINI_API_KEY only when chat or voice is enabled.
// It does not enable the decision client.
var lookupChatKey = func() string {
	return strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
}

func prepareSurface(ctx context.Context, cfg config.Config, log zerolog.Logger, srv *mcpserver.Server, catStore *catalog.Store, issues *issue.Store, events *observe.EventLog, client *xray.Client, meter *usage.Tracker, workspace string, sessions *mcpclient.Manager, kubeContext string) {
	if srv == nil || !cfg.UI {
		return
	}
	chatTools := chat.Tools(srv)
	if sessions != nil {
		waitCtx, waitCancel := context.WithTimeout(ctx, cfg.EffectiveMCPTimeout())
		sessions.Wait(waitCtx)
		waitCancel()
		logUpstream(sessions, log)
		if len(cfg.AllowMap()) > 0 {
			chatTools = chat.Routed{Inner: srv, Up: route.New(sessions, route.Options{
				Allow:        cfg.AllowMap(),
				KubeContext:  kubeContext,
				GitHubOwners: cfg.GitHubOwners,
				Log:          log,
			})}
		}
	}
	var refresh func(context.Context) error
	if client != nil {
		refresh = func(ctx context.Context) error {
			found, err := client.ListCatalog(ctx, 100)
			if err != nil {
				return err
			}
			if len(found) == 0 {
				return errors.New("x-ray catalog page was empty")
			}
			catStore.Replace(catalog.Snapshot{Source: "xray", Map: cfg.XRayMap, Nodes: nodesFromXRay(found)})
			log.Info().Str("component", "catalog").Str("source", "xray").Int("nodes", len(found)).Msg("catalog refreshed")
			return nil
		}
	}
	var engine *chat.Engine
	var dial ui.LiveDialer
	if cfg.Chat || cfg.Voice {
		var gen *gemini.Generator
		if key := lookupChatKey(); key == "" {
			log.Warn().Str("component", "chat").Msg("chat model unavailable")
		} else if created, err := gemini.NewGenerator(key, log); err != nil {
			log.Warn().Str("component", "chat").Msg("chat model unavailable")
		} else {
			gen = created.WithComponent("gemini-chat")
		}
		var loader *prompt.Loader
		if client != nil {
			loader = prompt.New(prompt.Options{
				Store: prompt.XRay{Client: client},
				Map:   cfg.XRayMemoryMap,
				Key:   cfg.ChatPromptKey,
				TTL:   cfg.ChatPromptTTL,
				Log:   log,
			})
			if cfg.ChatPromptSeed != "" {
				seedChatPrompt(ctx, loader, cfg.ChatPromptSeed, log)
			}
		}
		if cfg.Chat && gen != nil && loader != nil {
			engine = &chat.Engine{Model: gen, Name: cfg.ChatModel, Tools: chatTools, Prompts: loader, Usage: meter, Log: log}
		}
		// Lab 04 host scheduler: operator phrases work even when Gemini/X-Ray chat is unavailable.
		if os.Getenv("ALWAYSON_LAB04_AX") == "1" {
			if engine == nil {
				engine = &chat.Engine{Log: log}
			}
			if scheduler, err := lab04.New(ctx, kubeContext, cfg.Kubeconfig); err != nil {
				log.Warn().Err(err).Msg("Lab 04 scheduler disabled")
			} else {
				engine.OperatorCommand = scheduler.Command
				log.Info().Msg("Lab 04 operator scheduler enabled")
			}
		}
		if cfg.Voice && gen != nil && engine != nil {
			modelName := cfg.VoiceModel
			dial = func(ctx context.Context, liveCfg *genai.LiveConnectConfig) (ui.LiveSession, error) {
				return gen.ConnectLive(ctx, modelName, liveCfg)
			}
		}
	}
	ui.Register(srv.Mux(), ui.Options{
		Tools:       srv,
		Catalog:     catStore,
		Issues:      issues,
		Events:      events,
		Refresh:     refresh,
		CatalogTTL:  cfg.CatalogTTL,
		Chat:        engine,
		ChatModel:   cfg.ChatModel,
		ChatTimeout: cfg.ChatTimeout,
		Live:        dial,
		VoiceModel:  cfg.VoiceModel,
		Usage:       meter,
		Workspace:   workspace,
		Version:     version.Current().Version,
		Log:         log,
	})
	log.Info().Str("component", "ui").Bool("chat", engine != nil).Bool("voice", dial != nil).Str("chatModel", cfg.ChatModel).Str("voiceModel", cfg.VoiceModel).Msg("ui routes registered")
}

func seedChatPrompt(ctx context.Context, loader *prompt.Loader, path string, log zerolog.Logger) prompt.SeedResult {
	deadline := time.Now().Add(30 * time.Second)
	var result prompt.SeedResult
	var err error
	for {
		result, err = loader.Seed(ctx, path)
		if err == nil || ctx.Err() != nil || !errors.Is(err, mcpclient.ErrNotConnected) || time.Now().After(deadline) {
			break
		}
		timer := time.NewTimer(200 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			err = ctx.Err()
		case <-timer.C:
		}
		if err != nil && ctx.Err() != nil {
			break
		}
	}
	event := log.Info()
	if err != nil {
		event = log.Warn().Str("err", err.Error())
	}
	event.Str("component", "chat").
		Bool("wrote", result.Wrote).
		Str("prompt_status", string(result.Loaded.Status)).
		Str("prompt_version", result.Loaded.Version).
		Str("prompt_hash", result.Loaded.Hash).
		Str("prompt_source", result.Loaded.Source).
		Str("file", path).
		Msg("chat prompt seed")
	return result
}

func nodesFromXRay(services []xray.Service) []catalog.Node {
	out := make([]catalog.Node, 0, len(services))
	for _, svc := range services {
		identity := svc.QN
		if identity == "" {
			identity = svc.Name
		}
		out = append(out, catalog.Node{
			Identity: identity, Name: svc.Name, QN: svc.QN, Namespace: svc.Namespace,
			Team: svc.Team, Domain: svc.Domain, Tier: svc.Tier, TierKnown: svc.TierKnown,
			Blast: svc.Blast, BlastKnown: svc.BlastKnown,
			Calls: append([]string(nil), svc.Calls...), CalledBy: append([]string(nil), svc.CalledBy...),
		})
	}
	return out
}

func prepareReflection(ctx context.Context, cfg config.Config, log zerolog.Logger, health *reflection.HealthStore, client *xray.Client, issues *issue.Store, events *observe.EventLog, services *observe.ServiceCache, cat *catalog.Store, meter *usage.Tracker, workspace, cluster string, ruleStore *rules.Store, patterns *predict.Baseline) {
	if !cfg.Reflection {
		return
	}
	if !cfg.XRayEnabled() {
		log.Warn().Str("component", "reflection").Msg("reflection needs the x-ray pipeline")
		return
	}
	loader := prompt.New(prompt.Options{
		Store: prompt.XRay{Client: client},
		Map:   cfg.XRayMemoryMap,
		Key:   cfg.ReflectionPromptKey,
		TTL:   cfg.ReflectionPromptTTL,
		Log:   log,
	})
	var seeded prompt.SeedResult
	if cfg.ReflectionPromptSeed != "" {
		seeded = seedReflectionPrompt(ctx, loader, cfg.ReflectionPromptSeed, log)
	}
	var model reflection.Model
	key := lookupReflectionKey()
	if key == "" {
		log.Warn().Str("component", "reflection").Msg("reflection model unavailable")
	} else if gen, err := gemini.NewGenerator(key, log); err != nil {
		log.Warn().Str("component", "reflection").Msg("reflection model unavailable")
	} else {
		model = reflection.GeminiModel{Gen: gen}
	}
	runner := reflection.New(reflection.Config{
		Model:           cfg.ReflectionModel,
		Workspace:       workspace,
		Cluster:         cluster,
		MemoryMap:       cfg.XRayMemoryMap,
		Interval:        cfg.ReflectionInterval,
		CheckInterval:   cfg.ReflectionCheckInterval,
		MinEarlyGap:     cfg.ReflectionMinEarlyGap,
		StaleAfter:      cfg.ReflectionStaleAfter,
		PassTimeout:     cfg.ReflectionTimeout,
		CallTimeout:     cfg.ReflectionCallTimeout,
		StartDelay:      cfg.ReflectionStartDelay,
		MaxRequests:     cfg.ReflectionMaxRequests,
		MaxInputTokens:  cfg.ReflectionMaxInputTokens,
		MaxOutputTokens: cfg.ReflectionMaxOutputTokens,
		MaxCostUSD:      cfg.ReflectionMaxCost,
		IssueDebounce:   cfg.ReflectionIssueDebounce,
		CriticalBypass:  cfg.ReflectionCriticalBypass,
		RulesEnabled:    cfg.ReflectionRules,
		Prompts:         loader,
	}, reflection.Deps{
		Model: model, Memory: client, Issues: issues, Events: events, Services: services, Catalog: cat, Health: health, Usage: meter,
		Rules: ruleStore, Predictions: patterns,
	}, log)
	if issues != nil {
		issues.OnChange(runner.NotifyIssueChange)
	}
	runner.Start(ctx)
	log.Info().
		Str("component", "reflection").
		Str("workspace", workspace).
		Str("model", cfg.ReflectionModel).
		Str("prompt_key", prompt.MemoryKey(cfg.ReflectionPromptKey)).
		Str("prompt_status", string(seeded.Loaded.Status)).
		Str("prompt_version", seeded.Loaded.Version).
		Str("prompt_hash", seeded.Loaded.Hash).
		Str("prompt_source", seeded.Loaded.Source).
		Bool("prompt_seeded", seeded.Wrote).
		Msg("reflection scheduled")
}

// seedReflectionPrompt writes the approved file only after a confirmed miss.
// A disconnected X-Ray session is waited out. A failed write is not retried.
func seedReflectionPrompt(ctx context.Context, loader *prompt.Loader, path string, log zerolog.Logger) prompt.SeedResult {
	deadline := time.Now().Add(30 * time.Second)
	var result prompt.SeedResult
	var err error
	for {
		result, err = loader.Seed(ctx, path)
		if err == nil || ctx.Err() != nil || !errors.Is(err, mcpclient.ErrNotConnected) || time.Now().After(deadline) {
			break
		}
		timer := time.NewTimer(200 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			err = ctx.Err()
		case <-timer.C:
		}
		if err != nil && ctx.Err() != nil {
			break
		}
	}
	event := log.Info()
	if err != nil {
		event = log.Warn().Str("err", err.Error())
	}
	event.Str("component", "reflection").
		Bool("wrote", result.Wrote).
		Str("prompt_status", string(result.Loaded.Status)).
		Str("prompt_version", result.Loaded.Version).
		Str("prompt_hash", result.Loaded.Hash).
		Str("prompt_source", result.Loaded.Source).
		Str("file", path).
		Msg("reflection prompt seed")
	return result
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

type notePolicy struct {
	client *xray.Client
}

func (p notePolicy) Policy(ctx context.Context, iss issue.Issue) ([]analyzer.PolicyInput, error) {
	if p.client == nil || strings.TrimSpace(iss.Key.Service) == "" {
		return nil, nil
	}
	notes, err := p.client.SearchMemory(ctx, iss.Key.Service, "type=reflection", 8)
	if err != nil {
		return nil, err
	}
	converted := make([]knowledge.Note, 0, len(notes))
	for _, note := range notes {
		converted = append(converted, knowledge.Note{QN: note.QN, Text: note.Text, At: note.At, Attrs: note.Attrs})
	}
	return analyzer.PolicyFromNotes(converted, iss, time.Now()), nil
}

func mcpSpecs(cfg config.Config) []mcpclient.ServerSpec {
	headers := map[string]http.Header{}
	for _, header := range cfg.MCPHeaders {
		if headers[header.Server] == nil {
			headers[header.Server] = make(http.Header)
		}
		headers[header.Server].Add(header.Key, header.Value)
	}
	trusted := map[string]string{}
	for _, item := range cfg.TrustedHTTPS {
		trusted[item.Name] = item.URL
	}
	specs := make([]mcpclient.ServerSpec, 0, len(cfg.MCPServers))
	for _, server := range cfg.MCPServers {
		hdr := headers[server.Name].Clone()
		// Stdio Lab 04 children receive a sanitized env and do not use HTTP headers.
		if len(server.Command) == 0 {
			if githubServer(server.Name) {
				hdr = withGitHubBearer(hdr)
			} else {
				hdr = withEnvBearer(server.Name, hdr)
			}
		}
		specs = append(specs, mcpclient.ServerSpec{
			Name:       server.Name,
			URL:        server.URL,
			Command:    append([]string(nil), server.Command...),
			Headers:    hdr,
			TrustedURL: trusted[server.Name],
		})
	}
	return specs
}

// lab04StdioAllow returns exact Path/Args/Env replacements for opted-in Pod MCP
// children. Entries are built only from the canonical Lab 04 command definitions
// when the configured server name and argv match exactly. Env replaces the
// parent environment; it is not merged.
func lab04StdioAllow(cfg config.Config) []mcpclient.StdioCommand {
	if !cfg.Lab04PodMCP {
		return nil
	}
	var out []mcpclient.StdioCommand
	for _, server := range cfg.MCPServers {
		switch server.Name {
		case "k8s":
			want := config.Lab04K8sCommand()
			if !slices.Equal(server.Command, want) {
				continue
			}
			out = append(out, mcpclient.StdioCommand{
				Path: want[0],
				Args: append([]string(nil), want[1:]...),
				Env:  lab04K8sEnv(),
			})
		case "github":
			want := config.Lab04GitHubCommand()
			if !slices.Equal(server.Command, want) {
				continue
			}
			out = append(out, mcpclient.StdioCommand{
				Path: want[0],
				Args: append([]string(nil), want[1:]...),
				Env:  lab04GitHubEnv(),
			})
		}
	}
	return out
}

func lab04K8sEnv() []string {
	env := []string{
		"HOME=/tmp",
		"KUBECONFIG=/etc/alwayson/kube/kubeconfig",
	}
	if v := strings.TrimSpace(os.Getenv("SSL_CERT_FILE")); v != "" {
		env = append(env, "SSL_CERT_FILE="+v)
	}
	return env
}

func lab04GitHubEnv() []string {
	env := []string{"HOME=/tmp"}
	if v := strings.TrimSpace(os.Getenv("SSL_CERT_FILE")); v != "" {
		env = append(env, "SSL_CERT_FILE="+v)
	}
	if token := githubBearer(); token != "" {
		env = append(env, "GITHUB_PERSONAL_ACCESS_TOKEN="+token)
	}
	return env
}

func withEnvBearer(server string, hdr http.Header) http.Header {
	if hdr.Get("Authorization") != "" {
		return hdr
	}
	token := strings.TrimSpace(os.Getenv(config.TokenEnvName(server)))
	if token == "" {
		return hdr
	}
	if hdr == nil {
		hdr = make(http.Header)
	}
	hdr.Set("Authorization", "Bearer "+token)
	return hdr
}

func githubServer(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "github", "gh":
		return true
	default:
		return false
	}
}

// withGitHubBearer adds a bearer from the environment. The value is not logged.
// Command-line credential headers stay rejected.
func githubBearer() string {
	for _, key := range []string{"GITHUB_PERSONAL_ACCESS_TOKEN", "GH_TOKEN", "GITHUB_TOKEN", "MCP_GITHUB_TOKEN"} {
		if token := strings.TrimSpace(os.Getenv(key)); token != "" {
			return token
		}
	}
	return ""
}

func withGitHubBearer(hdr http.Header) http.Header {
	if hdr.Get("Authorization") != "" {
		return hdr
	}
	token := githubBearer()
	if token == "" {
		return hdr
	}
	if hdr == nil {
		hdr = make(http.Header)
	}
	hdr.Set("Authorization", "Bearer "+token)
	return hdr
}

func logUpstream(sessions *mcpclient.Manager, log zerolog.Logger) {
	if sessions == nil {
		return
	}
	for _, name := range sessions.Servers() {
		tools, err := sessions.ListTools(context.Background(), name)
		if err != nil {
			log.Warn().Str("server", name).Str("err", err.Error()).Msg("mcp tools list failed")
			continue
		}
		names := make([]string, 0, len(tools))
		readOnly := 0
		for _, tool := range tools {
			names = append(names, tool.Name)
			if tool.ReadOnly && !tool.Destructive {
				readOnly++
			}
		}
		log.Info().Str("server", name).Int("tools", len(names)).Int("readOnly", readOnly).Strs("toolNames", names).Msg("mcp tools listed")
	}
}

// runProbe dials the listener this process just bound. It records the protocol
// version the session actually negotiated, calls get_version, get_issues, and
// get_health, then calls get_usage.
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
	healthRes, err := probe.CallTool(pctx, "probe", "get_health", map[string]any{})
	if err != nil {
		plog.Warn().Str("tool", "get_health").Str("err", err.Error()).Msg("mcp probe call failed")
	} else {
		status := healthStatus(healthRes.StructuredContent)
		plog.Info().Str("tool", "get_health").Str("status", status).Msg("mcp probe get_health")
	}
	usageRes, err := probe.CallTool(pctx, "probe", "get_usage", map[string]any{})
	if err != nil {
		plog.Warn().Str("tool", "get_usage").Str("err", err.Error()).Msg("mcp probe call failed")
		return
	}
	source := ""
	if body, ok := usageRes.StructuredContent.(map[string]any); ok {
		source, _ = body["source"].(string)
	}
	plog.Info().Str("tool", "get_usage").Str("source", source).Msg("mcp probe get_usage")
}

func healthStatus(structured any) string {
	if structured == nil {
		return ""
	}
	raw, err := json.Marshal(structured)
	if err != nil {
		return ""
	}
	var body struct {
		Status string `json:"status"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return ""
	}
	return body.Status
}
