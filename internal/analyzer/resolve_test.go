package analyzer

import (
	"context"
	"testing"
	"time"

	"github.com/dstekanov/alwayson-learn/internal/controller"
	"github.com/dstekanov/alwayson-learn/internal/rules"
	"github.com/dstekanov/alwayson-learn/internal/xray"
)

type mapReader struct {
	objects map[string]ObjectInfo
	err     error
}

func (m mapReader) Read(_ context.Context, kind, namespace, name string) (ObjectInfo, error) {
	if m.err != nil {
		return ObjectInfo{}, m.err
	}
	info, ok := m.objects[kind+"/"+namespace+"/"+name]
	if !ok {
		return ObjectInfo{NotFound: true}, nil
	}
	return info, nil
}

func TestResolverUsesOwnerChainAndKeepsExactCatalogIdentity(t *testing.T) {
	pod := controller.Summary{InvolvedKind: "Pod", InvolvedNamespace: "shop", InvolvedName: "shop-7f8c9d6b5c-abcde"}
	reader := mapReader{objects: map[string]ObjectInfo{
		"Pod/shop/shop-7f8c9d6b5c-abcde":  {Kind: "Pod", Namespace: "shop", Name: pod.InvolvedName, ResourceVersion: "1", Owners: []Owner{{Kind: "ReplicaSet", Name: "shop-7f8c9d6b5c", Controller: true}}},
		"ReplicaSet/shop/shop-7f8c9d6b5c": {Kind: "ReplicaSet", Namespace: "shop", Name: "shop-7f8c9d6b5c", ResourceVersion: "1", Owners: []Owner{{Kind: "Deployment", Name: "shop", Controller: true}}, Labels: map[string]string{"app.kubernetes.io/name": "shop"}},
	}}
	resolver := &Resolver{Reader: reader, TTL: time.Hour}
	id := resolver.Candidates(context.Background(), pod)
	if !hasName(id, "shop") || hasName(id, "shop-7f8c9d6b5c") {
		t.Fatalf("candidates = %+v", id.Candidates)
	}
	hits := []serviceHit{{Service: &xray.Service{Name: "shop", QN: "catalog/shop", Namespace: "shop"}, Source: "owner:Deployment"}}
	svc, how := pickService(hits)
	if svc == nil || svc.Name != "shop" || how == "ambiguous" {
		t.Fatalf("pick = %+v %s", svc, how)
	}
	stateful := []serviceHit{
		{Service: &xray.Service{Name: "web-0", QN: "catalog/web-0"}, Source: "exact"},
		{Service: &xray.Service{Name: "web", QN: "catalog/web"}, Source: "owner:StatefulSet"},
	}
	svc, how = pickService(stateful)
	if svc == nil || svc.Name != "web-0" || how != "exact" {
		t.Fatalf("stateful pick = %+v %s", svc, how)
	}
	ambiguous := []serviceHit{
		{Service: &xray.Service{Name: "shop", QN: "catalog/shop", Namespace: "shop"}, Source: "label"},
		{Service: &xray.Service{Name: "shop-api", QN: "catalog/shop-api", Namespace: "shop"}, Source: "owner:Deployment"},
	}
	if svc, how = pickService(ambiguous); svc != nil || how != "ambiguous" {
		t.Fatalf("ambiguous = %+v %s", svc, how)
	}
	if namespaceOK(&xray.Service{Name: "web", Namespace: "shop"}, "other") {
		t.Fatal("namespace mismatch was accepted")
	}
}

func TestIngestResolvesADeploymentPodAndDoesNotStripHashes(t *testing.T) {
	caller := newFake()
	caller.services["shop"] = serviceNode("shop", "0.4")
	caller.services["payments"] = serviceNode("payments", "0.4")
	caller.services["web-0"] = serviceNode("web-0", "0.4")
	caller.services["web"] = serviceNode("web", "0.2")
	a, _ := testAnalyzer(t, caller, "proc-resolve", 0.2, 0.5, 0)
	a.ingest(context.Background(), warn("uid-hash", "payments-7f8c9d6b5c-zzzzz", "BackOff", "pull", "1", 1))
	if len(a.Store().List()) != 0 {
		t.Fatal("hash stripping selected payments")
	}
	a.resolver = &Resolver{Reader: mapReader{objects: map[string]ObjectInfo{
		"Pod/alwayson-learn/shop-7f8c9d6b5c-abcde":  {Kind: "Pod", Namespace: "alwayson-learn", Owners: []Owner{{Kind: "ReplicaSet", Name: "shop-7f8c9d6b5c", Controller: true}}},
		"ReplicaSet/alwayson-learn/shop-7f8c9d6b5c": {Kind: "ReplicaSet", Namespace: "alwayson-learn", Owners: []Owner{{Kind: "Deployment", Name: "shop", Controller: true}}, Labels: map[string]string{"app.kubernetes.io/name": "shop"}},
	}}}
	a.ingest(context.Background(), warn("uid-deploy", "shop-7f8c9d6b5c-abcde", "BackOff", "pull", "2", 1))
	got := a.Store().List()
	if len(got) != 1 || got[0].Key.Service != "shop" {
		t.Fatalf("deployment pod = %+v", got)
	}
	a.resolver = &Resolver{Reader: mapReader{objects: map[string]ObjectInfo{
		"Pod/alwayson-learn/web-0": {Kind: "Pod", Namespace: "alwayson-learn", Owners: []Owner{{Kind: "StatefulSet", Name: "web", Controller: true}}},
	}}}
	a.ingest(context.Background(), warn("uid-sts", "web-0", "BackOff", "pull", "3", 1))
	got = a.Store().List()
	if len(got) != 2 {
		t.Fatalf("issues = %+v", got)
	}
	for _, iss := range got {
		if iss.Key.InvolvedName == "web-0" && iss.Key.Service != "web-0" {
			t.Fatalf("stateful identity changed: %+v", iss.Key)
		}
	}
}

func TestWarningRuleKeepsTheFactAndSkipsTheIssue(t *testing.T) {
	caller := newFake()
	caller.services["shop"] = serviceNode("shop", "0.4")
	a, _ := testAnalyzer(t, caller, "proc-rule", 0.2, 0.5, 0)
	store := rules.New(5, time.Hour, nil)
	if _, err := store.Add(rules.Rule{
		Action: rules.ActionDowngrade, Workspace: a.workspace, Reason: "known image pull",
		Match: rules.Match{Service: "shop", EventReason: "BackOff", Message: "pulling image"},
	}, 30*time.Minute); err != nil {
		t.Fatal(err)
	}
	a.rules = store
	a.ingest(context.Background(), warn("uid-rule", "shop", "BackOff", "Back-off pulling image", "1", 1))
	if len(a.Store().List()) != 0 {
		t.Fatal("rule still opened an issue")
	}
	if caller.count(xrayToolRemember) == 0 {
		t.Fatal("observed fact was deleted")
	}
	a.rules = nil
	a.ingest(context.Background(), warn("uid-after", "shop", "BackOff", "Back-off pulling image", "2", 1))
	if len(a.Store().List()) != 1 {
		t.Fatal("ingest did not resume after the rule was removed")
	}
}

func TestResolverDoesNotStripHashesWhenMetadataIsMissing(t *testing.T) {
	resolver := &Resolver{Reader: mapReader{err: errRead}}
	id := resolver.Candidates(context.Background(), controller.Summary{InvolvedKind: "Pod", InvolvedNamespace: "shop", InvolvedName: "payments-abcde-fghij"})
	if id.ReadError == "" || len(id.Candidates) != 1 || id.Candidates[0].Name != "payments-abcde-fghij" {
		t.Fatalf("identity = %+v", id)
	}
}

func TestCacheInvalidatesWhenTheObjectChanges(t *testing.T) {
	reader := &swapReader{info: ObjectInfo{Kind: "Pod", Namespace: "shop", Name: "shop-0", ResourceVersion: "1", Labels: map[string]string{"app.kubernetes.io/name": "shop"}}}
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	resolver := &Resolver{Reader: reader, Now: func() time.Time { return now }, TTL: time.Hour}
	first := resolver.Candidates(context.Background(), controller.Summary{InvolvedKind: "Pod", InvolvedNamespace: "shop", InvolvedName: "shop-0"})
	if !hasCandidate(first, "shop", "label") {
		t.Fatalf("first = %+v", first.Candidates)
	}
	reader.info.Labels = map[string]string{"app.kubernetes.io/name": "other"}
	reader.info.ResourceVersion = "2"
	cached := resolver.Candidates(context.Background(), controller.Summary{InvolvedKind: "Pod", InvolvedNamespace: "shop", InvolvedName: "shop-0"})
	if !hasCandidate(cached, "shop", "label") {
		t.Fatal("cache ignored the fresh object too soon")
	}
	now = now.Add(time.Hour)
	next := resolver.Candidates(context.Background(), controller.Summary{InvolvedKind: "Pod", InvolvedNamespace: "shop", InvolvedName: "shop-0"})
	if hasCandidate(next, "shop", "label") || !hasCandidate(next, "other", "label") {
		t.Fatalf("after ttl = %+v", next.Candidates)
	}
}

type swapReader struct{ info ObjectInfo }

func (s *swapReader) Read(context.Context, string, string, string) (ObjectInfo, error) {
	return s.info, nil
}

func hasName(id Identity, name string) bool {
	for _, candidate := range id.Candidates {
		if candidate.Name == name {
			return true
		}
	}
	return false
}

func hasCandidate(id Identity, name, source string) bool {
	for _, candidate := range id.Candidates {
		if candidate.Name == name && candidate.Source == source {
			return true
		}
	}
	return false
}

var errRead = errString("forbidden")

type errString string

func (e errString) Error() string { return string(e) }
