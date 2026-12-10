package client

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"

	mcpserver "github.com/dstekanov/alwayson-learn/internal/mcp/server"
	"github.com/dstekanov/alwayson-learn/internal/version"
)

func TestMain(m *testing.M) {
	if os.Getenv("ALWAYSON_LEARN_MCP_STDIO") == "1" {
		err := mcpserver.RunStdio(context.Background(), version.Info{
			Version:   "stdio-test",
			Commit:    "test",
			BuildDate: "2026-12-04",
			GoVersion: runtime.Version(),
		}, zerolog.New(os.Stderr))
		if err != nil && !errors.Is(err, context.Canceled) && !stdioShutdown(err) {
			os.Stderr.WriteString("stdio helper failed\n")
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func stdioShutdown(err error) bool {
	if err == nil {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "eof") || strings.Contains(msg, "closed") || strings.Contains(msg, "broken pipe")
}

func TestNilManager(t *testing.T) {
	var m *Manager
	if _, err := m.CallTool(context.Background(), "s", "get_version", nil); !errors.Is(err, ErrDisabled) {
		t.Fatalf("CallTool: %v", err)
	}
	if _, err := m.ListTools(context.Background(), "s"); !errors.Is(err, ErrDisabled) {
		t.Fatalf("ListTools: %v", err)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if m.HasServer("s") {
		t.Fatal("nil manager reports a server")
	}
}

func TestUnavailableServerLeavesTheOtherSessionUsable(t *testing.T) {
	info := version.Info{Version: "dev", Commit: "abc", BuildDate: "date", GoVersion: "go1.27.4"}
	s := mcpserver.New("127.0.0.1:0", info, zerolog.Nop(), mcpserver.Sources{})
	hs := httptest.NewServer(s.Handler())
	t.Cleanup(hs.Close)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := ln.Addr().String()
	_ = ln.Close()

	var buf bytes.Buffer
	log := zerolog.New(&buf)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	mgr := Dial(ctx, []ServerSpec{
		{Name: "local", URL: hs.URL + "/mcp"},
		{Name: "down", URL: "http://" + closed + "/mcp"},
	}, log, Options{Timeout: 2 * time.Second})
	t.Cleanup(func() { _ = mgr.Close() })
	mgr.Wait(ctx)

	if !mgr.HasServer("local") || mgr.HasServer("down") {
		t.Fatalf("local=%v down=%v failures=%+v", mgr.HasServer("local"), mgr.HasServer("down"), mgr.Failures())
	}
	got, err := mgr.GetVersion(ctx, "local")
	if err != nil || got.Version != info.Version {
		t.Fatalf("version = %+v, %v", got, err)
	}
	if _, err := mgr.CallTool(ctx, "down", "get_version", nil); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("down call = %v", err)
	}
	if !strings.Contains(buf.String(), "mcp server unavailable") {
		t.Fatalf("log = %s", buf.String())
	}
	protocol, err := mgr.ProtocolVersion("local")
	if err != nil || !supported(protocol) {
		t.Fatalf("protocol = %q, %v", protocol, err)
	}
	t.Logf("negotiated protocol version %s", protocol)
}

func TestHeaderValueIsSentAndNotLogged(t *testing.T) {
	const secret = "local-header-value"
	s := mcpserver.New("127.0.0.1:0", version.Current(), zerolog.Nop(), mcpserver.Sources{})
	var got string
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got == "" {
			got = r.Header.Get("X-Learn")
		}
		s.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(hs.Close)
	var buf bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	mgr := Dial(ctx, []ServerSpec{{
		Name:    "local",
		URL:     hs.URL + "/mcp",
		Headers: http.Header{"X-Learn": []string{secret}},
	}}, zerolog.New(&buf), Options{Timeout: 5 * time.Second})
	t.Cleanup(func() { _ = mgr.Close() })
	mgr.Wait(ctx)
	if _, err := mgr.GetVersion(ctx, "local"); err != nil {
		t.Fatal(err)
	}
	if got != secret {
		t.Fatalf("server saw header %q", got)
	}
	if strings.Contains(buf.String(), secret) {
		t.Fatalf("log contains the header value: %s", buf.String())
	}
}

func TestRedirectsAndProxyStayOnLoopback(t *testing.T) {
	hit := make(chan struct{}, 1)
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		hit <- struct{}{}
	}))
	t.Cleanup(target.Close)
	proxy := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("proxy received a request")
	}))
	t.Cleanup(proxy.Close)
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("http_proxy", proxy.URL)
	t.Setenv("HTTPS_PROXY", proxy.URL)
	t.Setenv("https_proxy", proxy.URL)

	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/mcp", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(redirect.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	mgr := Dial(ctx, []ServerSpec{{Name: "hop", URL: redirect.URL + "/mcp"}}, zerolog.Nop(), Options{Timeout: time.Second})
	t.Cleanup(func() { _ = mgr.Close() })
	mgr.Wait(ctx)
	if mgr.HasServer("hop") {
		t.Fatal("redirecting server was treated as connected")
	}
	select {
	case <-hit:
		t.Fatal("redirect target was contacted")
	default:
	}
	text := mgr.Failures()[0].Err
	if !strings.Contains(text, "redirect") {
		t.Fatalf("failure = %q", text)
	}
}

func TestCredentialURLIsRefusedWithoutLoggingTheSecret(t *testing.T) {
	var buf bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	mgr := Dial(ctx, []ServerSpec{{Name: "bad", URL: "http://user:password@127.0.0.1:9/mcp"}}, zerolog.New(&buf), Options{Timeout: time.Second})
	t.Cleanup(func() { _ = mgr.Close() })
	mgr.Wait(ctx)
	if mgr.HasServer("bad") {
		t.Fatal("credential URL connected")
	}
	if strings.Contains(buf.String(), "password") || strings.Contains(mgr.Failures()[0].Err, "password") {
		t.Fatalf("secret leaked: log=%s err=%s", buf.String(), mgr.Failures()[0].Err)
	}
}

func TestDeniedStdioCommandIsNotExecuted(t *testing.T) {
	var buf bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	mgr := Dial(ctx, []ServerSpec{{Name: "stdio", Command: []string{"/bin/echo", "mcp-stdio"}}}, zerolog.New(&buf), Options{Timeout: time.Second})
	t.Cleanup(func() { _ = mgr.Close() })
	mgr.Wait(ctx)
	if mgr.HasServer("stdio") {
		t.Fatal("denied command connected")
	}
	if len(mgr.Failures()) != 1 || !strings.Contains(mgr.Failures()[0].Err, "not the approved helper") {
		t.Fatalf("failures = %+v", mgr.Failures())
	}
	if strings.Contains(buf.String(), "/bin/echo") {
		t.Fatalf("log names the rejected command: %s", buf.String())
	}
}

func TestStdioAllowRejectsAlteredArgs(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Extra allow entry uses empty args (Lab-style exact argv). Altered args must not match.
	mgr := Dial(ctx, []ServerSpec{{Name: "stdio", Command: []string{exe, "--not-allowed"}}}, zerolog.Nop(), Options{
		Timeout: time.Second,
		StdioAllow: []StdioCommand{{
			Path: exe,
			Args: []string{},
			Env:  []string{"ALWAYSON_LEARN_MCP_STDIO=1", "HOME=/tmp"},
		}},
	})
	t.Cleanup(func() { _ = mgr.Close() })
	mgr.Wait(ctx)
	if mgr.HasServer("stdio") {
		t.Fatal("altered args connected")
	}
	if len(mgr.Failures()) != 1 || !strings.Contains(mgr.Failures()[0].Err, "not the approved helper") {
		t.Fatalf("failures = %+v", mgr.Failures())
	}
}

func TestApprovedStdioHelperListsAndCallsGetVersion(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	mgr := Dial(ctx, []ServerSpec{{Name: "stdio", Command: []string{exe}}}, zerolog.Nop(), Options{
		Timeout: 10 * time.Second,
		StdioAllow: []StdioCommand{{
			Path: exe,
			Env:  []string{"ALWAYSON_LEARN_MCP_STDIO=1"},
		}},
	})
	if mgr == nil {
		t.Fatal("Dial returned nil")
	}
	t.Cleanup(func() { _ = mgr.Close() })
	mgr.Wait(ctx)
	tools, err := mgr.ListTools(ctx, "stdio")
	if err != nil {
		t.Fatalf("list: %v failures=%+v", err, mgr.Failures())
	}
	names := map[string]bool{}
	for _, tool := range tools {
		names[tool.Name] = true
	}
	for _, name := range []string{"get_version", "get_issues", "get_events", "get_services", "get_health", "get_dependencies", "get_usage", "get_rules", "get_predictions"} {
		if !names[name] {
			t.Fatalf("tools = %+v", tools)
		}
	}
	if len(tools) != 9 {
		t.Fatalf("tools = %+v", tools)
	}
	for _, tool := range tools {
		if tool.Name == "get_issues" && tool.InputSchema == nil {
			t.Fatal("get_issues schema was not kept")
		}
	}
	got, err := mgr.GetVersion(ctx, "stdio")
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != "stdio-test" || got.Commit != "test" {
		t.Fatalf("version = %+v", got)
	}
	protocol, err := mgr.ProtocolVersion("stdio")
	if err != nil || !supported(protocol) {
		t.Fatalf("protocol = %q, %v", protocol, err)
	}
	t.Logf("stdio negotiated protocol version %s", protocol)
	if err := mgr.Close(); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.CallTool(ctx, "stdio", "get_version", nil); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("call after close = %v", err)
	}
}

func TestTrustedHTTPSChecksCertificateTokenAndRedirect(t *testing.T) {
	const token = "super-secret-token"
	var saw []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		saw = append(saw, r.Host+r.URL.Path)
		if r.URL.Path == "/go" {
			http.Redirect(w, r, "https://example.invalid/mcp", http.StatusFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "missing", http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/mcp" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	host := srv.Listener.Addr().String()
	hostOnly, _, _ := net.SplitHostPort(host)
	good := endpointClient(2*time.Second, http.Header{"Authorization": []string{"Bearer " + token}}, hostOnly, pool, true)
	resp, err := good.Get(srv.URL + "/mcp")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	missing := endpointClient(2*time.Second, nil, hostOnly, pool, true)
	resp, err = missing.Get(srv.URL + "/mcp")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("missing token status = %d", resp.StatusCode)
	}
	bad := endpointClient(2*time.Second, http.Header{"Authorization": []string{"Bearer " + token}}, hostOnly, x509.NewCertPool(), true)
	if _, err = bad.Get(srv.URL + "/mcp"); err == nil || strings.Contains(err.Error(), token) {
		t.Fatalf("bad certificate err = %v", err)
	}
	redir := endpointClient(2*time.Second, http.Header{"Authorization": []string{"Bearer " + token}}, hostOnly, pool, true)
	if _, err = redir.Get(srv.URL + "/go"); err == nil || !strings.Contains(err.Error(), "redirect") || strings.Contains(err.Error(), token) {
		t.Fatalf("redirect err = %v", err)
	}
	for _, hit := range saw {
		if strings.Contains(hit, "example.invalid") {
			t.Fatalf("redirect was followed: %v", saw)
		}
	}
	if err := validateEndpoint("https://mem.example:8443/mcp", ""); err == nil {
		t.Fatal("untrusted remote URL was accepted")
	}
	if err := validateEndpoint("https://mem.example:8443/mcp", "https://mem.example:8443/other"); err == nil {
		t.Fatal("mismatched trusted URL was accepted")
	}
}

func supported(v string) bool {
	for _, candidate := range mcp.SupportedProtocolVersions() {
		if candidate == v {
			return true
		}
	}
	return false
}
