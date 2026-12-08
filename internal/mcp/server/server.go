// Package server exposes this process as an MCP server.
//
// The tools are get_version, get_issues, get_events, get_services, get_health,
// and get_dependencies. They read this process. A loaded catalog snapshot is
// the service graph; otherwise get_services reads the resolved-service cache.
// Streamable HTTP is stateless. Shutdown closes the listener.
package server

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"

	"github.com/dstekanov/alwayson-learn/internal/version"
)

// maxFrameBytes is the largest MCP HTTP body or stdio frame read before decoding.
const maxFrameBytes = 64 * 1024

// Server is the alwayson-learn MCP server.
type Server struct {
	addr      string
	info      version.Info
	src       Sources
	log       zerolog.Logger
	logMu     sync.Mutex
	mcp       *mcp.Server
	mux       *http.ServeMux
	handler   http.Handler
	http      *http.Server
	bound     atomic.Pointer[string]
	serveDone chan struct{}
	entered   atomic.Int32
}

// New builds a server that serves the read-only tools. It does not listen
// until Start. A nil source returns an empty list from that tool. get_health
// reports unavailable when no reflection record exists.
func New(addr string, info version.Info, log zerolog.Logger, src Sources) *Server {
	impl := &mcp.Implementation{Name: "alwayson-learn", Version: info.Version}
	srv := mcp.NewServer(impl, &mcp.ServerOptions{Logger: slog.New(slog.DiscardHandler)})
	s := &Server{
		addr: addr,
		info: info,
		src:  src,
		log:  log.With().Str("component", "mcp-server").Logger(),
		mcp:  srv,
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "get_version",
		Description: "Return the alwayson-learn build identity: version, commit, build date, and Go version.",
	}, s.getVersion)
	mcp.AddTool(srv, &mcp.Tool{
		Name:         "get_issues",
		Description:  "List open issues in this process, or one issue by exact issue_id. Filters: status, service, severity, tier, blast radius, workspace, cluster, and an RFC3339 time range. Read-only.",
		OutputSchema: listSchema[issueOut]("issues"),
	}, s.getIssues)
	mcp.AddTool(srv, &mcp.Tool{
		Name:         "get_events",
		Description:  "List Warning evidence this process ingested, or one event by exact uid or event_name. series_count is Event.Series.Count. suppressed_callbacks is the dedup ledger and is separate. Read-only.",
		OutputSchema: listSchema[eventOut]("events"),
	}, s.getEvents)
	mcp.AddTool(srv, &mcp.Tool{
		Name:         "get_services",
		Description:  descServices,
		OutputSchema: listSchema[serviceOut]("services"),
	}, s.getServices)
	mcp.AddTool(srv, &mcp.Tool{
		Name:         "get_dependencies",
		Description:  descDeps,
		OutputSchema: listSchema[depOut]("upstream"),
	}, s.getDependencies)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "get_health",
		Description: "Return the latest reflection record for this process. Status is unavailable, failed, degraded, stale, or reviewed. A missing record is unavailable. live is the current open-issue count.",
	}, s.getHealth)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "get_usage",
		Description: "Return per-model usage counters, errors, estimates, and local cap state. Costs are estimates, not an invoice. Read-only.",
	}, s.getUsage)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "get_rules",
		Description: "List operator temporary ingest rules and their status. Empty when rules are off. Read-only. Model output cannot add a rule.",
	}, s.getRules)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "get_predictions",
		Description: "List observed recurrence records. Likelihood is unknown. A prediction does not open an issue. Read-only.",
	}, s.getPredictions)
	stream := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return srv
	}, &mcp.StreamableHTTPOptions{
		Stateless:                    true,
		PropagateRequestCancellation: true,
		MaxRequestBodyBytes:          maxFrameBytes,
		Logger:                       slog.New(slog.DiscardHandler),
	})
	mux := http.NewServeMux()
	mux.Handle("/mcp", stream)
	mux.Handle("/mcp/", stream)
	s.mux = mux
	s.handler = s.guard(mux)
	return s
}

// Mux is the listener mux. Routes added to it pass through the Host and Origin guard.
func (s *Server) Mux() *http.ServeMux {
	if s == nil {
		return nil
	}
	return s.mux
}

// Handle adds a route on the same listener as /mcp. The Host, Origin, and
// cross-site checks wrap every route. Call it before Start.
func (s *Server) Handle(pattern string, h http.Handler) {
	if s == nil || s.mux == nil || h == nil || pattern == "" {
		return
	}
	s.mux.Handle(pattern, h)
}

// Handler is the Streamable HTTP handler, including the Host and Origin checks.
func (s *Server) Handler() http.Handler { return s.handler }

// Addr returns the bound loopback address, or empty before Start.
func (s *Server) Addr() string {
	if s == nil {
		return ""
	}
	p := s.bound.Load()
	if p == nil {
		return ""
	}
	return *p
}

// URL returns the Streamable HTTP endpoint, or empty before Start.
func (s *Server) URL() string {
	addr := s.Addr()
	if addr == "" {
		return ""
	}
	return "http://" + addr + "/mcp"
}

func (s *Server) getVersion(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, version.Info, error) {
	s.entered.Add(1)
	if err := ctx.Err(); err != nil {
		return nil, version.Info{}, err
	}
	return nil, s.info, nil
}

// Start listens on the loopback address and serves until ctx is cancelled.
// The bound address can be a free port chosen by the kernel.
func (s *Server) Start(ctx context.Context) error {
	if err := requireLoopbackAddr(s.addr); err != nil {
		return err
	}
	ln, err := net.Listen("tcp", s.addr)
	if err != nil {
		return errors.New("mcp listen failed")
	}
	tcp, ok := ln.Addr().(*net.TCPAddr)
	if !ok || tcp.IP == nil || !tcp.IP.IsLoopback() {
		_ = ln.Close()
		return errors.New("mcp listen is not a loopback address")
	}
	bound := ln.Addr().String()
	s.bound.Store(&bound)
	s.http = &http.Server{
		Handler:           s.handler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    8 << 10,
	}
	s.serveDone = make(chan struct{})
	go func() {
		<-ctx.Done()
		s.shutdown()
	}()
	go func() {
		defer close(s.serveDone)
		err := s.http.Serve(ln)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.writeLog(func(log zerolog.Logger) {
				log.Error().Str("err", "mcp server stopped").Msg("mcp server stopped")
			})
		}
	}()
	s.writeLog(func(log zerolog.Logger) {
		log.Info().Str("listen", bound).Str("path", "/mcp").Msg("mcp server listening")
	})
	return nil
}

func (s *Server) writeLog(write func(zerolog.Logger)) {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	write(s.log)
}

// Wait shuts the listener down and waits until Serve returns.
func (s *Server) Wait() {
	if s == nil || s.http == nil || s.serveDone == nil {
		return
	}
	s.shutdown()
	<-s.serveDone
}

func (s *Server) shutdown() {
	if s.http == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = s.http.Shutdown(ctx)
}

// RunStdio serves the same tools on stdin and stdout. Logs stay on the caller's logger.
// There is no issue store on this path, so the list tools return an empty list.
func RunStdio(ctx context.Context, info version.Info, log zerolog.Logger) error {
	s := New("", info, log, Sources{})
	return s.mcp.Run(ctx, &mcp.StdioTransport{MaxLineLength: maxFrameBytes})
}

func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bound := s.Addr()
		if !hostAllowed(r.Host, bound) {
			s.writeLog(func(log zerolog.Logger) {
				log.Warn().Str("reason", "host").Msg("mcp request rejected")
			})
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && !originAllowed(origin, r.Host) {
			s.writeLog(func(log zerolog.Logger) {
				log.Warn().Str("reason", "origin").Msg("mcp request rejected")
			})
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
		switch strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))) {
		case "", "same-origin", "none":
		default:
			s.writeLog(func(log zerolog.Logger) {
				log.Warn().Str("reason", "cross-site").Msg("mcp request rejected")
			})
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func hostAllowed(hostport, bound string) bool {
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		host = hostport
		port = ""
	}
	if !literalLoopback(host) {
		return false
	}
	if bound == "" || port == "" {
		return true
	}
	_, boundPort, err := net.SplitHostPort(bound)
	return err == nil && port == boundPort
}

func originAllowed(origin, hostport string) bool {
	if strings.EqualFold(strings.TrimSpace(origin), "null") {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "http" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	if !literalLoopback(u.Hostname()) {
		return false
	}
	return strings.EqualFold(u.Host, hostport)
}

func requireLoopbackAddr(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || !literalLoopback(host) || port == "" {
		return errors.New("mcp listen must be 127.0.0.1:port or [::1]:port")
	}
	return nil
}

func literalLoopback(host string) bool {
	host = strings.Trim(host, "[]")
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	return ip.IsLoopback() && !ip.IsUnspecified()
}
