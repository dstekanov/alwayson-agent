package issue

// Measured is a number the provider actually returned.
// OK is false when the field was absent. Value is then zero and must not be
// read as a reported score.
type Measured struct {
	Value float64
	OK    bool
}

// Decision is the one settled model check for an issue, or a fallback that
// left the starting rank in place. Generation is the observation revision of
// the snapshot that was scored. The issue may have a later revision.
type Decision struct {
	State       string
	Generation  uint64
	Verdict     Severity
	Confidence  Measured
	Probability Measured
	Model       string
	Fallback    string
	Reason      string
}

// DecisionUpdate is a proposed write. Severity is the rank to store when
// State is applied. StartingSeverity is not part of the update.
type DecisionUpdate struct {
	State       string
	Verdict     Severity
	Severity    Severity
	Confidence  Measured
	Probability Measured
	Model       string
	Fallback    string
	Reason      string
}
