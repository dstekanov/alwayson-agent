package issue

import (
	"errors"
	"math"
	"testing"
)

func TestFromBlastBoundaries(t *testing.T) {
	const warn, crit = 0.2, 0.5
	cases := []struct {
		blast float64
		want  Severity
	}{
		{0.199, Info},
		{0.2, Warning},
		{0.499, Warning},
		{0.5, Critical},
		{1, Critical},
	}
	for _, tc := range cases {
		if got := FromBlast(tc.blast, warn, crit); got != tc.want {
			t.Errorf("FromBlast(%v) = %s, want %s", tc.blast, got, tc.want)
		}
	}
}

func TestClampIsOneStep(t *testing.T) {
	cases := []struct {
		start, verdict, want Severity
	}{
		{Info, Info, Info},
		{Info, Warning, Warning},
		{Info, Critical, Warning},
		{Warning, Info, Info},
		{Warning, Warning, Warning},
		{Warning, Critical, Critical},
		{Critical, Critical, Critical},
		{Critical, Warning, Warning},
		{Critical, Info, Warning},
		{Warning, "fatal", Warning},
	}
	for _, tc := range cases {
		if got := Clamp(tc.start, tc.verdict); got != tc.want {
			t.Errorf("Clamp(%s, %s) = %s, want %s", tc.start, tc.verdict, got, tc.want)
		}
	}
}

func TestResolveKeepsStartWhenTheHookIsAbsentOrFails(t *testing.T) {
	if got := Resolve(Warning, nil); got != Warning {
		t.Fatalf("nil hook = %s", got)
	}
	got := Resolve(Info, func(Severity) (Severity, error) {
		return Critical, errors.New("model down")
	})
	if got != Info {
		t.Fatalf("failed hook = %s", got)
	}
	got = Resolve(Info, func(Severity) (Severity, error) {
		return Critical, nil
	})
	if got != Warning {
		t.Fatalf("clamped verdict = %s", got)
	}
}

func TestKnownBlastRejectsMalformedValues(t *testing.T) {
	for _, blast := range []float64{math.NaN(), math.Inf(1), -0.1, 1.5} {
		if KnownBlast(blast, true) {
			t.Fatalf("blast %v was accepted", blast)
		}
	}
	if KnownBlast(0, false) || !KnownBlast(0.2, true) {
		t.Fatal("known flag was ignored")
	}
}
