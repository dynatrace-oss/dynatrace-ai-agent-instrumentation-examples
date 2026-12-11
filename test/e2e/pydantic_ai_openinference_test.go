package e2e

import (
	"testing"
)

func TestPydanticAIOpenInference(t *testing.T) {
	// CLI app: make run starts the collector, then runs one agent turn (chat, tool call, chat).
	startCLIApp(t, "pydantic-ai/openinference")

	// Final chat span of the turn: it carries the tool result in gen_ai.input.messages.
	auditSpanWithMetrics(t, "pydantic-ai", "openinference", GenericProfile,
		`fetch spans, from: now()-10m
| filter service.name == "pydantic-ai/openinference"
| filter gen_ai.operation.name == "chat"
| filter isNotNull(gen_ai.response.model)
| filter isNull(span.status_code) or span.status_code != "error"
| sort timestamp desc
| limit 1`,
		"pydantic-ai/openinference", genAIClientMetrics)

	t.Run("tool-span", func(t *testing.T) {
		assertSpanWithAttrs(t,
			`fetch spans, from: now()-10m
| filter service.name == "pydantic-ai/openinference"
| filter gen_ai.operation.name == "execute_tool"
| sort timestamp desc
| limit 1`,
			[]string{"gen_ai.tool.name", "gen_ai.tool.call.id", "gen_ai.agent.name"}, nil)
	})
}
