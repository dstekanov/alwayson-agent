package reflection

import (
	"errors"
	"fmt"
)

// errBudget means the next model call would pass a per-pass limit.
var errBudget = errors.New("reflection budget exhausted")

// Prices are the estimate used for the per-pass cost gate.
const (
	InputUSDPerMillion  = inputUSDPer1M
	OutputUSDPerMillion = outputUSDPer1M
)

type budget struct {
	maxRequests int
	maxInput    int
	maxOutput   int
	maxCost     float64
	reserveOut  int
	requests    int
	input       int
	output      int
}

func newBudget(maxRequests, maxInput, maxOutput int, maxCost float64) budget {
	if maxRequests <= 0 {
		maxRequests = maxRequestsDefault
	}
	if maxInput <= 0 {
		maxInput = maxInputTokensDefault
	}
	if maxOutput <= 0 {
		maxOutput = maxOutputDefault
	}
	if maxCost <= 0 {
		maxCost = maxCostUSDDefault
	}
	return budget{
		maxRequests: maxRequests,
		maxInput:    maxInput,
		maxOutput:   maxOutput,
		maxCost:     maxCost,
		reserveOut:  outputReserveDefault,
	}
}

// EstimateTokens covers one side of a model call. Two bytes count as one
// token. The estimate is used before a call and whenever the provider omits
// usage. It includes the bytes the caller passes in, which for a request are
// the system text, every turn, and every tool result already in the conversation.
func EstimateTokens(nBytes int) int {
	if nBytes <= 0 {
		return 0
	}
	return (nBytes + 1) / 2
}

// EstimateCost uses the published Standard rate: $0.75 / 1M input and
// $3.75 / 1M output, thinking included. It does not stop a pass.
func EstimateCost(inputTokens, outputTokens int) float64 {
	if inputTokens < 0 {
		inputTokens = 0
	}
	if outputTokens < 0 {
		outputTokens = 0
	}
	return (float64(inputTokens)*InputUSDPerMillion + float64(outputTokens)*OutputUSDPerMillion) / 1_000_000
}

func (b budget) cost() float64 {
	return EstimateCost(b.input, b.output)
}

func (b budget) exceeded() bool {
	return b.requests > b.maxRequests || b.input > b.maxInput || b.output > b.maxOutput
}

// room reports whether one more request with the estimated prompt and a
// reserved output still fits. estIn must already include the conversation
// and tool results that would be sent.
func (b budget) room(estIn, estOut int) error {
	if b.requests+1 > b.maxRequests {
		return fmt.Errorf("%w: requests %d", errBudget, b.maxRequests)
	}
	if b.input+estIn > b.maxInput {
		return fmt.Errorf("%w: input tokens %d", errBudget, b.maxInput)
	}
	if estOut < 0 {
		estOut = 0
	}
	if b.output+estOut > b.maxOutput {
		return fmt.Errorf("%w: output tokens %d", errBudget, b.maxOutput)
	}
	return nil
}

func (b budget) outputLeft() int {
	left := b.maxOutput - b.output
	if left < 1 {
		return 1
	}
	return left
}

func (b *budget) outputReserve() int {
	left := b.maxOutput - b.output
	if left < 0 {
		return 0
	}
	if left < b.reserveOut {
		return left
	}
	return b.reserveOut
}

func (b *budget) commit(requests, inputTokens, outputTokens int) {
	if requests > 0 {
		b.requests += requests
	}
	if inputTokens > 0 {
		b.input += inputTokens
	}
	if outputTokens > 0 {
		b.output += outputTokens
	}
}
