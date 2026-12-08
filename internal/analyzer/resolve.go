package analyzer

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/dstekanov/alwayson-learn/internal/controller"
	"github.com/dstekanov/alwayson-learn/internal/xray"
)

// ObjectInfo is authoritative metadata for one Kubernetes object.
// A read error is not a name. NotFound means the object is gone.
type ObjectInfo struct {
	Kind            string
	Namespace       string
	Name            string
	ResourceVersion string
	Labels          map[string]string
	Owners          []Owner
	NotFound        bool
}

// Owner is one controller reference.
type Owner struct {
	Kind       string
	Name       string
	Controller bool
}

// ObjectReader reads one object. It does not write.
type ObjectReader interface {
	Read(ctx context.Context, kind, namespace, name string) (ObjectInfo, error)
}

// Candidate is one catalog name to try. Source says where it came from.
type Candidate struct {
	Name   string
	Source string
}

// Identity is the set of catalog names for one event.
// Exact is always first when the involved name is non-empty.
// Owner and label names are added only from metadata, never from hash stripping.
type Identity struct {
	Candidates []Candidate
	ReadError  string
	NotFound   bool
}

// Resolver collects catalog candidates. A nil reader returns the exact name only.
type Resolver struct {
	Reader ObjectReader
	Now    func() time.Time
	TTL    time.Duration

	mu    sync.Mutex
	cache map[string]cachedObject
}

type cachedObject struct {
	info ObjectInfo
	at   time.Time
}

// Candidates returns catalog names for the involved object.
func (r *Resolver) Candidates(ctx context.Context, s controller.Summary) Identity {
	name := strings.TrimSpace(s.InvolvedName)
	out := Identity{}
	if name != "" {
		out.Candidates = append(out.Candidates, Candidate{Name: name, Source: "exact"})
	}
	if r == nil || r.Reader == nil || name == "" || strings.TrimSpace(s.InvolvedKind) == "" {
		return out
	}
	seen := map[string]bool{name: true}
	add := func(value, source string) {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			return
		}
		seen[value] = true
		out.Candidates = append(out.Candidates, Candidate{Name: value, Source: source})
	}
	info, err := r.read(ctx, s.InvolvedKind, s.InvolvedNamespace, name)
	if err != nil {
		out.ReadError = "metadata read failed"
		return out
	}
	if info.NotFound {
		out.NotFound = true
		return out
	}
	if label := strings.TrimSpace(info.Labels["app.kubernetes.io/name"]); label != "" {
		add(label, "label")
	}
	r.walkOwners(ctx, info, 0, add, &out)
	return out
}

func (r *Resolver) walkOwners(ctx context.Context, info ObjectInfo, depth int, add func(string, string), out *Identity) {
	if depth >= 4 {
		return
	}
	for _, owner := range info.Owners {
		if !owner.Controller && len(info.Owners) > 1 {
			continue
		}
		switch owner.Kind {
		case "Deployment", "StatefulSet", "DaemonSet", "Job", "CronJob", "Service":
			add(owner.Name, "owner:"+owner.Kind)
		}
		if owner.Kind == "" || owner.Name == "" {
			continue
		}
		next, err := r.read(ctx, owner.Kind, info.Namespace, owner.Name)
		if err != nil {
			out.ReadError = "metadata read failed"
			return
		}
		if next.NotFound {
			continue
		}
		if label := strings.TrimSpace(next.Labels["app.kubernetes.io/name"]); label != "" {
			add(label, "label")
		}
		r.walkOwners(ctx, next, depth+1, add, out)
	}
}

func (r *Resolver) read(ctx context.Context, kind, namespace, name string) (ObjectInfo, error) {
	key := strings.ToLower(kind) + "/" + namespace + "/" + name
	now := time.Now()
	if r.Now != nil {
		now = r.Now()
	}
	ttl := r.TTL
	if ttl <= 0 {
		ttl = 15 * time.Second
	}
	r.mu.Lock()
	if r.cache != nil {
		if hit, ok := r.cache[key]; ok && now.Sub(hit.at) < ttl {
			r.mu.Unlock()
			return hit.info, nil
		}
	}
	r.mu.Unlock()
	info, err := r.Reader.Read(ctx, kind, namespace, name)
	if err != nil {
		return ObjectInfo{}, err
	}
	r.mu.Lock()
	if r.cache == nil {
		r.cache = map[string]cachedObject{}
	}
	if info.NotFound {
		delete(r.cache, key)
	} else {
		r.cache[key] = cachedObject{info: info, at: now}
	}
	r.mu.Unlock()
	return info, nil
}

// pickService chooses one catalog hit.
// An exact involved-name hit wins. That keeps a StatefulSet pod whose catalog
// id is the pod name from becoming ambiguous when the owner name is also a service.
// Without an exact hit, two different services are ambiguous and none is chosen.
func pickService(hits []serviceHit) (*xray.Service, string) {
	if len(hits) == 0 {
		return nil, "unknown"
	}
	for _, hit := range hits {
		if hit.Source == "exact" {
			return hit.Service, "exact"
		}
	}
	first := hits[0].Service
	for _, hit := range hits[1:] {
		if hit.Service.QN != first.QN {
			return nil, "ambiguous"
		}
	}
	return first, hits[0].Source
}

type serviceHit struct {
	Service *xray.Service
	Source  string
}

func (a *Analyzer) resolveService(ctx context.Context, s controller.Summary) (*xray.Service, string, error) {
	if a == nil || a.client == nil {
		return nil, "unknown", nil
	}
	id := Identity{Candidates: []Candidate{{Name: strings.TrimSpace(s.InvolvedName), Source: "exact"}}}
	if a.resolver != nil {
		id = a.resolver.Candidates(ctx, s)
	}
	var hits []serviceHit
	for _, candidate := range id.Candidates {
		if candidate.Name == "" {
			continue
		}
		svc, err := a.client.Lookup(ctx, candidate.Name)
		if err != nil {
			return nil, "lookup_failed", err
		}
		if !namespaceOK(svc, s.InvolvedNamespace) {
			continue
		}
		hits = append(hits, serviceHit{Service: svc, Source: candidate.Source})
	}
	svc, how := pickService(hits)
	if svc == nil && id.ReadError != "" && how == "unknown" {
		return nil, "read_error", nil
	}
	return svc, how, nil
}

func namespaceOK(svc *xray.Service, namespace string) bool {
	if svc == nil {
		return false
	}
	if strings.TrimSpace(svc.Namespace) == "" || strings.TrimSpace(namespace) == "" {
		return true
	}
	return svc.Namespace == namespace
}
