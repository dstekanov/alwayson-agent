//go:build live

package reflection

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/rs/zerolog"

	mcpclient "github.com/dstekanov/alwayson-learn/internal/mcp/client"
)

func TestLiveReadHealth(t *testing.T) {
	raw := os.Getenv("ALWAYSON_MCP_URL")
	if raw == "" {
		t.Skip("ALWAYSON_MCP_URL is not set")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := zerolog.Nop()
	probe := mcpclient.Dial(ctx, []mcpclient.ServerSpec{{Name: "local", URL: raw}}, log, mcpclient.Options{Timeout: 15 * time.Second})
	waitCtx, waitCancel := context.WithTimeout(ctx, 15*time.Second)
	probe.Wait(waitCtx)
	waitCancel()
	t.Cleanup(func() { _ = probe.Close() })
	if !probe.HasServer("local") {
		t.Fatal("mcp did not connect")
	}
	body := callLive(t, probe, "get_health", map[string]any{})
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("get_health=%s", encoded)
}

func TestLiveReadNode(t *testing.T) {
	raw := os.Getenv("ALWAYSON_XRAY_URL")
	qn := os.Getenv("ALWAYSON_NODE_QN")
	if raw == "" || qn == "" {
		t.Skip("ALWAYSON_XRAY_URL or ALWAYSON_NODE_QN is not set")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sessions := mcpclient.Dial(ctx, []mcpclient.ServerSpec{{Name: "xray", URL: raw}}, zerolog.Nop(), mcpclient.Options{Timeout: 20 * time.Second})
	waitCtx, waitCancel := context.WithTimeout(ctx, 15*time.Second)
	sessions.Wait(waitCtx)
	waitCancel()
	t.Cleanup(func() { _ = sessions.Close() })
	if !sessions.HasServer("xray") {
		t.Fatal("x-ray did not connect")
	}
	callCtx, callCancel := context.WithTimeout(ctx, 20*time.Second)
	defer callCancel()
	res, err := sessions.CallTool(callCtx, "xray", "get_graph_node", map[string]any{"qn": qn})
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	text := string(encoded)
	if len(text) > 800 {
		text = text[:800]
	}
	t.Logf("node=%s", text)
}
