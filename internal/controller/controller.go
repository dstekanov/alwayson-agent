// Package controller watches Kubernetes Events and logs them.
//
// The SharedInformerFactory is registered only for events.k8s.io/v1 Events.
// core/v1 Event and every other resource are not watched. Handlers decode
// one object, apply namespace and skip-info filtering, and either log it or
// hand it to the in-memory dedup ledger. They do not enqueue work or call
// any other service.
package controller

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"
)

// beforeDedupHook and beforeSweepHook let tests pause a callback or a sweep
// until shutdown has had a chance to run too early. Production leaves them nil.
var (
	beforeDedupHook atomic.Pointer[func(Summary)]
	beforeSweepHook atomic.Pointer[func()]
)

// Options configure the Event informer and which adds are logged.
type Options struct {
	// Namespace restricts the watch. Empty means all namespaces.
	Namespace string
	// Resync is the informer resync period. Zero disables periodic resync.
	Resync time.Duration
	// SkipInfo drops Normal adds. Warning events are logged. Normal
	// update and delete stay at debug.
	SkipInfo bool
	// Dedup collapses repeated Events over a fixed window. The zero value
	// leaves every callback logged.
	Dedup bool
	// DedupWindow is the fixed window, anchored at the first occurrence.
	// Zero uses 5 minutes.
	DedupWindow time.Duration
	// DedupMaxKeys bounds the ledger. Zero uses 10000.
	DedupMaxKeys int
	// Clock is the dedup clock. Nil uses the wall clock.
	Clock Clock
	// Warnings receives each logged Warning and each Warning dedup summary.
	// Callbacks suppressed inside the window, deletes, and Normal events are
	// not delivered. A summary's Count stays the series count. Suppressed
	// carries the hidden callback count. HandleWarning must return without
	// waiting on the network. The dedup ledger itself stays bounded by
	// DedupMaxKeys.
	Warnings WarningHandler
}

// WarningHandler is the non-blocking sink for a logged Warning.
// A nil handler leaves the controller as log and dedup only.
type WarningHandler interface {
	HandleWarning(Summary)
}

// Controller runs one shared informer for events.k8s.io/v1 Events.
type Controller struct {
	factory       informers.SharedInformerFactory
	informer      cache.SharedIndexInformer
	log           zerolog.Logger
	skipInfo      bool
	deduper       *deduper
	sweepInterval time.Duration
	sweepWG       sync.WaitGroup
	warnings      WarningHandler
}

// New builds a controller that watches only events.k8s.io/v1 Events.
// The factory is not asked for any other resource.
func New(client kubernetes.Interface, opts Options, log zerolog.Logger) (*Controller, error) {
	if client == nil {
		return nil, fmt.Errorf("kubernetes client is nil")
	}
	var factoryOpts []informers.SharedInformerOption
	if opts.Namespace != "" {
		factoryOpts = append(factoryOpts, informers.WithNamespace(opts.Namespace))
	}
	factory := informers.NewSharedInformerFactoryWithOptions(client, opts.Resync, factoryOpts...)
	informer := factory.Events().V1().Events().Informer()
	c := &Controller{
		factory:  factory,
		informer: informer,
		log:      log.With().Str("controller", "events").Logger(),
		skipInfo: opts.SkipInfo,
		warnings: opts.Warnings,
	}
	if opts.Dedup {
		c.deduper = newDeduper(opts.Clock, opts.DedupWindow, opts.DedupMaxKeys)
	}
	if _, err := c.informer.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc:    c.onAdd,
		UpdateFunc: c.onUpdate,
		DeleteFunc: c.onDelete,
	}); err != nil {
		return nil, fmt.Errorf("registering events.k8s.io/v1 handler: %w", err)
	}
	return c, nil
}

// Start starts the informer and blocks until the Event cache has synced
// or ctx is cancelled. When dedup is enabled, the sweep goroutine starts
// only after the cache has synced.
func (c *Controller) Start(ctx context.Context) error {
	c.factory.Start(ctx.Done())
	if ok := cache.WaitForCacheSync(ctx.Done(), c.informer.HasSynced); !ok {
		return fmt.Errorf("events.k8s.io/v1 informer cache did not sync")
	}
	c.log.Info().Msg("event cache synced, watching events.k8s.io/v1")
	if c.deduper != nil {
		c.sweepWG.Add(1)
		go func() {
			defer c.sweepWG.Done()
			c.sweepLoop(ctx)
		}()
	}
	return nil
}

// Run starts the informer, waits until ctx is cancelled, and shuts down.
// Informer callbacks and the sweep goroutine both return before the final
// dedup flush, and that flush seals the ledger.
func (c *Controller) Run(ctx context.Context) error {
	if err := c.Start(ctx); err != nil {
		c.finish()
		return err
	}
	<-ctx.Done()
	c.log.Info().Msg("shutdown requested")
	c.finish()
	return nil
}

// Shutdown waits for informer callbacks and the sweep goroutine, then
// flushes dedup summaries. Cancel the context first. Shutdown does not
// close that context itself.
func (c *Controller) Shutdown() {
	c.finish()
}

// finish stops delivery, waits until nothing else can touch the ledger,
// then flushes. factory.Shutdown waits for the informer's processor,
// which waits for the callback goroutine. The sweep wait is second so a
// tick that already started can emit its expiry summary and exit before
// the shutdown flush reads the same keys.
func (c *Controller) finish() {
	c.factory.Shutdown()
	c.sweepWG.Wait()
	if c.deduper == nil {
		return
	}
	c.emitAll(c.deduper.flush())
}

func (c *Controller) sweepLoop(ctx context.Context) {
	ticker := time.NewTicker(c.sweepEvery())
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if hook := beforeSweepHook.Load(); hook != nil {
				(*hook)()
			}
			// A tick that was already waiting may run its hook during
			// shutdown. Do not start another sweep after cancellation;
			// the final flush owns whatever is still in the ledger.
			select {
			case <-ctx.Done():
				return
			default:
			}
			c.emitAll(c.deduper.sweep())
		}
	}
}

func (c *Controller) sweepEvery() time.Duration {
	if c.sweepInterval > 0 {
		return c.sweepInterval
	}
	interval := c.deduper.window / 2
	if interval < time.Second {
		interval = time.Second
	}
	if interval > 30*time.Second {
		interval = 30 * time.Second
	}
	return interval
}

func (c *Controller) onAdd(obj interface{}) { c.deliver("add", obj) }

func (c *Controller) onUpdate(_, newObj interface{}) { c.deliver("update", newObj) }

func (c *Controller) onDelete(obj interface{}) { c.deliver("delete", obj) }

func (c *Controller) deliver(op string, obj interface{}) {
	ev, ok := eventFromObj(obj)
	if !ok {
		c.log.Debug().Str("op", op).Str("type", fmt.Sprintf("%T", obj)).Msg("ignoring unexpected object")
		return
	}
	s := Summarize(op, ev)
	if !shouldLog(s, c.skipInfo) {
		return
	}
	if c.deduper == nil {
		c.emit(logRecord{kind: recordEvent, summary: s})
		return
	}
	if hook := beforeDedupHook.Load(); hook != nil {
		(*hook)(s)
	}
	if s.Op == "delete" {
		c.emitAll(c.deduper.flushKey(s))
		c.emit(logRecord{kind: recordEvent, summary: s})
		return
	}
	c.emitAll(c.deduper.observe(s))
}

func (c *Controller) emitAll(recs []logRecord) {
	for _, rec := range recs {
		c.emit(rec)
	}
}

func (c *Controller) emit(rec logRecord) {
	s := rec.summary
	event := c.log.WithLevel(levelFor(s)).
		Str("op", s.Op).
		Str("type", s.Type).
		Str("reason", s.Reason).
		Str("reportingController", s.ReportingController).
		Str("event.namespace", s.EventNamespace).
		Str("event.name", s.EventName).
		Str("involved.kind", s.InvolvedKind).
		Str("involved.namespace", s.InvolvedNamespace).
		Str("involved.name", s.InvolvedName).
		Int32("count", s.Count).
		Str("note", s.Message)
	if s.EventUID != "" {
		event = event.Str("event.uid", s.EventUID)
	}
	if s.ResourceVersion != "" {
		event = event.Str("event.resourceVersion", s.ResourceVersion)
	}
	if rec.kind == recordSummary {
		event.
			Int("repeats", rec.repeats).
			Str("flush", rec.flush).
			Time("first_seen", rec.firstSeen).
			Time("last_seen", rec.lastSeen).
			Msg("event repeats")
		s.Delivery = DeliverySummary
		s.Suppressed = rec.repeats
		c.notify(s)
		return
	}
	note := s.Message
	if note == "" {
		note = "event"
	}
	event.Msg(note)
	// A repeat that dedup suppressed never reaches emit, so it is not observed twice.
	s.Delivery = DeliveryEvent
	s.Suppressed = 0
	c.notify(s)
}

func (c *Controller) notify(s Summary) {
	if c.warnings != nil && s.Type == "Warning" && s.Op != "delete" {
		c.warnings.HandleWarning(s)
	}
}
