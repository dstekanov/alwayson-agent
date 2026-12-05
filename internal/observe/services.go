package observe

import (
	"sync"
	"time"
)

const MaxServices = 256

// ServiceRecord is one verified catalog node resolved by this process.
// BlastKnown is false when the node did not carry a usable radius.
// Blast is then zero and is not a measured value.
type ServiceRecord struct {
	Cluster    string
	Name       string
	QN         string
	Team       string
	Tier       int
	TierKnown  bool
	Blast      float64
	BlastKnown bool
	Downstream []string
	Upstream   []string
	Resolved   time.Time
}

// ServiceCache stores verified lookups. A miss is not inserted.
type ServiceCache struct {
	mu    sync.Mutex
	max   int
	live  map[string]ServiceRecord
	order []string
}

// NewServiceCache returns an empty cache. A non-positive limit uses MaxServices.
func NewServiceCache(max int) *ServiceCache {
	if max <= 0 {
		max = MaxServices
	}
	return &ServiceCache{max: max, live: map[string]ServiceRecord{}}
}

// Put records a verified node. A record with an empty name is ignored.
func (c *ServiceCache) Put(rec ServiceRecord) {
	if c == nil || rec.Name == "" {
		return
	}
	if !rec.BlastKnown {
		rec.Blast = 0
	}
	rec.Downstream = append([]string(nil), rec.Downstream...)
	rec.Upstream = append([]string(nil), rec.Upstream...)
	key := rec.Cluster + "\x00" + rec.Name
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.live[key]; !ok {
		c.order = append(c.order, key)
	}
	c.live[key] = rec
	for len(c.order) > c.max && len(c.order) > 0 {
		drop := c.order[0]
		c.order = c.order[1:]
		delete(c.live, drop)
	}
}

// List returns copies. Order is oldest insertion first.
func (c *ServiceCache) List() []ServiceRecord {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]ServiceRecord, 0, len(c.order))
	for _, key := range c.order {
		rec, ok := c.live[key]
		if !ok {
			continue
		}
		rec.Downstream = append([]string(nil), rec.Downstream...)
		rec.Upstream = append([]string(nil), rec.Upstream...)
		out = append(out, rec)
	}
	return out
}
