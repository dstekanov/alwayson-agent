package usage

import (
	"fmt"
	"strconv"
	"strings"
)

// PriceTable is the version of the rates in this package.
// gemini-decision-1 input is the paid price recorded for Prompt 06B ($0.10 / 1M).
// gemini-3.8-flash is the Developer API Standard rate recorded for Prompt 07B,
// through 31 December 2026: $0.75 / 1M input and $3.75 / 1M output, thinking included.
// Other models are unknown. A missing rate is not filled with a guessed price.
const PriceTable = "learn-2026-12-06"

// Limit is one model's local cap. Zero on a field means that field is unlimited.
// These are process settings. They are not the provider's quota.
type Limit struct {
	RPM        int
	TPM        int64
	RPD        int
	VoiceMin   float64
	CostPerDay float64
}

// Price is the published estimate for one model. Unknown fields stay unused.
type Price struct {
	InputPer1M       float64
	OutputPer1M      float64
	InputKnown       bool
	OutputKnown      bool
	ThinkingIncluded bool
	Through          string
}

// ParseLimits reads repeatable --model-limit values.
// The form is name=rpm:10,tpm:200000,rpd:500,vpd:30,cpd:2.
// The name "default" or "*" replaces the baseline for models without their own entry.
// A later flag for the same name overlays the fields it sets.
// The baseline starts unlimited. 0 on a field means unlimited.
func ParseLimits(specs []string) (defaults Limit, perModel map[string]Limit, err error) {
	perModel = map[string]Limit{}
	for _, spec := range specs {
		name, fields, err := splitSpec(spec)
		if err != nil {
			return Limit{}, nil, fmt.Errorf("--model-limit: %w", err)
		}
		cur := defaults
		if name != "default" && name != "*" {
			if existing, ok := perModel[name]; ok {
				cur = existing
			}
		}
		for k, v := range fields {
			if err := applyField(&cur, k, v); err != nil {
				return Limit{}, nil, fmt.Errorf("--model-limit %s: %w", name, err)
			}
		}
		if name == "default" || name == "*" {
			defaults = cur
		} else {
			perModel[normalizeModel(name)] = cur
		}
	}
	return defaults, perModel, nil
}

func applyField(lim *Limit, k, v string) error {
	switch k {
	case "rpm", "rpd":
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return fmt.Errorf("invalid %s=%s", k, v)
		}
		if k == "rpm" {
			lim.RPM = n
		} else {
			lim.RPD = n
		}
	case "tpm":
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			return fmt.Errorf("invalid tpm=%s", v)
		}
		lim.TPM = n
	case "vpd", "voice", "voice_min":
		n, err := strconv.ParseFloat(v, 64)
		if err != nil || n < 0 {
			return fmt.Errorf("invalid %s=%s", k, v)
		}
		lim.VoiceMin = n
	case "cpd", "cost":
		n, err := strconv.ParseFloat(v, 64)
		if err != nil || n < 0 {
			return fmt.Errorf("invalid %s=%s", k, v)
		}
		lim.CostPerDay = n
	default:
		return fmt.Errorf("unknown field %q (want rpm, tpm, rpd, vpd, cpd)", k)
	}
	return nil
}

func splitSpec(spec string) (string, map[string]string, error) {
	spec = strings.TrimSpace(spec)
	name, rest, ok := strings.Cut(spec, "=")
	name = strings.TrimSpace(name)
	if !ok || name == "" || strings.TrimSpace(rest) == "" {
		return "", nil, fmt.Errorf("want name=key:value,... got %q", spec)
	}
	fields := map[string]string{}
	for _, part := range strings.Split(rest, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, ":")
		k, v = strings.ToLower(strings.TrimSpace(k)), strings.TrimSpace(v)
		if !ok || k == "" || v == "" {
			return "", nil, fmt.Errorf("want key:value in %q", spec)
		}
		fields[k] = v
	}
	if len(fields) == 0 {
		return "", nil, fmt.Errorf("no fields in %q", spec)
	}
	return name, fields, nil
}

func resolveLimit(model string, defaults Limit, perModel map[string]Limit) Limit {
	model = normalizeModel(model)
	if perModel != nil {
		if lim, ok := perModel[model]; ok {
			return lim
		}
	}
	return defaults
}

func priceFor(model string) (Price, bool) {
	switch normalizeModel(model) {
	case "gemini-decision-1":
		return Price{InputPer1M: 0.10, InputKnown: true}, true
	case "gemini-3.8-flash":
		return Price{
			InputPer1M: 0.75, OutputPer1M: 3.75,
			InputKnown: true, OutputKnown: true, ThinkingIncluded: true,
			Through: "2026-12-31",
		}, true
	default:
		return Price{}, false
	}
}

func normalizeModel(name string) string {
	name = strings.TrimSpace(name)
	name = strings.TrimPrefix(name, "models/")
	return name
}
