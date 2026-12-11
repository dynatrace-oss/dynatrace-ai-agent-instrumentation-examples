# OpenInference (Pydantic AI) + Dynatrace AI Observability

Run a small Pydantic AI agent on Claude (AWS Bedrock), trace it with [`openinference-instrumentation-pydantic-ai`](https://pypi.org/project/openinference-instrumentation-pydantic-ai/), and see the trace in the Dynatrace **AI Observability** app.

The agent has one tool (`get_weather`). Each run produces one agent span, two chat spans, and one tool span.

**How this differs from [`pydantic-ai/opentelemetry`](../opentelemetry/):** that example exports Pydantic AI's built-in OpenTelemetry spans as they are. This example adds `OpenInferenceSpanProcessor`, which copies the same data into OpenInference attributes (`openinference.span.kind`, `llm.*`, `input.value`, `output.value`). Use this setup if you also send the same spans to Arize Phoenix, which reads OpenInference attributes.

---

## Table of contents

- [Prerequisites](#prerequisites)
- [Setup](#setup)
- [Run](#run)
- [Visualize in Dynatrace AI Observability](#visualize-in-dynatrace-ai-observability)
- [How the spans are built](#how-the-spans-are-built)
- [Metrics](#metrics)
- [Known gaps and limitations](#known-gaps-and-limitations)
- [Troubleshooting](#troubleshooting)

---

## Prerequisites

- A Dynatrace tenant (start a free trial at https://dt-url.net/trial)
- Docker installed and running
- Python 3.11+
- [uv](https://docs.astral.sh/uv/getting-started/installation/)
- AWS credentials with Anthropic model access enabled in Bedrock

---

## Setup

### 1. Create a Dynatrace access token

1. In Dynatrace, press `Ctrl+K` and search for **Access tokens**.
2. Create a token with the `openTelemetryTrace.ingest` and `metrics.ingest` scopes.
3. Copy the token value.

### 2. Set environment variables

Create a `.env` file in this directory. The Makefile reads it automatically.

```bash
# .env
DT_ENDPOINT=https://abc12345.live.dynatrace.com
DT_API_TOKEN=dt0c01.****.*****

AWS_ACCESS_KEY_ID=****************
AWS_SECRET_ACCESS_KEY=****************
AWS_DEFAULT_REGION=us-east-1                                   # optional
BEDROCK_MODEL_ID=us.anthropic.claude-haiku-4-5-20251001-v1:0   # optional, this is the default
```

`DT_ENDPOINT` is your base tenant URL, not the `/api/v2/otlp` path.

### 3. Install dependencies

```bash
make install
```

---

## Run

```bash
make run
```

This starts the [Dynatrace Bindplane Distribution of OpenTelemetry Collector](https://github.com/Dynatrace/dynatrace-bindplane-otel-collector) on port `4318`, then runs the agent once.

```
App  ->  Bindplane collector  ->  Dynatrace Grail
```

The app sends spans to `http://localhost:4318`. The collector holds the Dynatrace credentials and forwards the spans.

Run the agent again against the running collector:

```bash
make request
```

Useful commands:

```bash
make logs   # tail collector.log
make stop   # stop and remove the collector container
```

To check the spans without AWS credentials, set `PYDANTIC_AI_TEST_MODEL=1`. The agent then uses Pydantic AI's `TestModel` instead of Bedrock.

---

## Visualize in Dynatrace AI Observability

1. In Dynatrace, press `Ctrl+K` and search for **AI Observability**.
2. The run appears as the `pydantic-ai/openinference` service, with model, token usage, and the prompt trace.
3. Open the trace to see the agent span, both model calls, and the `get_weather` tool call.

---

## How the spans are built

Pydantic AI already emits OpenTelemetry GenAI attributes (`gen_ai.*`) when `Agent.instrument_all()` is called. `OpenInferenceSpanProcessor` runs when each span ends and adds OpenInference attributes next to them.

| Span | `gen_ai.operation.name` | `openinference.span.kind` |
|---|---|---|
| `agent run` | `invoke_agent` | `AGENT` |
| `chat <model>` | `chat` | `LLM` |
| `running tool` | `execute_tool` | `TOOL` |

The collector ([`otel-collector-config.yaml`](otel-collector-config.yaml)) changes four things:

| Processor | What it does |
|---|---|
| `transform/usage_details` | Copies reasoning tokens to `gen_ai.usage.reasoning.output_tokens`. Pydantic AI reports them only as `gen_ai.usage.details.*`, so the value comes from OpenInference's `llm.token_count.completion_details.reasoning`. Also copies `gen_ai.usage.cache_creation.input_tokens` to the current OTel name, `gen_ai.usage.cache_write.input_tokens`. |
| `transform/provider_semconv` | Maps Pydantic AI's provider value `bedrock` to `aws.bedrock`. |
| `transform/system_instructions` | Moves the system prompt from `gen_ai.input.messages` to `gen_ai.system_instructions`. |
| `transform/drop_duplicate_llm_attrs` | Drops each `llm.*` attribute only when its `gen_ai.*` counterpart is set. `llm.*` attributes without a counterpart, such as `llm.invocation_parameters` and `llm.token_count.total`, stay. |

`openinference.span.kind`, `session.id`, `input.value`, and `output.value` stay on the spans.

---

## Metrics

The app does not register a `MeterProvider`, so no metrics leave the app. The collector derives both metrics the AI Observability app charts from the chat spans:

| Metric | Collector component |
|---|---|
| `gen_ai.client.operation.duration` (s) | `span_metrics` connector |
| `gen_ai.client.token.usage` (`gen_ai.token.type` = `input` or `output`) | `signal_to_metrics` connector |

Both use delta temporality. Dynatrace rejects cumulative OTLP metrics.

---

## Known gaps and limitations

- `OPENINFERENCE_ENABLE_GENAI_SEMCONV` has no effect here. This processor does not create spans; Pydantic AI does, and it already writes `gen_ai.*`.
- `OpenInferenceSpanProcessor` sets the status of every span that is not an error to `OK`.
- To keep all `llm.*` attributes, for example for Phoenix, remove `transform/drop_duplicate_llm_attrs` from the collector config.

---

## Troubleshooting

**No spans in Dynatrace:**
- Check `DT_ENDPOINT` and `DT_API_TOKEN`.
- Check the collector logs with `make logs`.

**`AccessDeniedException` from Bedrock:**
- Check your AWS credentials and that Anthropic models are enabled in Bedrock for your region.

**Port conflict on `4318`:**
- Check what is listening: `lsof -i :4318`.
