package controller

import (
	"github.com/rs/zerolog"
	eventsv1 "k8s.io/api/events/v1"
	"k8s.io/client-go/tools/cache"
)

// Summary is the flat view of an events.k8s.io/v1 Event used for logging.
// Count prefers Event.Series.Count and falls back to DeprecatedCount when
// the event has no series.
type Summary struct {
	Op                  string
	Type                string
	Reason              string
	Message             string
	EventNamespace      string
	EventName           string
	InvolvedKind        string
	InvolvedNamespace   string
	InvolvedName        string
	ReportingController string
	Count               int32
	// EventUID is the Kubernetes Event UID. It is the evidence identity
	// written to x-ray. An empty UID is not remembered.
	EventUID string
	// ResourceVersion is the opaque Event token from the API.
	// It is not ordered and it is not a count.
	ResourceVersion string
	// Delivery is DeliveryEvent or DeliverySummary.
	Delivery string
	// Suppressed is the number of informer callbacks the dedup ledger hid.
	// It is zero for a logged event. It is not Series.Count.
	Suppressed int
}

const (
	// DeliveryEvent is a warning the controller logged.
	DeliveryEvent = "event"
	// DeliverySummary is a dedup flush. Its Count is still the series count
	// of the last event. Suppressed carries the hidden callback count.
	DeliverySummary = "summary"
)

// Summarize reads Regarding, Note, and Series.Count from ev.
func Summarize(op string, ev *eventsv1.Event) Summary {
	s := Summary{
		Op:                  op,
		Type:                ev.Type,
		Reason:              ev.Reason,
		Message:             ev.Note,
		EventNamespace:      ev.Namespace,
		EventName:           ev.Name,
		InvolvedKind:        ev.Regarding.Kind,
		InvolvedNamespace:   ev.Regarding.Namespace,
		InvolvedName:        ev.Regarding.Name,
		ReportingController: ev.ReportingController,
		Count:               ev.DeprecatedCount,
		EventUID:            string(ev.UID),
		ResourceVersion:     ev.ResourceVersion,
		Delivery:            DeliveryEvent,
	}
	if ev.Series != nil {
		s.Count = ev.Series.Count
	}
	return s
}

func eventFromObj(obj interface{}) (*eventsv1.Event, bool) {
	if ev, ok := obj.(*eventsv1.Event); ok {
		return ev, true
	}
	tombstone, ok := obj.(cache.DeletedFinalStateUnknown)
	if !ok {
		return nil, false
	}
	ev, ok := tombstone.Obj.(*eventsv1.Event)
	return ev, ok
}

// levelFor maps a Kubernetes Event onto a zerolog level.
// Warning is warn. A Normal add is info. A Normal update or delete is debug.
func levelFor(s Summary) zerolog.Level {
	if s.Type == "Warning" {
		return zerolog.WarnLevel
	}
	if s.Op == "add" {
		return zerolog.InfoLevel
	}
	return zerolog.DebugLevel
}

// shouldLog reports whether this event is written. skipInfo drops only
// Normal adds (info). Warnings and Normal update/delete are kept; the
// logger level still applies to those.
func shouldLog(s Summary, skipInfo bool) bool {
	return !(skipInfo && levelFor(s) == zerolog.InfoLevel)
}
