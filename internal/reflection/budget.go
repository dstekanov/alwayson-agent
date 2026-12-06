package reflection

// Prices are the published Standard rate recorded on a pass.
// They do not stop the pass.
const (
	InputUSDPerMillion  = inputUSDPer1M
	OutputUSDPerMillion = outputUSDPer1M
)

// EstimateCost uses $0.75 / 1M input and $3.75 / 1M output, thinking included.
func EstimateCost(inputTokens, outputTokens int) float64 {
	if inputTokens < 0 {
		inputTokens = 0
	}
	if outputTokens < 0 {
		outputTokens = 0
	}
	return (float64(inputTokens)*InputUSDPerMillion + float64(outputTokens)*OutputUSDPerMillion) / 1_000_000
}
