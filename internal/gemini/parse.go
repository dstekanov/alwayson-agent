package gemini

import (
	"encoding/json"
	"math"
	"sort"
)

func parseChoice(raw []byte) (Choice, error) {
	var body struct {
		Answers map[string]json.RawMessage `json:"answers"`
		Usage   json.RawMessage            `json:"usage"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return Choice{}, ErrInvalidChoice
	}
	answer, ok := body.Answers["severity"]
	if !ok || len(answer) == 0 || string(answer) == "null" {
		return Choice{}, ErrInvalidChoice
	}
	var fields struct {
		Type          json.RawMessage `json:"type"`
		Choice        json.RawMessage `json:"choice"`
		Confidence    json.RawMessage `json:"confidence"`
		Probabilities json.RawMessage `json:"probabilities"`
	}
	if err := json.Unmarshal(answer, &fields); err != nil {
		return Choice{}, ErrInvalidChoice
	}
	kind, ok, err := presentString(fields.Type)
	if err != nil || !ok || kind != "choice" {
		return Choice{}, ErrInvalidChoice
	}
	selected, ok, err := presentString(fields.Choice)
	if err != nil || !ok || !closedChoice(selected) {
		return Choice{}, ErrInvalidChoice
	}
	probs, present, err := presentProbabilities(fields.Probabilities)
	if err != nil || !present {
		return Choice{}, ErrInvalidProbability
	}
	selectedP, ok := probs[selected]
	if !ok || !unitInterval(selectedP) {
		return Choice{}, ErrInvalidProbability
	}
	if winner(probs) != selected {
		return Choice{}, ErrInvalidChoice
	}
	var sum float64
	for _, value := range probs {
		sum += value
	}
	if !near(sum, 1, 1e-3) {
		return Choice{}, ErrInvalidProbability
	}
	confidence, confOK, err := presentNumber(fields.Confidence)
	if err != nil || !confOK {
		return Choice{}, ErrInvalidConfidence
	}
	if !unitInterval(confidence) {
		return Choice{}, ErrInvalidConfidence
	}
	// The Decisions API defines confidence as the probability of the top outcome.
	// The two JSON numbers are stored separately. A difference does not reject
	// the response: the docs do not say the server rejects or that a client must
	// discard a choice when the encoded values are not identical.
	out := Choice{
		Severity:    selected,
		Probability: floatPtr(selectedP),
		Confidence:  floatPtr(confidence),
	}
	inTok, outTok, total, uerr := presentUsage(body.Usage)
	if uerr != nil {
		return out, nil
	}
	out.InputTokens = inTok
	out.OutputTokens = outTok
	out.TotalTokens = total
	return out, nil
}

func closedChoice(value string) bool {
	return value == "info" || value == "warning" || value == "critical"
}

func presentProbabilities(raw json.RawMessage) (map[string]float64, bool, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, false, nil
	}
	var encoded map[string]json.RawMessage
	if err := json.Unmarshal(raw, &encoded); err != nil {
		return nil, false, err
	}
	if len(encoded) != 3 {
		return nil, false, ErrInvalidProbability
	}
	out := make(map[string]float64, 3)
	for _, key := range []string{"info", "warning", "critical"} {
		field, ok := encoded[key]
		if !ok {
			return nil, false, ErrInvalidProbability
		}
		value, present, err := presentNumber(field)
		if err != nil || !present || !unitInterval(value) {
			return nil, false, ErrInvalidProbability
		}
		out[key] = value
	}
	return out, true, nil
}

func presentUsage(raw json.RawMessage) (input, output, total *int, err error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil, nil, nil
	}
	var fields struct {
		Input  json.RawMessage `json:"total_input_tokens"`
		Output json.RawMessage `json:"total_output_tokens"`
		Total  json.RawMessage `json:"total_tokens"`
	}
	if err = json.Unmarshal(raw, &fields); err != nil {
		return nil, nil, nil, err
	}
	input, err = presentInt(fields.Input)
	if err != nil {
		return nil, nil, nil, err
	}
	output, err = presentInt(fields.Output)
	if err != nil {
		return nil, nil, nil, err
	}
	total, err = presentInt(fields.Total)
	if err != nil {
		return nil, nil, nil, err
	}
	return input, output, total, nil
}

func presentString(raw json.RawMessage) (string, bool, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", false, nil
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", false, err
	}
	if value == "" {
		return "", false, nil
	}
	return value, true, nil
}

func presentNumber(raw json.RawMessage) (float64, bool, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return 0, false, nil
	}
	var value float64
	if err := json.Unmarshal(raw, &value); err != nil {
		return 0, false, err
	}
	return value, true, nil
}

func presentInt(raw json.RawMessage) (*int, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var value int
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	if value < 0 {
		return nil, ErrInvalidProbability
	}
	return &value, nil
}

func unitInterval(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0 && value <= 1
}

func near(got, want, tol float64) bool {
	delta := got - want
	if delta < 0 {
		delta = -delta
	}
	return delta <= tol
}

func winner(probs map[string]float64) string {
	keys := make([]string, 0, len(probs))
	for key := range probs {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	best := keys[0]
	for _, key := range keys[1:] {
		if probs[key] > probs[best] {
			best = key
		}
	}
	return best
}

func floatPtr(value float64) *float64 {
	return &value
}
