// Package client is the named registry of upstream MCP sessions.
//
// Dials run concurrently with the events controller. A server that cannot be
// reached is recorded and skipped. It does not stop event ingestion.
package client

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"

	"github.com/dstekanov/alwayson-learn/internal/version"
)

const (
	// maxFrameBytes is the largest response body or stdio frame read before decoding.
	maxFrameBytes = 64 * 1024
	// maxErrLen is the longest error text written to a log.
	maxErrLen = 240
)

var (
	// ErrDisabled is returned by a nil Manager, which means no servers were configured.
	ErrDisabled = errors.New("mcp client is disabled")
	// ErrNotConnected means the named server has no session.
	ErrNotConnected = errors.New("mcp server is not connected")
	// ErrToolFailed means the server accepted the call and reported a tool error.
	ErrToolFailed = errors.New("mcp tool call failed")
	// ErrTooLarge means a tool result exceeded the response bound.
	ErrTooLarge = errors.New("mcp result exceeds 65536 bytes")
	// ErrStdioDenied means the command is not the approved helper.
	ErrStdioDenied = errors.New("stdio command is not the approved helper")

	userinfoPattern = regexp.MustCompile(`://[^/\s:@]+:[^/\s@]+@`)
	bearerPattern   = regexp.MustCompile(`(?i)bearer\s+[a-z0-9._~+/-]+=*`)
)

// ServerSpec is one upstream the host asked to dial.
// TrustedURL, when set, is the only non-loopback URL this spec may use.
// It must equal URL. RootCAs is an extra trust anchor for that endpoint.
// A nil pool uses the system roots. Verification is never disabled.
type ServerSpec struct {
	Name       string
	URL        string
	Command    []string
	Headers    http.Header
	TrustedURL string
	RootCAs    *x509.CertPool
}

// StdioCommand is an additional exact command the host may run.
// Path is resolved with EvalSymlinks. Args and Env must match exactly.
// Env replaces the child environment; it is not merged with the parent.
type StdioCommand struct {
	Path string
	Args []string
	Env  []string
}

// ToolInfo is one tool returned by tools/list.
type ToolInfo struct {
	Server      string
	Name        string
	Description string
	InputSchema map[string]any
	ReadOnly    bool
	Destructive bool
}

// Failure is a dial that did not produce a session.
type Failure struct {
	Name string
	Err  string
}

// Options adjust dials. Timeout zero uses 15s.
type Options struct {
	Timeout    time.Duration
	StdioAllow []StdioCommand
}

type session struct {
	name     string
	protocol string
	tools    []ToolInfo
	client   *mcp.ClientSession
}

type allowedCmd struct {
	path string
	args []string
	env  []string
}

// Manager is the host's registry of MCP client sessions.
type Manager struct {
	mu      sync.Mutex
	logMu   sync.Mutex
	conns   map[string]*session
	failed  []Failure
	log     zerolog.Logger
	timeout time.Duration
	allow   []allowedCmd
	closed  bool
	wg      sync.WaitGroup
	root    context.Context
	cancel  context.CancelFunc
}

// Dial starts one dial per spec and returns immediately.
// An empty spec list returns nil. A list whose dials fail still returns a Manager.
func Dial(ctx context.Context, specs []ServerSpec, log zerolog.Logger, opts Options) *Manager {
	if len(specs) == 0 {
		return nil
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	root, cancel := context.WithCancel(ctx)
	m := &Manager{
		conns:   map[string]*session{},
		log:     log.With().Str("component", "mcp-client").Logger(),
		timeout: timeout,
		allow:   allowList(opts.StdioAllow),
		root:    root,
		cancel:  cancel,
	}
	for _, spec := range specs {
		m.wg.Add(1)
		go func(spec ServerSpec) {
			defer m.wg.Done()
			m.connectOne(spec)
		}(spec)
	}
	return m
}

func allowList(extra []StdioCommand) []allowedCmd {
	var out []allowedCmd
	if exe, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			out = append(out, allowedCmd{path: resolved, args: []string{"mcp-stdio"}, env: []string{}})
		}
	}
	for _, cmd := range extra {
		resolved, err := filepath.EvalSymlinks(cmd.Path)
		if err != nil {
			continue
		}
		out = append(out, allowedCmd{
			path: resolved,
			args: append([]string(nil), cmd.Args...),
			env:  append([]string(nil), cmd.Env...),
		})
	}
	return out
}

func (m *Manager) connectOne(spec ServerSpec) {
	dialCtx, cancel := context.WithTimeout(m.root, m.timeout)
	defer cancel()
	transport, kind, err := m.transport(spec)
	if err != nil {
		m.fail(spec.Name, err)
		return
	}
	impl := &mcp.Implementation{Name: "alwayson-learn", Version: version.Version}
	sdk := mcp.NewClient(impl, &mcp.ClientOptions{Logger: slog.New(slog.DiscardHandler)})
	clientSession, err := sdk.Connect(dialCtx, transport, nil)
	if err != nil {
		m.fail(spec.Name, err)
		return
	}
	protocol := ""
	if init := clientSession.InitializeResult(); init != nil {
		protocol = init.ProtocolVersion
	}
	if !supportedProtocol(protocol) {
		_ = clientSession.Close()
		m.fail(spec.Name, errors.New("mcp server returned no supported protocol version"))
		return
	}
	tools, err := listTools(dialCtx, clientSession, spec.Name)
	if err != nil {
		_ = clientSession.Close()
		m.fail(spec.Name, err)
		return
	}
	conn := &session{name: spec.Name, protocol: protocol, tools: tools, client: clientSession}
	if err := m.publish(conn); err != nil {
		_ = clientSession.Close()
		return
	}
	names := make([]string, len(tools))
	for i, tool := range tools {
		names[i] = tool.Name
	}
	m.logMu.Lock()
	m.log.Info().
		Str("server", spec.Name).
		Str("transport", kind).
		Str("protocolVersion", protocol).
		Strs("tools", names).
		Msg("mcp server connected")
	m.logMu.Unlock()
}

func supportedProtocol(v string) bool {
	return v != "" && slices.Contains(mcp.SupportedProtocolVersions(), v)
}

func listTools(ctx context.Context, session *mcp.ClientSession, server string) ([]ToolInfo, error) {
	var out []ToolInfo
	var cursor string
	for {
		params := &mcp.ListToolsParams{}
		if cursor != "" {
			params.Cursor = cursor
		}
		res, err := session.ListTools(ctx, params)
		if err != nil {
			return nil, err
		}
		if res == nil {
			break
		}
		for _, tool := range res.Tools {
			if tool == nil || tool.Name == "" {
				continue
			}
			info := ToolInfo{
				Server:      server,
				Name:        tool.Name,
				Description: tool.Description,
				InputSchema: schemaMap(tool.InputSchema),
			}
			if tool.Annotations != nil {
				info.ReadOnly = tool.Annotations.ReadOnlyHint
				if tool.Annotations.DestructiveHint != nil {
					info.Destructive = *tool.Annotations.DestructiveHint
				}
			}
			out = append(out, info)
		}
		if res.NextCursor == "" {
			break
		}
		cursor = res.NextCursor
	}
	return out, nil
}

func (m *Manager) transport(spec ServerSpec) (mcp.Transport, string, error) {
	if spec.Name == "" || strings.ContainsAny(spec.Name, "\r\n") {
		return nil, "", errors.New("mcp server name is required")
	}
	if len(spec.Command) > 0 {
		cmd, err := m.stdioCommand(spec.Command)
		if err != nil {
			return nil, "", err
		}
		return &mcp.CommandTransport{
			Command:           cmd,
			MaxLineLength:     maxFrameBytes,
			TerminateDuration: 2 * time.Second,
		}, "stdio", nil
	}
	if err := validateEndpoint(spec.URL, spec.TrustedURL); err != nil {
		return nil, "", err
	}
	u, _ := url.Parse(spec.URL)
	return &mcp.StreamableClientTransport{
		Endpoint:             spec.URL,
		HTTPClient:           endpointClient(m.timeout, spec.Headers, u.Hostname(), spec.RootCAs, spec.TrustedURL != ""),
		MaxRetries:           -1,
		DisableStandaloneSSE: true,
		MaxEventSize:         maxFrameBytes,
	}, "http", nil
}

func (m *Manager) stdioCommand(argv []string) (*exec.Cmd, error) {
	if len(argv) == 0 {
		return nil, ErrStdioDenied
	}
	resolved, err := filepath.EvalSymlinks(argv[0])
	if err != nil {
		return nil, ErrStdioDenied
	}
	var match *allowedCmd
	for i := range m.allow {
		if m.allow[i].path == resolved && slices.Equal(m.allow[i].args, argv[1:]) {
			match = &m.allow[i]
			break
		}
	}
	if match == nil {
		return nil, ErrStdioDenied
	}
	cmd := exec.Command(resolved, match.args...)
	env := match.env
	if env == nil {
		env = []string{}
	}
	// A non-nil empty environment blocks the parent environment, including tokens.
	cmd.Env = append([]string{}, env...)
	cmd.Stderr = os.Stderr
	return cmd, nil
}

func validateEndpoint(raw, trusted string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("invalid mcp server URL")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("invalid mcp server URL")
	}
	if trusted != "" {
		if raw != trusted || u.Scheme != "https" || u.Port() == "" {
			return errors.New("mcp server URL is not the trusted https endpoint")
		}
		return nil
	}
	if !literalLoopback(u.Hostname()) {
		return errors.New("invalid mcp server URL")
	}
	return nil
}

func endpointClient(timeout time.Duration, headers http.Header, hostname string, roots *x509.CertPool, trusted bool) *http.Client {
	dialer := &net.Dialer{Timeout: timeout}
	base, ok := http.DefaultTransport.(*http.Transport)
	var transport *http.Transport
	if ok {
		transport = base.Clone()
	} else {
		transport = &http.Transport{}
	}
	transport.Proxy = func(*http.Request) (*url.URL, error) { return nil, nil }
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return nil, errors.New("mcp dial refused")
		}
		if trusted {
			if !strings.EqualFold(host, hostname) {
				return nil, errors.New("mcp dial refused")
			}
		} else if !literalLoopback(host) {
			return nil, errors.New("mcp dial refused")
		}
		return dialer.DialContext(ctx, network, address)
	}
	transport.TLSClientConfig = &tls.Config{
		MinVersion: tls.VersionTLS12,
		ServerName: hostname,
		RootCAs:    roots,
	}
	transport.ResponseHeaderTimeout = timeout
	transport.TLSHandshakeTimeout = timeout
	transport.ForceAttemptHTTP2 = false
	return &http.Client{
		Transport: &cappedTransport{base: transport, headers: headers.Clone(), max: maxFrameBytes},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("mcp client does not follow redirects")
		},
	}
}

type cappedTransport struct {
	base    http.RoundTripper
	headers http.Header
	max     int64
}

func (t *cappedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	cloned := req.Clone(req.Context())
	for key, values := range t.headers {
		for _, value := range values {
			cloned.Header.Add(key, value)
		}
	}
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	resp, err := base.RoundTrip(cloned)
	if err != nil || resp == nil || resp.Body == nil {
		return resp, err
	}
	resp.Body = &cappedBody{rc: resp.Body, left: t.max, max: t.max}
	return resp, nil
}

type cappedBody struct {
	rc   io.ReadCloser
	left int64
	max  int64
}

func (b *cappedBody) Read(p []byte) (int, error) {
	if b.left <= 0 {
		return 0, fmt.Errorf("mcp response exceeds %d bytes", b.max)
	}
	if int64(len(p)) > b.left {
		p = p[:b.left]
	}
	n, err := b.rc.Read(p)
	b.left -= int64(n)
	if n > 0 && b.left == 0 && err == nil {
		var extra [1]byte
		m, err2 := b.rc.Read(extra[:])
		if m > 0 {
			return n, fmt.Errorf("mcp response exceeds %d bytes", b.max)
		}
		if err2 != nil && !errors.Is(err2, io.EOF) {
			return n, err2
		}
	}
	return n, err
}

func (b *cappedBody) Close() error { return b.rc.Close() }

func literalLoopback(host string) bool {
	host = strings.Trim(host, "[]")
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	return ip.IsLoopback() && !ip.IsUnspecified()
}

func (m *Manager) publish(conn *session) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return errors.New("mcp client is closed")
	}
	if _, ok := m.conns[conn.name]; ok {
		return fmt.Errorf("duplicate mcp server name %q", conn.name)
	}
	m.conns[conn.name] = conn
	return nil
}

func (m *Manager) fail(name string, err error) {
	text := clean(err).Error()
	m.mu.Lock()
	closed := m.closed
	if !closed {
		m.failed = append(m.failed, Failure{Name: name, Err: text})
	}
	m.mu.Unlock()
	if closed {
		return
	}
	m.logMu.Lock()
	m.log.Warn().Str("server", name).Str("err", text).Msg("mcp server unavailable")
	m.logMu.Unlock()
}

// Wait blocks until every dial has finished or ctx is cancelled.
func (m *Manager) Wait(ctx context.Context) {
	if m == nil {
		return
	}
	done := make(chan struct{})
	go func() {
		m.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// Failures returns dials that did not produce a session.
func (m *Manager) Failures() []Failure {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Failure, len(m.failed))
	copy(out, m.failed)
	return out
}

// ProtocolVersion returns the version the session actually negotiated.
func (m *Manager) ProtocolVersion(server string) (string, error) {
	conn, err := m.lookup(server)
	if err != nil {
		return "", err
	}
	return conn.protocol, nil
}

// Servers returns the names of connected sessions, sorted.
func (m *Manager) Servers() []string {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	names := make([]string, 0, len(m.conns))
	for name := range m.conns {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func schemaMap(value any) map[string]any {
	if value == nil {
		return nil
	}
	raw, err := json.Marshal(value)
	if err != nil || len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var out map[string]any
	if json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return out
}

// ListTools returns the tools discovered for one connected server.
func (m *Manager) ListTools(_ context.Context, server string) ([]ToolInfo, error) {
	conn, err := m.lookup(server)
	if err != nil {
		return nil, err
	}
	out := make([]ToolInfo, len(conn.tools))
	copy(out, conn.tools)
	return out, nil
}

// GetVersion calls get_version and decodes the typed build identity.
func (m *Manager) GetVersion(ctx context.Context, server string) (version.Info, error) {
	res, err := m.CallTool(ctx, server, "get_version", map[string]any{})
	if err != nil {
		return version.Info{}, err
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		return version.Info{}, errors.New("mcp get_version result could not be read")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var info version.Info
	if err := dec.Decode(&info); err != nil {
		return version.Info{}, errors.New("mcp get_version result could not be read")
	}
	return info, nil
}

// CallTool invokes one tool. The call context and the manager timeout both bound it.
func (m *Manager) CallTool(ctx context.Context, server, tool string, args map[string]any) (*mcp.CallToolResult, error) {
	conn, err := m.lookup(server)
	if err != nil {
		return nil, err
	}
	callCtx, cancel := context.WithTimeout(ctx, m.timeout)
	defer cancel()
	res, err := conn.client.CallTool(callCtx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, clean(err)
	}
	if res != nil && res.IsError {
		return res, fmt.Errorf("%w: %s", ErrToolFailed, toolText(res))
	}
	if resultTooLarge(res) {
		return nil, ErrTooLarge
	}
	return res, nil
}

func (m *Manager) lookup(server string) (*session, error) {
	if m == nil {
		return nil, ErrDisabled
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, ErrNotConnected
	}
	conn := m.conns[server]
	if conn == nil || conn.client == nil {
		return nil, fmt.Errorf("%w: %s", ErrNotConnected, server)
	}
	return conn, nil
}

// HasServer reports whether a named session is open.
func (m *Manager) HasServer(name string) bool {
	_, err := m.lookup(name)
	return err == nil
}

// Close cancels in-flight dials and closes every session. It is safe to call twice.
func (m *Manager) Close() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	m.mu.Unlock()
	m.cancel()
	m.wg.Wait()
	m.mu.Lock()
	conns := m.conns
	m.conns = map[string]*session{}
	m.mu.Unlock()
	var errs []error
	for name, conn := range conns {
		if conn != nil && conn.client != nil {
			if err := conn.client.Close(); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", name, clean(err)))
			}
		}
	}
	return errors.Join(errs...)
}

func toolText(res *mcp.CallToolResult) string {
	if res == nil {
		return "tool error"
	}
	var b strings.Builder
	for _, item := range res.Content {
		text, ok := item.(*mcp.TextContent)
		if !ok || text == nil {
			continue
		}
		b.WriteString(text.Text)
	}
	s := b.String()
	if s == "" {
		s = "tool error"
	}
	if len(s) > maxErrLen {
		s = s[:maxErrLen] + "..."
	}
	return s
}

func resultTooLarge(res *mcp.CallToolResult) bool {
	if res == nil {
		return false
	}
	n := 0
	if res.StructuredContent != nil {
		raw, err := json.Marshal(res.StructuredContent)
		if err != nil || len(raw) > maxFrameBytes {
			return true
		}
		n += len(raw)
	}
	for _, item := range res.Content {
		text, ok := item.(*mcp.TextContent)
		if ok && text != nil {
			n += len(text.Text)
		}
	}
	return n > maxFrameBytes
}

func clean(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	msg := userinfoPattern.ReplaceAllString(err.Error(), "://")
	msg = bearerPattern.ReplaceAllString(msg, "Bearer")
	if len(msg) > maxErrLen {
		msg = msg[:maxErrLen] + "..."
	}
	if msg == err.Error() {
		return err
	}
	return errors.New(msg)
}
