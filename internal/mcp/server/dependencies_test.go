package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/dstekanov/alwayson-learn/internal/catalog"
	"github.com/dstekanov/alwayson-learn/internal/issue"
	"github.com/dstekanov/alwayson-learn/internal/observe"
	"github.com/dstekanov/alwayson-learn/internal/version"
)

func TestGetServicesAndDependenciesOnKnownGraph(t *testing.T) {
	store := catalog.NewStore()
	nodes, err := catalog.LoadFile("../../../testdata/xray/catalog.json", "catalog")
	if err != nil {
		t.Fatal(err)
	}
	store.Replace(catalog.Snapshot{Source: "file", Map: "catalog", LoadedAt: time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC), Nodes: nodes})
	issues := issue.NewStore()
	s := New("127.0.0.1:0", version.Current(), zerolog.Nop(), Sources{Catalog: store, Issues: issues})
	ctx := context.Background()

	_, listed, err := s.getServices(ctx, nil, serviceArgs{})
	if err != nil || listed.Total != 3 || listed.Source != "file" {
		t.Fatalf("list = %+v err=%v", listed, err)
	}
	var web map[string]any
	for _, item := range listed.Services {
		if item["name"] == "web-0" {
			web = item
		}
	}
	if web == nil || !sameStrings(web["downstream"], []string{"payments"}) || web["downstream_count"] != float64(1) || web["dependents"] != float64(0) {
		t.Fatalf("web-0 = %+v", web)
	}
	_, pay, err := s.getServices(ctx, nil, serviceArgs{Name: "payments"})
	if err != nil || pay.Total != 1 || pay.Services[0]["dependents"] != float64(1) {
		t.Fatalf("payments = %+v err=%v", pay, err)
	}
	_, missing, err := s.getServices(ctx, nil, serviceArgs{Name: "absent"})
	if err != nil || missing.Note != "no matching service" || missing.Total != 0 {
		t.Fatalf("missing = %+v err=%v", missing, err)
	}

	_, deps, err := s.getDependencies(ctx, nil, depArgs{Name: "web-0", Direction: "down", Depth: 1})
	if err != nil || deps.Service != "web-0" || len(deps.Downstream) != 1 || deps.Downstream[0].Name != "payments" || deps.Source != "file" {
		t.Fatalf("deps = %+v err=%v", deps, err)
	}
	body, err := s.Call(ctx, "get_dependencies", map[string]any{"name": "web-0", "direction": "down", "depth": 1})
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := body["downstream"].([]any)
	if len(rows) != 1 {
		t.Fatalf("call = %+v", body)
	}
	if _, err := s.Call(ctx, "remember", map[string]any{}); err == nil {
		t.Fatal("write tool was accepted")
	}
	usageBody, err := s.Call(ctx, "get_usage", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if usageBody["source"] != "unavailable" {
		t.Fatalf("usage = %+v", usageBody)
	}
}

func TestAmbiguousNameIsRejected(t *testing.T) {
	store := catalog.NewStore()
	store.Replace(catalog.Snapshot{Source: "file", Map: "catalog", Nodes: []catalog.Node{
		{Identity: catalog.QN("catalog", "twin-a"), Name: "twin", QN: catalog.QN("catalog", "twin-a")},
		{Identity: catalog.QN("catalog", "twin-b"), Name: "twin", QN: catalog.QN("catalog", "twin-b")},
	}})
	s := New("127.0.0.1:0", version.Current(), zerolog.Nop(), Sources{Catalog: store})
	_, out, err := s.getServices(context.Background(), nil, serviceArgs{Name: "twin"})
	if err != nil || out.Note != "ambiguous service name" || len(out.Matches) != 2 || out.Total != 0 {
		t.Fatalf("services = %+v err=%v", out, err)
	}
	_, walk, err := s.getDependencies(context.Background(), nil, depArgs{Name: "twin", Direction: "both", Depth: 2})
	if err != nil || walk.Note != "ambiguous service name" || len(walk.Upstream)+len(walk.Downstream) != 0 {
		t.Fatalf("walk = %+v err=%v", walk, err)
	}
	_, one, err := s.getServices(context.Background(), nil, serviceArgs{QN: catalog.QN("catalog", "twin-a")})
	if err != nil || one.Total != 1 || one.Services[0]["name"] != "twin" {
		t.Fatalf("qn = %+v err=%v", one, err)
	}
}

func TestProcessCacheStillFeedsServices(t *testing.T) {
	cache := observe.NewServiceCache(0)
	cache.Put(observe.ServiceRecord{Name: "web-0", Downstream: []string{"payments"}, Blast: 0.4, BlastKnown: true})
	cache.Put(observe.ServiceRecord{Name: "payments", Upstream: []string{"web-0"}})
	s := New("127.0.0.1:0", version.Current(), zerolog.Nop(), Sources{Services: cache})
	_, out, err := s.getServices(context.Background(), nil, serviceArgs{Name: "web-0"})
	if err != nil || out.Total != 1 || out.Source != "process" {
		t.Fatalf("cache service = %+v err=%v", out, err)
	}
	if !sameStrings(out.Services[0]["downstream"], []string{"payments"}) || out.Services[0]["downstream_count"] != float64(1) {
		t.Fatalf("edges = %+v", out.Services[0])
	}
}

func TestCrossSiteFetchIsRejected(t *testing.T) {
	s := New("127.0.0.1:0", version.Current(), zerolog.Nop(), Sources{})
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:9/", nil)
	req.Host = "127.0.0.1:9"
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d", rec.Code)
	}
}

func sameStrings(got any, want []string) bool {
	raw, ok := got.([]any)
	if !ok || len(raw) != len(want) {
		return false
	}
	for i := range want {
		if raw[i] != want[i] {
			return false
		}
	}
	return true
}
