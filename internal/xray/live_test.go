//go:build live

package xray

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	mcpclient "github.com/dstekanov/alwayson-learn/internal/mcp/client"
)

// Live tests dial the lab x-ray server. They are not part of make test.
// ALWAYSON_XRAY_URL is the loopback MCP endpoint, for example
// http://127.0.0.1:18086/mcp.

func TestLiveDiscoveryLookupAndMemory(t *testing.T) {
	client := liveClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := client.Discover(ctx); err != nil {
		t.Fatal(err)
	}
	if err := client.WriteAllowed(); err != nil {
		t.Fatal(err)
	}

	web, err := client.Lookup(ctx, "web-0")
	if err != nil {
		t.Fatal(err)
	}
	if web == nil || web.Name != "web-0" || !web.TierKnown || web.Tier != 1 || web.Team != "learn" || !web.BlastKnown || web.Blast != 0.4 {
		t.Fatalf("web-0 = %+v", web)
	}
	if len(web.Calls) != 1 || web.Calls[0] != "payments" {
		t.Fatalf("calls = %v", web.Calls)
	}
	t.Logf("resolved web-0 qn=%s tier=%d team=%s blast=%v calls=%v", web.QN, web.Tier, web.Team, web.Blast, web.Calls)

	for _, name := range []string{"missing-0", "learn"} {
		got, err := client.Lookup(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		if got != nil {
			t.Fatalf("%s resolved to %+v", name, got)
		}
	}

	const (
		workspace = "kind-alwayson-learn"
		cluster   = "https://127.0.0.1:62961"
		uid       = "11111111-1111-1111-1111-111111111111"
	)
	if err := rememberOnce(ctx, client, workspace, cluster, uid, "warning web-0", "Observed Warning BackOff on Pod alwayson-learn/web-0. The cluster event said: the kubelet kept restarting a container that would not stay up. The catalog names this object web-0.", [][2]string{
		{"workspace", workspace},
		{"cluster", cluster},
		{"evidence", uid},
		{"type", "event"},
		{"about", "web-0"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := rememberOnce(ctx, client, workspace, cluster, uid, "warning web-0", "duplicate", nil); err != nil {
		t.Fatal(err)
	}
	distractor := "22222222-2222-2222-2222-222222222222"
	if err := rememberOnce(ctx, client, workspace, cluster, distractor, "warning queue-0", "Observed Warning DiskPressure on Pod alwayson-learn/queue-0. The cluster event said: the node is running out of storage space. The catalog has no service node for this object.", [][2]string{
		{"workspace", workspace},
		{"cluster", cluster},
		{"evidence", distractor},
		{"type", "event"},
	}); err != nil {
		t.Fatal(err)
	}

	notes, err := client.Recall(ctx, "a container that keeps getting restarted because it will not stay up", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) == 0 {
		t.Fatal("recall returned no notes")
	}
	if !strings.Contains(notes[0].Text, "web-0") {
		t.Fatalf("first recalled note = %+v", notes[0])
	}
	t.Logf("semantic recall first=%q", notes[0].Text)

	again, err := client.Recall(ctx, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if countEvidence(again, uid) != 1 {
		t.Fatalf("uid %s stored %d times: %+v", uid, countEvidence(again, uid), again)
	}
}

func TestLivePersistedRecall(t *testing.T) {
	if os.Getenv("ALWAYSON_XRAY_PERSIST") != "1" {
		t.Skip("set ALWAYSON_XRAY_PERSIST=1 after restarting x-ray")
	}
	client := liveClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	notes, err := client.Recall(ctx, "", 20)
	if err != nil {
		t.Fatal(err)
	}
	const uid = "11111111-1111-1111-1111-111111111111"
	if countEvidence(notes, uid) != 1 {
		t.Fatalf("persisted notes = %+v", notes)
	}
	for _, note := range notes {
		if note.Attrs["evidence"] == uid {
			t.Logf("persisted note qn=%s expires=%s text=%q", note.QN, note.Expires, note.Text)
		}
	}
}

func liveClient(t *testing.T) *Client {
	t.Helper()
	raw := os.Getenv("ALWAYSON_XRAY_URL")
	if raw == "" {
		t.Fatal("ALWAYSON_XRAY_URL is empty")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	mgr := mcpclient.Dial(ctx, []mcpclient.ServerSpec{{Name: "xray", URL: raw}}, zerolog.New(os.Stderr), mcpclient.Options{Timeout: 15 * time.Second})
	t.Cleanup(func() { _ = mgr.Close() })
	mgr.Wait(ctx)
	if !mgr.HasServer("xray") {
		t.Fatal("x-ray did not connect")
	}
	protocol, err := mgr.ProtocolVersion("xray")
	if err != nil {
		t.Fatal(err)
	}
	tools, err := mgr.ListTools(ctx, "xray")
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(tools))
	for i, tool := range tools {
		names[i] = tool.Name
	}
	t.Logf("protocol=%s tools=%s", protocol, strings.Join(names, ","))
	return New(mgr, "xray", "catalog", "session", zerolog.New(os.Stderr))
}

// rememberOnce writes a fact note when the exact workspace, cluster, and UID
// are absent. A second call must not write again.
func rememberOnce(ctx context.Context, client *Client, workspace, cluster, uid, title, text string, pairs [][2]string) error {
	found, err := client.EvidenceExists(ctx, workspace, cluster, uid)
	if err != nil {
		return err
	}
	if found {
		return nil
	}
	if pairs == nil {
		return errors.New("evidence was missing and a second write was not provided")
	}
	attrs, err := FormatAttrs(pairs)
	if err != nil {
		return err
	}
	if _, err := client.RememberOnce(ctx, text, title, attrs); err != nil {
		return err
	}
	found, err = client.EvidenceExists(ctx, workspace, cluster, uid)
	if err != nil {
		return err
	}
	if !found {
		return errors.New("remember returned and the exact note was not found")
	}
	return nil
}

func countEvidence(notes []Note, uid string) int {
	n := 0
	for _, note := range notes {
		if note.Attrs["evidence"] == uid || strings.Contains(note.Text, uid) {
			n++
		}
	}
	return n
}
