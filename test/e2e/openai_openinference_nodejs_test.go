package e2e

import (
	"testing"
)

func TestOpenAIOpenInferenceJS(t *testing.T) {
	// CLI app: make run starts the OTel Collector (Docker) then runs app.js once.
	startCLIApp(t, "openai/openinference-js")

	auditSpanWithMetrics(t, "openai", "openinference-js", OpenAIProfile,
		`fetch spans, from: now()-10m
| filter service.name == "openai/openinference-js"
| filter isNotNull(gen_ai.request.model)
| sort timestamp desc
| filter isNull(span.status_code) or span.status_code != "error"
| limit 1`,
		"openai/openinference-js", genAIClientMetrics)
}
