// Package config holds the flags-only settings for the events controller.
package config

import (
	"flag"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/dstekanov/alwayson-learn/internal/rules"
	"github.com/dstekanov/alwayson-learn/internal/usage"
)

const (
	// defaultDedupWindow is the fixed window used when --dedup-window is 0.
	defaultDedupWindow = 5 * time.Minute
	// defaultDedupMaxKeys is the ledger cap used when --dedup-max-keys is 0.
	defaultDedupMaxKeys = 10000
	// defaultMCPTimeout bounds one MCP dial, tools/list, or tools/call.
	// Zero and negative flag values are handled by Validate and EffectiveMCPTimeout.
	defaultMCPTimeout = 15 * time.Second
)

// Config is the slice of process flags this controller understands.
// An empty Kubeconfig means $KUBECONFIG or ~/.kube/config. An empty Namespace
// watches every namespace. Resync of 0 disables periodic resync.
type Config struct {
	Kubeconfig   string
	Context      string
	Namespace    string
	Resync       time.Duration
	LogLevel     string
	LogFormat    string
	SkipInfo     bool
	Dedup        bool
	DedupWindow  time.Duration
	DedupMaxKeys int
	// MCPListen is the loopback address for this process's MCP server.
	// Empty leaves the server off. Port 0 asks the kernel for a free port.
	MCPListen string
	// MCPTimeout bounds each MCP dial and call. Zero uses 15s.
	MCPTimeout time.Duration
	// MCPProbe lists tools on the local server, calls get_version, and calls
	// one tool this server does not expose.
	MCPProbe     bool
	MCPServers   []MCPServer
	MCPHeaders   []MCPHeader
	MCPAllow     []MCPToolAllow
	GitHubOwners []string
	// TrustedHTTPS is an exact https://host:port/path opt-in for one named server.
	TrustedHTTPS []TrustedEndpoint
	// ReflectionRules applies operator rules at ingest. Default false.
	ReflectionRules bool
	allowArgs       stringList
	ownerArgs       stringList
	trustedArgs     stringList
	ruleArgs        stringList
	// XRayServer is the --mcp-server name that exposes the x-ray tools.
	// The worker runs only when that name is one of the configured servers.
	XRayServer string
	// XRayMap is the catalog snapshot label passed to search_graph.
	// get_graph_node is addressed by qn, which already starts with this label.
	XRayMap string
	// XRayMemoryMap is the session label the server must own for remember.
	// remember takes no map argument, so the client checks the tool description
	// before it writes.
	XRayMemoryMap string
	// Workspace is stamped on remembered notes. Empty uses the kube context.
	Workspace string
	// ThresholdWarning is the inclusive blast radius that opens a warning issue.
	ThresholdWarning float64
	// ThresholdCritical is the inclusive blast radius that opens a critical issue.
	// It must be greater than ThresholdWarning. Both are finite values in [0, 1].
	ThresholdCritical float64
	// Gemini enables the decision client. False does not read an API key.
	Gemini bool
	// GeminiAuth is apikey, adc, or auto. Only apikey can call the Decisions API.
	GeminiAuth string
	// DecisionModel is the Decisions model id. The only accepted value is gemini-decision-1.
	DecisionModel string
	// DecisionsSeverity asks the model to score a new issue. False keeps the starting rank.
	DecisionsSeverity bool
	// DecisionTimeout bounds one Decisions call. Zero uses 20s.
	DecisionTimeout time.Duration
	// Reflection enables the scheduled workspace review. Default false.
	// It does not enable the decision client.
	Reflection                bool
	ReflectionModel           string
	ReflectionInterval        time.Duration
	ReflectionCheckInterval   time.Duration
	ReflectionMinEarlyGap     time.Duration
	ReflectionStaleAfter      time.Duration
	ReflectionTimeout         time.Duration
	ReflectionCallTimeout     time.Duration
	ReflectionStartDelay      time.Duration
	ReflectionPromptKey       string
	ReflectionPromptSeed      string
	ReflectionPromptTTL       time.Duration
	ReflectionMaxRequests     int
	ReflectionMaxInputTokens  int
	ReflectionMaxOutputTokens int
	ReflectionMaxCost         float64
	ReflectionIssueDebounce   time.Duration
	ReflectionCriticalBypass  bool
	UsageFlush                time.Duration
	modelLimitArgs            stringList
	// UI serves the embedded page on the MCP listener. Default true.
	UI bool
	// Chat and Voice are the read-only assistant. They do not enable --gemini.
	Chat           bool
	Voice          bool
	ChatModel      string
	VoiceModel     string
	ChatTimeout    time.Duration
	ChatPromptKey  string
	ChatPromptSeed string
	ChatPromptTTL  time.Duration
	CatalogFile    string
	CatalogTTL     time.Duration
	// Lab04PodMCP opts into the exact in-Pod k8s/github stdio MCP commands.
	// Default false. Without it those commands stay rejected.
	Lab04PodMCP bool
	serverArgs  stringList
	headerArgs  stringList
}

// Default returns flag defaults. SkipInfo is on so Normal adds stay out of
// the log while Warning adds are kept.
func Default() Config {
	return Config{
		LogLevel:                  "info",
		LogFormat:                 "console",
		SkipInfo:                  true,
		Dedup:                     true,
		DedupWindow:               defaultDedupWindow,
		DedupMaxKeys:              defaultDedupMaxKeys,
		MCPTimeout:                defaultMCPTimeout,
		XRayServer:                "xray",
		XRayMap:                   "catalog",
		XRayMemoryMap:             "session",
		ThresholdWarning:          0.2,
		ThresholdCritical:         0.5,
		GeminiAuth:                "apikey",
		DecisionModel:             "gemini-decision-1",
		DecisionsSeverity:         true,
		DecisionTimeout:           20 * time.Second,
		ReflectionModel:           "gemini-3-flash-preview",
		ReflectionInterval:        3 * time.Hour,
		ReflectionCheckInterval:   10 * time.Minute,
		ReflectionMinEarlyGap:     30 * time.Minute,
		ReflectionStaleAfter:      6 * time.Hour,
		ReflectionTimeout:         5 * time.Minute,
		ReflectionCallTimeout:     3 * time.Minute,
		ReflectionStartDelay:      time.Minute,
		ReflectionPromptKey:       "reflection-system-prompt",
		ReflectionPromptTTL:       5 * time.Minute,
		ReflectionMaxRequests:     0,
		ReflectionMaxInputTokens:  0,
		ReflectionMaxOutputTokens: 0,
		ReflectionMaxCost:         0,
		ReflectionIssueDebounce:   45 * time.Second,
		ReflectionCriticalBypass:  true,
		UsageFlush:                time.Minute,
		UI:                        true,
		Chat:                      true,
		Voice:                     true,
		ChatModel:                 "gemini-3-flash-preview",
		VoiceModel:                "gemini-3.8-live",
		ChatTimeout:               2 * time.Minute,
		ChatPromptKey:             "chat-system-prompt",
		ChatPromptTTL:             5 * time.Minute,
		CatalogTTL:                5 * time.Minute,
	}
}

// AddFlags registers the controller flags on fs.
func (c *Config) AddFlags(fs *flag.FlagSet) {
	fs.StringVar(&c.Kubeconfig, "kubeconfig", c.Kubeconfig,
		"Path to a kubeconfig file. Defaults to $KUBECONFIG or ~/.kube/config. If no file is found, in-cluster config is used.")
	fs.StringVar(&c.Context, "context", c.Context,
		"Kubeconfig context to use. Defaults to the current-context.")
	fs.StringVar(&c.Namespace, "namespace", c.Namespace,
		"Namespace to watch. Empty (default) watches Events in all namespaces.")
	fs.DurationVar(&c.Resync, "resync", c.Resync,
		"Informer resync period. 0 disables periodic resync (default).")
	fs.StringVar(&c.LogLevel, "log-level", c.LogLevel,
		"Log level: trace, debug, info, warn, or error.")
	fs.StringVar(&c.LogFormat, "log-format", c.LogFormat,
		"Log format: json or console.")
	fs.BoolVar(&c.SkipInfo, "skip-info", c.SkipInfo,
		"Skip logging events that would be written at info level (Normal event adds). Warning events and controller lifecycle logs are still written. Normal update/delete logs stay at debug and still follow --log-level.")
	fs.BoolVar(&c.Dedup, "dedup", c.Dedup,
		"Deduplicate repeated Events that share type, reason, involved object, note, and reporting controller. The first occurrence is logged; later adds and updates in the fixed window are suppressed and summarized.")
	fs.DurationVar(&c.DedupWindow, "dedup-window", c.DedupWindow,
		"Fixed dedup window, measured from the first occurrence. 0 uses the default of 5m.")
	fs.IntVar(&c.DedupMaxKeys, "dedup-max-keys", c.DedupMaxKeys,
		"Maximum dedup keys. 0 uses the default of 10000. At the cap, the least recently updated key is evicted.")
	fs.BoolVar(&c.Lab04PodMCP, "lab04-pod-mcp", c.Lab04PodMCP,
		"Allow the exact Lab 04 Pod stdio MCP commands for servers named k8s and github. Default false. Does not allow arbitrary commands.")
	fs.Var(&c.serverArgs, "mcp-server",
		"Upstream MCP server, repeatable. Format name=http://127.0.0.1:port[/path], name=https://127.0.0.1:port/path, or name=cmd:<this-binary> mcp-stdio. With --lab04-pod-mcp, also name=cmd:/usr/local/bin/kubernetes-mcp-server --config /etc/alwayson/k8s-mcp.toml and name=cmd:/usr/local/bin/github-mcp-server stdio --read-only --tools=get_file_contents,get_latest_release,list_releases. A non-loopback server must be https and must match --mcp-trusted-https exactly.")
	fs.Var(&c.trustedArgs, "mcp-trusted-https",
		"Exact trusted HTTPS endpoint for one named server, repeatable. Format name=https://host:port/path. TLS verification stays on. The bearer comes from MCP_<NAME>_TOKEN, not from this flag.")
	fs.Var(&c.headerArgs, "mcp-header",
		"HTTP header for one named --mcp-server, repeatable. Format name:Key=Value. The value is not logged. Credential header names are rejected.")
	fs.Var(&c.allowArgs, "mcp-allow-tools",
		"Read-only tools from one upstream MCP server that chat may call, repeatable. Format server=tool,tool,prefix_*. A server without this flag is not offered to the model. Bare * is rejected.")
	fs.Var(&c.ownerArgs, "mcp-github-owner",
		"GitHub owner or owner/repo a github MCP server may read, repeatable. Required when a server is named github or gh.")
	fs.StringVar(&c.MCPListen, "mcp-listen", c.MCPListen,
		"Loopback address for this process's MCP server at /mcp. Empty disables it. Example: 127.0.0.1:0.")
	fs.DurationVar(&c.MCPTimeout, "mcp-timeout", c.MCPTimeout,
		"Timeout for one MCP dial, tools/list, or tools/call. 0 uses 15s.")
	fs.BoolVar(&c.MCPProbe, "mcp-probe", c.MCPProbe,
		"After startup, list tools on the local MCP server, call get_version, and call one tool that is not exposed.")
	fs.StringVar(&c.XRayServer, "xray-server", c.XRayServer,
		"Name of the --mcp-server that exposes x-ray tools. Default xray. The observation worker starts only when this name is configured as an --mcp-server.")
	fs.StringVar(&c.XRayMap, "xray-map", c.XRayMap,
		"Catalog map label for service lookup. Default catalog. get_graph_node uses a qn that starts with this label.")
	fs.StringVar(&c.XRayMemoryMap, "xray-memory-map", c.XRayMemoryMap,
		"Session map the x-ray server must own for remember. Default session. recall and remember do not take a map; search_graph uses this label to find an existing note.")
	fs.StringVar(&c.Workspace, "workspace", c.Workspace,
		"Workspace stamped on remembered notes and issues. Empty uses the kube context the process connected with.")
	fs.Float64Var(&c.ThresholdWarning, "threshold-warning", c.ThresholdWarning,
		"Inclusive blast radius that opens a warning issue. Default 0.2. A known radius below this is remembered and does not open an issue.")
	fs.Float64Var(&c.ThresholdCritical, "threshold-critical", c.ThresholdCritical,
		"Inclusive blast radius that opens a critical issue. Default 0.5. Must be greater than --threshold-warning.")
	fs.BoolVar(&c.Gemini, "gemini", c.Gemini,
		"Enable the Gemini decision client. Default false. The API key is read from GEMINI_API_KEY and is not logged.")
	fs.StringVar(&c.GeminiAuth, "gemini-auth", c.GeminiAuth,
		"Decision auth mode: apikey, adc, or auto. Only apikey calls the Gemini Developer API. adc and auto keep the starting severity.")
	fs.StringVar(&c.DecisionModel, "decision-model", c.DecisionModel,
		"Decision model id. The only accepted value is gemini-decision-1.")
	fs.BoolVar(&c.DecisionsSeverity, "decisions-severity", c.DecisionsSeverity,
		"Ask gemini-decision-1 to score a new issue. Default true. False keeps the starting severity. Requires --gemini.")
	fs.DurationVar(&c.DecisionTimeout, "decision-timeout", c.DecisionTimeout,
		"Timeout for one Decisions call. 0 uses 20s.")
	fs.BoolVar(&c.Reflection, "reflection", c.Reflection,
		"Run the scheduled reflection loop. Default false. Requires the x-ray pipeline. Does not enable --gemini.")
	fs.StringVar(&c.ReflectionModel, "reflection-model", c.ReflectionModel,
		"Model id for reflection GenerateContent calls. Default gemini-3-flash-preview. The process does not discover or replace this id.")
	fs.DurationVar(&c.ReflectionInterval, "reflection-interval", c.ReflectionInterval,
		"Scheduled reflection interval when the workspace needs review. Default 3h. 0 uses the default.")
	fs.DurationVar(&c.ReflectionCheckInterval, "reflection-check-interval", c.ReflectionCheckInterval,
		"How often to compare the workspace fingerprint. Default 10m.")
	fs.DurationVar(&c.ReflectionMinEarlyGap, "reflection-min-early-gap", c.ReflectionMinEarlyGap,
		"Minimum gap before a fingerprint change starts a pass. Default 30m.")
	fs.DurationVar(&c.ReflectionStaleAfter, "reflection-stale-after", c.ReflectionStaleAfter,
		"Age after which a reflection summary is stale. Default 6h.")
	fs.DurationVar(&c.ReflectionTimeout, "reflection-timeout", c.ReflectionTimeout,
		"Timeout for one whole reflection pass. Default 5m.")
	fs.DurationVar(&c.ReflectionCallTimeout, "reflection-call-timeout", c.ReflectionCallTimeout,
		"Timeout for one reflection model call. Default 3m.")
	fs.DurationVar(&c.ReflectionStartDelay, "reflection-start-delay", c.ReflectionStartDelay,
		"Delay before the first reflection check. Default 1m.")
	fs.StringVar(&c.ReflectionPromptKey, "reflection-prompt-key", c.ReflectionPromptKey,
		"Name of the reflection system prompt in x-ray memory. The note memory_key is prompt:<name>. Default reflection-system-prompt.")
	fs.StringVar(&c.ReflectionPromptSeed, "reflection-prompt-seed", c.ReflectionPromptSeed,
		"Local approved file written once when the prompt note is absent. Example: docs/reflection-system-prompt.md.")
	fs.DurationVar(&c.ReflectionPromptTTL, "reflection-prompt-ttl", c.ReflectionPromptTTL,
		"How long a loaded system prompt is cached. Default 5m. After it expires, a failed read uses the cached copy when one exists.")
	fs.IntVar(&c.ReflectionMaxRequests, "reflection-max-requests", c.ReflectionMaxRequests,
		"Accepted and ignored. A pass stops on the turn cap, the tool cap, the timeout, or cancellation. A 429, 503, or 504 is retried once per turn.")
	fs.IntVar(&c.ReflectionMaxInputTokens, "reflection-max-input-tokens", c.ReflectionMaxInputTokens,
		"Accepted and ignored. Input tokens are recorded and do not stop a pass.")
	fs.IntVar(&c.ReflectionMaxOutputTokens, "reflection-max-output-tokens", c.ReflectionMaxOutputTokens,
		"Accepted and ignored. The provider call does not set maxOutputTokens or a thinking budget.")
	fs.Float64Var(&c.ReflectionMaxCost, "reflection-max-cost", c.ReflectionMaxCost,
		"Accepted and ignored. The pass records an estimate and does not stop on it.")
	fs.DurationVar(&c.ReflectionIssueDebounce, "reflection-issue-debounce", c.ReflectionIssueDebounce,
		"How long to batch issue open, close, merge, and severity changes before a reflection pass. Default 45s.")
	fs.BoolVar(&c.ReflectionCriticalBypass, "reflection-critical-bypass", c.ReflectionCriticalBypass,
		"A new or raised warning or critical issue bypasses the early gap once. Other issue changes wait. Default true.")
	fs.BoolVar(&c.ReflectionRules, "reflection-rules", c.ReflectionRules,
		"Apply operator rules from --reflection-rule to warning ingest. Default false. Critical events, unknown services, and model output are not rules.")
	fs.Var(&c.ruleArgs, "reflection-rule",
		"Operator rule, repeatable, used only with --reflection-rules. Format action|ttl|reason|k=v,k=v. action is suppress or downgrade. Keys: namespace, kind, name_prefix, service, event_reason, message, max_hits.")
	fs.Var(&c.modelLimitArgs, "model-limit",
		"Repeatable local cap name=rpm:N,rph:N,rpd:N,tpm:N,tph:N,tpd:N,vpd:N,cpd:N. 0 on a field is unlimited. default or * sets the baseline. With no flag the baseline is rpm:20,rph:200,rpd:500,tpm:200000,tph:1000000,tpd:2000000,vpd:30,cpd:0. All-unlimited learning profile: --model-limit=default=rpm:0,rph:0,rpd:0,tpm:0,tph:0,tpd:0,vpd:0,cpd:0.")
	fs.DurationVar(&c.UsageFlush, "usage-flush", c.UsageFlush,
		"How often dirty daily usage snapshots are written to x-ray. Default 1m. Shutdown flushes once more.")
	fs.BoolVar(&c.UI, "ui", c.UI,
		"Serve the embedded UI and read-only /api on the MCP listener. Default true. Requires --mcp-listen.")
	fs.BoolVar(&c.Chat, "chat", c.Chat,
		"Enable POST /api/chat. Default true. The model is not called until a request arrives, and only with the verified chat prompt.")
	fs.BoolVar(&c.Voice, "voice", c.Voice,
		"Enable the /api/voice WebSocket. Default true. The API key stays on the server. The microphone starts only after a click.")
	fs.StringVar(&c.ChatModel, "chat-model", c.ChatModel,
		"GenerateContent model for chat. Default gemini-3-flash-preview, which is a supported generateContent model. The process does not substitute another model.")
	fs.StringVar(&c.VoiceModel, "voice-model", c.VoiceModel,
		"Gemini Live model for voice. Default gemini-3.8-live, which supports bidiGenerateContent. The process does not substitute another model.")
	fs.DurationVar(&c.ChatTimeout, "chat-timeout", c.ChatTimeout,
		"Timeout for one chat request, including its tool loop. Default 2m.")
	fs.StringVar(&c.ChatPromptKey, "chat-prompt-key", c.ChatPromptKey,
		"Name of the chat system prompt in x-ray memory. The note memory_key is prompt:<name>. Default chat-system-prompt.")
	fs.StringVar(&c.ChatPromptSeed, "chat-prompt-seed", c.ChatPromptSeed,
		"Approved chat prompt file, written once when that memory key is absent. Example: docs/chat-system-prompt.md.")
	fs.DurationVar(&c.ChatPromptTTL, "chat-prompt-ttl", c.ChatPromptTTL,
		"How long a verified chat prompt is cached. Default 5m.")
	fs.StringVar(&c.CatalogFile, "catalog-file", c.CatalogFile,
		"Servicemap JSON loaded as the service catalog before x-ray refresh. Example: testdata/xray/catalog.json.")
	fs.DurationVar(&c.CatalogTTL, "catalog-ttl", c.CatalogTTL,
		"How long a catalog snapshot is reused before /api/graph asks x-ray again. Default 5m.")
}

// XRayEnabled reports whether --xray-server names one configured --mcp-server.
// An empty --xray-server leaves the observation worker off.
func (c Config) XRayEnabled() bool {
	name := strings.TrimSpace(c.XRayServer)
	if name == "" {
		return false
	}
	for _, server := range c.MCPServers {
		if server.Name == name {
			return true
		}
	}
	return false
}

// EffectiveDedupWindow returns the fixed window the process will use.
// Zero and negative values use the 5m default. Validate rejects negatives.
func (c Config) EffectiveDedupWindow() time.Duration {
	if c.DedupWindow <= 0 {
		return defaultDedupWindow
	}
	return c.DedupWindow
}

// EffectiveDedupMaxKeys returns the ledger cap the process will use.
// Zero and negative values use 10000. Validate rejects negatives.
func (c Config) EffectiveDedupMaxKeys() int {
	if c.DedupMaxKeys <= 0 {
		return defaultDedupMaxKeys
	}
	return c.DedupMaxKeys
}

// EffectiveDecisionTimeout returns the per-call decision budget.
// Zero uses 20s. Validate rejects a negative value.
func (c Config) EffectiveDecisionTimeout() time.Duration {
	if c.DecisionTimeout <= 0 {
		return 20 * time.Second
	}
	return c.DecisionTimeout
}

// EffectiveMCPTimeout returns the per-call MCP budget.
// Zero and negative values use 15s. Validate rejects negatives.
func (c Config) EffectiveMCPTimeout() time.Duration {
	if c.MCPTimeout <= 0 {
		return defaultMCPTimeout
	}
	return c.MCPTimeout
}

// Validate checks values that the flag parser accepts but the controller rejects.
func (c *Config) Validate() error {
	if c.Resync < 0 {
		return fmt.Errorf("invalid --resync %q (want >= 0)", c.Resync.String())
	}
	if c.DedupWindow < 0 {
		return fmt.Errorf("invalid --dedup-window %q (want >= 0)", c.DedupWindow.String())
	}
	if c.DedupMaxKeys < 0 {
		return fmt.Errorf("invalid --dedup-max-keys %d (want >= 0)", c.DedupMaxKeys)
	}
	if c.MCPTimeout < 0 {
		return fmt.Errorf("invalid --mcp-timeout %q (want >= 0)", c.MCPTimeout.String())
	}
	if err := validateThreshold("--threshold-warning", c.ThresholdWarning); err != nil {
		return err
	}
	if err := validateThreshold("--threshold-critical", c.ThresholdCritical); err != nil {
		return err
	}
	if c.ThresholdWarning >= c.ThresholdCritical {
		return fmt.Errorf("invalid thresholds: --threshold-warning %v must be below --threshold-critical %v", c.ThresholdWarning, c.ThresholdCritical)
	}
	if c.DecisionTimeout < 0 {
		return fmt.Errorf("invalid --decision-timeout %q (want >= 0)", c.DecisionTimeout.String())
	}
	auth := strings.ToLower(strings.TrimSpace(c.GeminiAuth))
	if auth == "" {
		auth = "apikey"
	}
	switch auth {
	case "apikey", "adc", "auto":
	default:
		return fmt.Errorf("invalid --gemini-auth %q (want apikey, adc, or auto)", c.GeminiAuth)
	}
	model := strings.TrimSpace(c.DecisionModel)
	if model == "" {
		model = "gemini-decision-1"
	}
	if model != "gemini-decision-1" {
		return fmt.Errorf("invalid --decision-model %q (want gemini-decision-1)", c.DecisionModel)
	}
	c.DecisionModel = model
	c.GeminiAuth = auth
	if err := c.validateReflection(); err != nil {
		return err
	}
	if err := c.validateSurface(); err != nil {
		return err
	}
	return c.validateMCP()
}

func (c *Config) validateSurface() error {
	for _, item := range []struct {
		name string
		d    time.Duration
	}{
		{"--chat-timeout", c.ChatTimeout},
		{"--chat-prompt-ttl", c.ChatPromptTTL},
		{"--catalog-ttl", c.CatalogTTL},
	} {
		if item.d < 0 {
			return fmt.Errorf("invalid %s %q (want >= 0)", item.name, item.d.String())
		}
	}
	c.ChatModel = strings.TrimSpace(c.ChatModel)
	c.VoiceModel = strings.TrimSpace(c.VoiceModel)
	if err := validateAssistantModel("--chat-model", c.ChatModel); err != nil {
		return err
	}
	if err := validateAssistantModel("--voice-model", c.VoiceModel); err != nil {
		return err
	}
	c.ChatPromptKey = strings.TrimSpace(c.ChatPromptKey)
	if c.ChatPromptKey == "" || strings.ContainsAny(c.ChatPromptKey, " \t=,") {
		return fmt.Errorf("invalid --chat-prompt-key %q", c.ChatPromptKey)
	}
	c.ChatPromptSeed = strings.TrimSpace(c.ChatPromptSeed)
	c.CatalogFile = strings.TrimSpace(c.CatalogFile)
	if c.ChatTimeout == 0 {
		c.ChatTimeout = 2 * time.Minute
	}
	if c.ChatPromptTTL == 0 {
		c.ChatPromptTTL = 5 * time.Minute
	}
	if c.CatalogTTL == 0 {
		c.CatalogTTL = 5 * time.Minute
	}
	return nil
}

func validateAssistantModel(flagName, model string) error {
	model = strings.TrimSpace(model)
	bare := strings.TrimPrefix(model, "models/")
	if model == "" || bare == "" || bare == "gemini-decision-1" || strings.ContainsAny(model, " \t?#") {
		return fmt.Errorf("invalid %s %q", flagName, model)
	}
	if strings.Contains(model, "/") && !strings.HasPrefix(model, "models/") {
		return fmt.Errorf("invalid %s %q", flagName, model)
	}
	if strings.Count(model, "/") > 1 {
		return fmt.Errorf("invalid %s %q", flagName, model)
	}
	return nil
}

// OperatorRules parses --reflection-rule for one workspace.
// The workspace is the one the process is running, not a value from the rule text.
func (c Config) OperatorRules(workspace string) ([]rules.Rule, []time.Duration, error) {
	if !c.ReflectionRules {
		return nil, nil, nil
	}
	var parsed []rules.Rule
	var ttls []time.Duration
	for _, raw := range c.ruleArgs {
		rule, ttl, err := rules.ParseOperator(workspace, raw)
		if err != nil {
			return nil, nil, err
		}
		parsed = append(parsed, rule)
		ttls = append(ttls, ttl)
	}
	return parsed, ttls, nil
}

func (c *Config) validateReflection() error {
	for _, item := range []struct {
		name string
		d    time.Duration
	}{
		{"--reflection-interval", c.ReflectionInterval},
		{"--reflection-check-interval", c.ReflectionCheckInterval},
		{"--reflection-min-early-gap", c.ReflectionMinEarlyGap},
		{"--reflection-stale-after", c.ReflectionStaleAfter},
		{"--reflection-timeout", c.ReflectionTimeout},
		{"--reflection-call-timeout", c.ReflectionCallTimeout},
		{"--reflection-start-delay", c.ReflectionStartDelay},
		{"--reflection-prompt-ttl", c.ReflectionPromptTTL},
		{"--reflection-issue-debounce", c.ReflectionIssueDebounce},
		{"--usage-flush", c.UsageFlush},
	} {
		if item.d < 0 {
			return fmt.Errorf("invalid %s %q (want >= 0)", item.name, item.d.String())
		}
	}
	if c.ReflectionMaxRequests < 0 || c.ReflectionMaxInputTokens < 0 || c.ReflectionMaxOutputTokens < 0 {
		return fmt.Errorf("invalid reflection budget (want >= 0)")
	}
	if math.IsNaN(c.ReflectionMaxCost) || math.IsInf(c.ReflectionMaxCost, 0) || c.ReflectionMaxCost < 0 {
		return fmt.Errorf("invalid --reflection-max-cost %v (want >= 0)", c.ReflectionMaxCost)
	}
	c.ReflectionModel = strings.TrimSpace(c.ReflectionModel)
	if c.ReflectionModel == "" {
		c.ReflectionModel = "gemini-3-flash-preview"
	}
	c.ReflectionPromptKey = strings.TrimSpace(c.ReflectionPromptKey)
	if c.ReflectionPromptKey == "" || strings.ContainsAny(c.ReflectionPromptKey, " \t=,") {
		return fmt.Errorf("invalid --reflection-prompt-key %q", c.ReflectionPromptKey)
	}
	if !c.ReflectionRules && len(c.ruleArgs) > 0 {
		return fmt.Errorf("invalid --reflection-rule (requires --reflection-rules)")
	}
	c.ReflectionPromptSeed = strings.TrimSpace(c.ReflectionPromptSeed)
	if _, _, err := usage.ParseLimits([]string(c.modelLimitArgs)); err != nil {
		return err
	}
	return nil
}

// ModelLimits returns the raw --model-limit values.
func (c Config) ModelLimits() []string {
	return append([]string(nil), c.modelLimitArgs...)
}

func validateThreshold(name string, value float64) error {
	if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > 1 {
		return fmt.Errorf("invalid %s %v (want a finite value from 0 to 1)", name, value)
	}
	return nil
}
