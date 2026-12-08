package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rs/zerolog"

	mcpclient "github.com/dstekanov/alwayson-learn/internal/mcp/client"
	"github.com/dstekanov/alwayson-learn/internal/version"
)

func TestHostAndOriginAreChecked(t *testing.T) {
	s := New("127.0.0.1:0", version.Current(), zerolog.Nop(), Sources{})
	rejected := []struct {
		host   string
		origin string
	}{
		{host: "evil.example", origin: ""},
		{host: "localhost:9", origin: ""},
		{host: "127.0.0.1:9", origin: "http://evil.example"},
		{host: "127.0.0.1:9", origin: "null"},
		{host: "127.0.0.1:9", origin: "http://user:secret@127.0.0.1:9"},
	}
	for _, tc := range rejected {
		req := httptest.NewRequest(http.MethodPost, "http://"+tc.host+"/mcp", strings.NewReader("{}"))
		req.Host = tc.host
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("host %q origin %q status = %d", tc.host, tc.origin, rec.Code)
		}
		if strings.Contains(rec.Body.String(), "secret") || strings.Contains(rec.Body.String(), "evil.example") {
			t.Fatalf("rejection echoes the request: %s", rec.Body.String())
		}
	}

	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:9/mcp", strings.NewReader("{}"))
	req.Host = "127.0.0.1:9"
	req.Header.Set("Origin", "http://127.0.0.1:9")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code == http.StatusForbidden {
		t.Fatal("loopback origin was rejected")
	}
}

func TestBoundHostPortMustMatch(t *testing.T) {
	s := New("127.0.0.1:0", version.Current(), zerolog.Nop(), Sources{})
	ctx, cancel := context.WithCancel(context.Background())
	defer func() {
		cancel()
		s.Wait()
	}()
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:1/mcp", strings.NewReader("{}"))
	req.Host = "127.0.0.1:1"
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 for a different port", rec.Code)
	}
}

func TestGetVersionRoundTripRecordsNegotiatedProtocol(t *testing.T) {
	info := version.Info{Version: "1.2.3", Commit: "abc", BuildDate: "2026-12-04", GoVersion: "go1.27.4"}
	s := New("127.0.0.1:0", info, zerolog.Nop(), Sources{})
	hs := httptest.NewServer(s.Handler())
	t.Cleanup(hs.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	mgr := mcpclient.Dial(ctx, []mcpclient.ServerSpec{{Name: "local", URL: hs.URL + "/mcp"}}, zerolog.Nop(), mcpclient.Options{Timeout: 5 * time.Second})
	if mgr == nil {
		t.Fatal("Dial returned nil")
	}
	t.Cleanup(func() { _ = mgr.Close() })
	mgr.Wait(ctx)

	protocol, err := mgr.ProtocolVersion("local")
	if err != nil {
		t.Fatal(err)
	}
	if !supported(protocol) {
		t.Fatalf("negotiated protocol %q is not one this SDK reports", protocol)
	}
	t.Logf("negotiated protocol version %s", protocol)

	tools, err := mgr.ListTools(ctx, "local")
	if err != nil {
		t.Fatal(err)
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
	got, err := mgr.GetVersion(ctx, "local")
	if err != nil {
		t.Fatal(err)
	}
	if got != info {
		t.Fatalf("version = %+v, want %+v", got, info)
	}
	if s.entered.Load() != 1 {
		t.Fatalf("handler calls = %d", s.entered.Load())
	}
}

func TestMalformedArgumentsDoNotRunHandler(t *testing.T) {
	s := New("127.0.0.1:0", version.Current(), zerolog.Nop(), Sources{})
	hs := httptest.NewServer(s.Handler())
	t.Cleanup(hs.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	mgr := mcpclient.Dial(ctx, []mcpclient.ServerSpec{{Name: "local", URL: hs.URL + "/mcp"}}, zerolog.Nop(), mcpclient.Options{Timeout: 5 * time.Second})
	t.Cleanup(func() { _ = mgr.Close() })
	mgr.Wait(ctx)

	res, err := mgr.CallTool(ctx, "local", "get_version", map[string]any{"unexpected": true})
	if !errors.Is(err, mcpclient.ErrToolFailed) {
		t.Fatalf("error = %v", err)
	}
	if res == nil || !res.IsError {
		t.Fatalf("result = %+v", res)
	}
	if s.entered.Load() != 0 {
		t.Fatalf("handler ran %d times", s.entered.Load())
	}
}

func TestUnknownToolIsAProtocolError(t *testing.T) {
	s := New("127.0.0.1:0", version.Current(), zerolog.Nop(), Sources{})
	hs := httptest.NewServer(s.Handler())
	t.Cleanup(hs.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	mgr := mcpclient.Dial(ctx, []mcpclient.ServerSpec{{Name: "local", URL: hs.URL + "/mcp"}}, zerolog.Nop(), mcpclient.Options{Timeout: 5 * time.Second})
	t.Cleanup(func() { _ = mgr.Close() })
	mgr.Wait(ctx)

	_, err := mgr.CallTool(ctx, "local", "update_code_graph", map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "unknown tool") {
		t.Fatalf("error = %v", err)
	}
	if s.entered.Load() != 0 {
		t.Fatalf("get_version handler ran for an unknown tool: %d", s.entered.Load())
	}
}

func TestCancelledCallReturns(t *testing.T) {
	s := New("127.0.0.1:0", version.Current(), zerolog.Nop(), Sources{})
	started := make(chan struct{})
	var once sync.Once
	mcp.AddTool(s.mcp, &mcp.Tool{Name: "block", Description: "wait until cancelled"}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, struct{}, error) {
		once.Do(func() { close(started) })
		<-ctx.Done()
		return nil, struct{}{}, ctx.Err()
	})
	hs := httptest.NewServer(s.Handler())
	t.Cleanup(hs.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	mgr := mcpclient.Dial(ctx, []mcpclient.ServerSpec{{Name: "local", URL: hs.URL + "/mcp"}}, zerolog.Nop(), mcpclient.Options{Timeout: 8 * time.Second})
	t.Cleanup(func() { _ = mgr.Close() })
	mgr.Wait(ctx)

	callCtx, stop := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		_, err := mgr.CallTool(callCtx, "local", "block", map[string]any{})
		errCh <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not start")
	}
	stop()
	select {
	case err := <-errCh:
		if err == nil {
			t.Fatal("cancelled call succeeded")
		}
		if !errors.Is(err, context.Canceled) && !strings.Contains(err.Error(), "cancel") {
			t.Fatalf("error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancelled call did not return")
	}
}

func TestListenerClosesOnShutdown(t *testing.T) {
	s := New("127.0.0.1:0", version.Current(), zerolog.Nop(), Sources{})
	ctx, cancel := context.WithCancel(context.Background())
	if err := s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	addr := s.Addr()
	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	cancel()
	s.Wait()
	if _, err := net.DialTimeout("tcp", addr, 200*time.Millisecond); err == nil {
		t.Fatal("listener still accepted a connection")
	}
}

func TestNonLoopbackListenIsRejected(t *testing.T) {
	s := New("0.0.0.0:0", version.Current(), zerolog.Nop(), Sources{})
	if err := s.Start(context.Background()); err == nil {
		t.Fatal("non-loopback listen was accepted")
	}
}

func TestResponseBodyIsCappedBeforeAHugeRead(t *testing.T) {
	s := New("127.0.0.1:0", version.Current(), zerolog.Nop(), Sources{})
	marker := "MARKER-SHOULD-NOT-LEAK"
	mcp.AddTool(s.mcp, &mcp.Tool{Name: "blob", Description: "oversized"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, map[string]string, error) {
		return nil, map[string]string{"blob": marker + strings.Repeat("x", 70*1024)}, nil
	})
	hs := httptest.NewServer(s.Handler())
	t.Cleanup(hs.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	mgr := mcpclient.Dial(ctx, []mcpclient.ServerSpec{{Name: "local", URL: hs.URL + "/mcp"}}, zerolog.Nop(), mcpclient.Options{Timeout: 5 * time.Second})
	t.Cleanup(func() { _ = mgr.Close() })
	mgr.Wait(ctx)
	_, err := mgr.CallTool(ctx, "local", "blob", map[string]any{})
	if err == nil {
		t.Fatal("oversized call succeeded")
	}
	if strings.Contains(err.Error(), marker) {
		t.Fatal("error contains the oversized payload")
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
