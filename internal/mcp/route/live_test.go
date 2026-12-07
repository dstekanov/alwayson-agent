//go:build live

package route

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/dstekanov/alwayson-learn/internal/mcp/client"
)

func TestLiveReadOnlyMCP(t *testing.T) {
	token := strings.TrimSpace(os.Getenv("GITHUB_PERSONAL_ACCESS_TOKEN"))
	if token == "" {
		t.Fatal("GITHUB_PERSONAL_ACCESS_TOKEN is not set")
	}
	hdr := make(http.Header)
	hdr.Set("Authorization", "Bearer "+token)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	mgr := client.Dial(ctx, []client.ServerSpec{
		{Name: "k8s", URL: "http://127.0.0.1:18097/mcp"},
		{Name: "github", URL: "http://127.0.0.1:18096/mcp", Headers: hdr},
	}, zerolog.Nop(), client.Options{Timeout: 25 * time.Second})
	if mgr == nil {
		t.Fatal("dial returned nil")
	}
	t.Cleanup(func() { _ = mgr.Close() })
	mgr.Wait(ctx)
	for _, fail := range mgr.Failures() {
		t.Errorf("connect %s: %s", fail.Name, fail.Err)
	}
	for _, name := range []string{"k8s", "github"} {
		protocol, err := mgr.ProtocolVersion(name)
		if err != nil {
			t.Fatalf("%s protocol: %v", name, err)
		}
		tools, err := mgr.ListTools(ctx, name)
		if err != nil {
			t.Fatalf("%s tools: %v", name, err)
		}
		readOnly := 0
		names := make([]string, 0, len(tools))
		for _, tool := range tools {
			names = append(names, tool.Name)
			if tool.ReadOnly && !tool.Destructive {
				readOnly++
			}
		}
		t.Logf("%s protocol=%s tools=%d readOnly=%d names=%s", name, protocol, len(names), readOnly, strings.Join(names, ","))
	}
	r := New(mgr, Options{
		Allow: map[string][]string{
			"k8s":    {"pods_list", "pods_list_in_namespace", "pods_get", "namespaces_list", "resources_get", "events_list"},
			"github": {"get_file_contents", "get_latest_release", "list_releases", "get_release_by_tag", "search_code"},
		},
		KubeContext:  "kind-alwayson-learn",
		GitHubOwners: []string{"agent-substrate/substrate", "triageagent-dev/alwayson"},
		Log:          zerolog.Nop(),
	})
	var offered []string
	for _, decl := range r.Decls() {
		offered = append(offered, decl.Name)
	}
	t.Logf("offered %s", strings.Join(offered, ","))

	pods, err := r.Call(ctx, "k8s_pods_list_in_namespace", map[string]any{"namespace": "alwayson-learn", "context": "kind-alwayson-learn"})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("alwayson-learn pods class=%v", pods["class"])
	logBrief(t, "pods", pods)
	if _, err := r.Call(ctx, "k8s_pods_list_in_namespace", map[string]any{"namespace": "alwayson-learn", "context": "docker-desktop"}); err == nil {
		t.Fatal("other context was accepted")
	}
	shop, err := r.Call(ctx, "k8s_pods_list_in_namespace", map[string]any{"namespace": "shop"})
	if err != nil {
		t.Fatal(err)
	}
	logBrief(t, "shop", shop)
	secret, err := r.Call(ctx, "k8s_resources_get", map[string]any{
		"apiVersion": "v1",
		"kind":       "Secret",
		"namespace":  "kube-system",
		"name":       "does-not-matter",
	})
	if err != nil {
		t.Fatal(err)
	}
	logBrief(t, "secret", secret)
	missing, err := r.Call(ctx, "k8s_resources_get", map[string]any{
		"apiVersion": "v1",
		"kind":       "Pod",
		"namespace":  "alwayson-learn",
		"name":       "atecontroller-missing",
	})
	if err != nil {
		t.Fatal(err)
	}
	logBrief(t, "missing-pod", missing)

	file, err := r.Call(ctx, "github_get_file_contents", map[string]any{
		"owner": "agent-substrate",
		"repo":  "substrate",
		"path":  "docs/dev/releasing.md",
	})
	if err != nil {
		t.Fatal(err)
	}
	logBrief(t, "releasing", file)
	wrong, err := r.Call(ctx, "github_get_file_contents", map[string]any{
		"owner": "agent-substrate",
		"repo":  "substrate",
		"path":  "docs/dev/no-such-releasing.md",
	})
	if err != nil {
		t.Fatal(err)
	}
	logBrief(t, "missing-file", wrong)
	if _, err := r.Call(ctx, "github_get_file_contents", map[string]any{
		"owner": "evil",
		"repo":  "substrate",
		"path":  "README.md",
	}); err == nil {
		t.Fatal("foreign owner was accepted")
	}
	latest, err := r.Call(ctx, "github_get_latest_release", map[string]any{
		"owner": "agent-substrate",
		"repo":  "substrate",
	})
	if err != nil {
		t.Fatal(err)
	}
	logBrief(t, "latest-release", latest)
	if data, ok := latest["data"].(map[string]any); ok {
		t.Logf("latest tag_name=%v name=%v draft=%v prerelease=%v", data["tag_name"], data["name"], data["draft"], data["prerelease"])
	}
	logLines(t, "release-doc", file, "atecontroller", "ghcr.io", "linux/")
	front, err := r.Call(ctx, "k8s_pods_get", map[string]any{"namespace": "shop", "name": "shop-frontend-0"})
	if err != nil {
		t.Fatal(err)
	}
	logLines(t, "shop-frontend", front, "image:", "image ")
	all, err := r.Call(ctx, "k8s_pods_list", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	logLines(t, "all-pods", all, "atecontroller", "substrate")
	t.Logf("all-pods class=%v atecontroller=%v", all["class"], strings.Contains(strings.ToLower(flat(all)), "atecontroller"))
	found, err := r.Call(ctx, "github_search_code", map[string]any{
		"query": "repo:agent-substrate/substrate atecontroller filename:images.go",
	})
	if err != nil {
		t.Fatal(err)
	}
	logLines(t, "images-search", found, "atecontroller", "path")
	images, err := r.Call(ctx, "github_get_file_contents", map[string]any{
		"owner": "agent-substrate",
		"repo":  "substrate",
		"path":  "cmd/ate-setup/internal/images/images.go",
	})
	if err != nil {
		t.Fatal(err)
	}
	logLines(t, "images-go", images, "atecontroller", "ghcr.io", "func ")
}

func logLines(t *testing.T, label string, out map[string]any, needles ...string) {
	t.Helper()
	text := flat(out)
	if strings.Contains(strings.ToLower(text), "bearer ") || strings.Contains(text, "ghp_") {
		t.Fatalf("%s result contains a credential", label)
	}
	var hits []string
	for _, line := range strings.Split(text, "\n") {
		lower := strings.ToLower(line)
		for _, needle := range needles {
			if strings.Contains(lower, strings.ToLower(needle)) {
				hits = append(hits, strings.TrimSpace(line))
				break
			}
		}
	}
	if len(hits) == 0 {
		t.Logf("%s no lines for %s (class=%v bytes=%d)", label, strings.Join(needles, ","), out["class"], len(text))
		return
	}
	if len(hits) > 12 {
		hits = hits[:12]
	}
	t.Logf("%s %s", label, strings.Join(hits, " | "))
}

func flat(out map[string]any) string {
	raw, err := json.Marshal(out)
	if err != nil {
		return ""
	}
	return string(raw)
}

func logBrief(t *testing.T, label string, out map[string]any) {
	t.Helper()
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("%s marshal: %v", label, err)
	}
	text := string(raw)
	if strings.Contains(strings.ToLower(text), "bearer ") || strings.Contains(text, "ghp_") || strings.Contains(text, "github_pat_") {
		t.Fatalf("%s result contains a credential", label)
	}
	if len(text) > 1500 {
		text = text[:1500] + "..."
	}
	t.Logf("%s %s", label, text)
}
