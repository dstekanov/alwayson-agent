package issue

import (
	"math"
	"strings"
)

// Severity is the three-level rank used for an issue.
// Info is below the warning threshold and does not open an issue.
type Severity string

const (
	Info     Severity = "info"
	Warning  Severity = "warning"
	Critical Severity = "critical"
)

var severityRank = map[Severity]int{
	Info:     0,
	Warning:  1,
	Critical: 2,
}

// ParseSeverity accepts info, warning, or critical.
// The helper also accepts the short names warn and crit.
func ParseSeverity(s string) (Severity, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "info":
		return Info, true
	case "warning", "warn":
		return Warning, true
	case "critical", "crit":
		return Critical, true
	default:
		return "", false
	}
}

// FromBlast maps a known blast radius in [0, 1] onto a starting severity.
// critical is tested first. Both bounds are inclusive: 0.2 is warning and
// 0.5 is critical when those are the thresholds. The caller must not use
// this for an unknown or malformed blast.
func FromBlast(blast, warningThreshold, criticalThreshold float64) Severity {
	if blast >= criticalThreshold {
		return Critical
	}
	if blast >= warningThreshold {
		return Warning
	}
	return Info
}

// IsHigh reports warning or critical.
func IsHigh(s Severity) bool {
	return Rank(s) >= Rank(Warning)
}

// Rank orders a severity: info=0, warning=1, critical=2.
// An unknown value ranks as info.
func Rank(s Severity) int {
	r, ok := severityRank[s]
	if !ok {
		return 0
	}
	return r
}

// Clamp moves a verdict at most one rank from start.
// Info clamped toward critical is warning. An unknown verdict keeps start.
func Clamp(start, verdict Severity) Severity {
	sr, sok := severityRank[start]
	vr, vok := severityRank[verdict]
	if !sok {
		start = Info
		sr = 0
	}
	if !vok {
		return start
	}
	d := vr - sr
	if d > 1 {
		d = 1
	}
	if d < -1 {
		d = -1
	}
	return rankSeverity(sr + d)
}

// Resolve keeps start when the hook is absent or fails, and otherwise clamps.
// The decision worker calls Clamp directly so a late result can also be dropped.
func Resolve(start Severity, hook func(Severity) (Severity, error)) Severity {
	if hook == nil {
		return start
	}
	verdict, err := hook(start)
	if err != nil {
		return start
	}
	return Clamp(start, verdict)
}

// KnownBlast reports whether blast is a finite radius in [0, 1].
func KnownBlast(blast float64, known bool) bool {
	if !known || math.IsNaN(blast) || math.IsInf(blast, 0) || blast < 0 || blast > 1 {
		return false
	}
	return true
}

func rankSeverity(r int) Severity {
	switch r {
	case 1:
		return Warning
	case 2:
		return Critical
	default:
		return Info
	}
}
