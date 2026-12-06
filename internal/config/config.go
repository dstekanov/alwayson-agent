// Package config holds the flags-only settings for the events controller.
package config

import (
	"flag"
	"fmt"
	"math"
	"strings"
	"time"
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
	MCPProbe   bool
	MCPServers []MCPServer
	MCPHeaders []MCPHeader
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
	serverArgs      stringList
	headerArgs      stringList
}

// Default returns flag defaults. SkipInfo is on so Normal adds stay out of
// the log while Warning adds are kept.
func Default() Config {
	return Config{
		LogLevel:          "info",
		LogFormat:         "console",
		SkipInfo:          true,
		Dedup:             true,
		DedupWindow:       defaultDedupWindow,
		DedupMaxKeys:      defaultDedupMaxKeys,
		MCPTimeout:        defaultMCPTimeout,
		XRayServer:        "xray",
		XRayMap:           "catalog",
		XRayMemoryMap:     "session",
		ThresholdWarning:  0.2,
		ThresholdCritical: 0.5,
		GeminiAuth:        "apikey",
		DecisionModel:     "gemini-decision-1",
		DecisionsSeverity: true,
		DecisionTimeout:   20 * time.Second,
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
	fs.Var(&c.serverArgs, "mcp-server",
		"Upstream MCP server, repeatable. Format name=http://127.0.0.1:port[/path] or name=cmd:<this-binary> mcp-stdio. An empty HTTP path becomes /mcp.")
	fs.Var(&c.headerArgs, "mcp-header",
		"HTTP header for one named --mcp-server, repeatable. Format name:Key=Value. The value is not logged. Credential header names are rejected.")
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
	return c.validateMCP()
}

func validateThreshold(name string, value float64) error {
	if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > 1 {
		return fmt.Errorf("invalid %s %v (want a finite value from 0 to 1)", name, value)
	}
	return nil
}
