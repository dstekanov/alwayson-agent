//go:build live

package xray

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	mcpclient "github.com/dstekanov/alwayson-learn/internal/mcp/client"
	"github.com/dstekanov/alwayson-learn/internal/usage"
)

func TestLiveUsageFlushRestartAndOutage(t *testing.T) {
	raw := os.Getenv("ALWAYSON_XRAY_URL")
	if raw == "" {
		t.Fatal("ALWAYSON_XRAY_URL is empty")
	}
	if strings.Contains(raw, ":18086/") || strings.Contains(raw, ":18087/") || strings.HasSuffix(raw, ":18086") || strings.HasSuffix(raw, ":18087") {
		t.Fatal("refusing to write usage notes on a live course map")
	}
	client := dialXRay(t, raw)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	ws := "usage-" + time.Now().UTC().Format("20060102T150405.000000000")
	mem := UsageMemory{Client: client}
	tr := usage.New(usage.Config{Namespace: "alwayson-learn", Workspace: ws, Writer: "live", Memory: mem, Log: zerolog.Nop()})
	lease, err := tr.Begin("gemini-3.8-flash", usage.ComponentReflection, 8)
	if err != nil {
		t.Fatal(err)
	}
	in, out, think := int64(8), int64(2), int64(1)
	tr.Finish(lease, usage.Actual{Input: &in, Output: &out, Thinking: &think, ProviderModel: "gemini-3.8-flash"})
	if err := tr.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	restarted := usage.New(usage.Config{Namespace: "alwayson-learn", Workspace: ws, Writer: "live", Memory: mem, Log: zerolog.Nop()})
	if err := restarted.Load(ctx); err != nil {
		t.Fatal(err)
	}
	snap := restarted.Snapshot()
	if len(snap.Models) != 1 || snap.Models[0].Requests != 1 || snap.Models[0].Input != 8 || snap.Models[0].Output != 2 || snap.Models[0].Thinking != 1 || snap.Models[0].Version != 1 || snap.Source != "xray" {
		t.Fatalf("reloaded = %+v source=%s", snap.Models, snap.Source)
	}
	lease, err = restarted.Begin("gemini-3.8-flash", usage.ComponentReflection, 8)
	if err != nil {
		t.Fatal(err)
	}
	restarted.Finish(lease, usage.Actual{Input: &in, Output: &out, Thinking: &think})
	if err := restarted.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	again := usage.New(usage.Config{Namespace: "alwayson-learn", Workspace: ws, Writer: "live", Memory: mem, Log: zerolog.Nop()})
	if err := again.Load(ctx); err != nil {
		t.Fatal(err)
	}
	snap = again.Snapshot()
	if snap.Models[0].Requests != 2 || snap.Models[0].Input != 16 || snap.Models[0].Version != 2 {
		t.Fatalf("versions were summed or dropped: %+v", snap.Models[0])
	}
	day := time.Now().UTC().Format("2006-01-02")
	page, err := mem.SearchUsage(ctx, "usage_key=usage:alwayson-learn:"+ws+":gemini-3.8-flash:"+day, 100)
	if err != nil {
		t.Fatal(err)
	}
	if !page.SelectedKnown || page.Selected != 1 || page.Returned != 1 || len(page.Notes) != 1 {
		t.Fatalf("scoped usage page = selected %d returned %d notes %d known %v", page.Selected, page.Returned, len(page.Notes), page.SelectedKnown)
	}
	if page.Notes[0].Attrs["usage_version"] != "2" {
		t.Fatalf("kept note = %+v", page.Notes[0].Attrs)
	}
	t.Logf("xray usage workspace=%s version=%d requests=%d qn=%s", ws, snap.Models[0].Version, snap.Models[0].Requests, page.Notes[0].QN)

	down := dialXRay(t, "http://127.0.0.1:1/mcp")
	outage := usage.New(usage.Config{Namespace: "alwayson-learn", Workspace: ws + "-down", Memory: UsageMemory{Client: down}, Log: zerolog.Nop()})
	lease, err = outage.Begin("gemini-decision-1", usage.ComponentDecision, 4)
	if err != nil {
		t.Fatal(err)
	}
	zero := int64(0)
	outage.Finish(lease, usage.Actual{Input: &in, Output: &zero, Thinking: &zero})
	flushCtx, flushCancel := context.WithTimeout(context.Background(), 3*time.Second)
	err = outage.Flush(flushCtx)
	flushCancel()
	if err == nil {
		t.Fatal("flush against a refused port succeeded")
	}
	got := outage.Snapshot().Models[0]
	if got.Requests != 1 || got.Persist != "dirty" {
		t.Fatalf("outage snapshot = %+v", got)
	}
	t.Logf("outage flush kept the in-memory count: %v", err)
	_ = os.Stderr
}

func TestLivePopulatedUsageSelection(t *testing.T) {
	client := dialXRay(t, "http://127.0.0.1:18087/mcp")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	mem := UsageMemory{Client: client}
	page, err := mem.SearchUsage(ctx, "type=usage", 20)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("type=usage limit=20 selected=%d returned=%d known=%v", page.Selected, page.Returned, page.SelectedKnown)
	if !page.SelectedKnown {
		t.Fatal("populated usage search did not report a selected count")
	}
	wideMem := UsageMemory{Client: dialXRay(t, "http://127.0.0.1:18087/mcp")}
	wide, werr := wideMem.SearchUsage(ctx, "type=usage", 100)
	if werr != nil {
		t.Logf("type=usage limit=100 transport error: %v", werr)
	} else {
		t.Logf("type=usage limit=100 selected=%d returned=%d known=%v", wide.Selected, wide.Returned, wide.SelectedKnown)
	}
	key := ""
	for _, note := range page.Notes {
		if note.Attrs["usage_key"] != "" && note.Attrs["type"] == "usage" {
			key = note.Attrs["usage_key"]
			break
		}
	}
	if key == "" {
		t.Fatal("populated page has no usage_key to scope")
	}
	scopedMem := UsageMemory{Client: dialXRay(t, "http://127.0.0.1:18087/mcp")}
	scoped, err := scopedMem.SearchUsage(ctx, "usage_key="+key, 20)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("scoped key limit=20 selected=%d returned=%d known=%v", scoped.Selected, scoped.Returned, scoped.SelectedKnown)
	if !scoped.SelectedKnown || scoped.Selected != scoped.Returned || scoped.Returned == 0 {
		t.Fatalf("scoped usage lookup is not exhaustive: selected=%d returned=%d known=%v", scoped.Selected, scoped.Returned, scoped.SelectedKnown)
	}
	if page.Selected != page.Returned {
		t.Errorf("type=usage page is not exhaustive: selected=%d returned=%d", page.Selected, page.Returned)
	}
	if werr != nil || (wide.SelectedKnown && wide.Selected != wide.Returned) {
		t.Errorf("type=usage limit=100 is not a complete read: err=%v selected=%d returned=%d", werr, wide.Selected, wide.Returned)
	}
}

func dialXRay(t *testing.T, url string) *Client {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	mgr := mcpclient.Dial(ctx, []mcpclient.ServerSpec{{Name: "xray", URL: url}}, zerolog.Nop(), mcpclient.Options{Timeout: 5 * time.Second})
	if mgr == nil {
		t.Fatal("dial returned nil")
	}
	t.Cleanup(func() { _ = mgr.Close() })
	mgr.Wait(ctx)
	return New(mgr, "xray", "catalog", "session", zerolog.Nop())
}
