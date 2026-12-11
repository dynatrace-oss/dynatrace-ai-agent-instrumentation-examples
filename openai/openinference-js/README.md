# OpenInference for Node.js + Dynatrace AI Observability

Generate a haiku with an LLM from Node.js, send the OpenTelemetry trace to Dynatrace, and see it in the **AI Observability** app.

This is the Node.js version of the [Python OpenInference example](../openinference/). It sets `OPENINFERENCE_ENABLE_GENAI_SEMCONV=true`, so OpenInference emits `gen_ai.*` attributes natively and no attribute normalization is needed. A collector still derives metrics, because OpenInference instrumentors emit spans only.

---

## Table of contents

- [What you'll build](#what-youll-build)
- [Prerequisites](#prerequisites)
- [Setup](#setup)
- [Run with the Bindplane collector](#run-with-the-bindplane-collector)
- [Visualize in Dynatrace AI Observability](#visualize-in-dynatrace-ai-observability)
- [Attribute reference](#attribute-reference)
- [Metrics](#metrics)
- [Troubleshooting](#troubleshooting)

---

## What you'll build

- Calls an LLM to generate a haiku with the OpenInference instrumentation for the `openai` npm package.
- Emits OpenTelemetry spans with native `gen_ai.*` attributes.
- Derives `gen_ai.client.operation.duration` and `gen_ai.client.token.usage` from spans in a local collector.
- Visualizes the trace and metrics in Dynatrace AI Observability.

The instrumentation lives in [`instrumentation.js`](./instrumentation.js), which is loaded with `node --require` so the `openai` module is patched before [`app.js`](./app.js) imports it.

---

## Prerequisites

- A Dynatrace tenant (start a free trial at https://dt-url.net/trial)
- Docker installed and running
- Node.js 20+
- An OpenAI-compatible API key and endpoint

---

## Setup

### 1. Create a Dynatrace access token

1. In Dynatrace press `Ctrl+K` and search for **Access tokens**.
2. Create a token with this permission:
   - `openTelemetryTrace.ingest`
3. Copy the token value.

### 2. Set environment variables

Create a `.env` file in this directory (the Makefile sources it automatically):

```bash
# .env
DT_ENDPOINT=https://abc12345.live.dynatrace.com
DT_API_TOKEN=dt0c01.****.*****
OPENAI_API_KEY=**********************
OPENAI_API_BASE=https://your-endpoint.openai.azure.com/
MODEL=gpt-4o-mini                      # optional, defaults to gpt-4o
OPENAI_API_VERSION=2024-07-01-preview  # optional, required for Azure OpenAI endpoints
```

> **Note:** `DT_ENDPOINT` is the base tenant URL (for example `https://abc12345.live.dynatrace.com`), not `/api/v2/otlp`.

### 3. Install dependencies

```bash
make install
```

---

## Run with the Bindplane collector

The app emits `gen_ai.*` spans natively. The collector doesn't normalize attributes; it forwards spans and derives the two required AI Observability metrics.

```text
App (native gen_ai.* spans) -> Bindplane collector (metrics) -> Dynatrace
```

Run:

```bash
make run
```

Useful commands:

```bash
make logs
make stop
```

---

## Visualize in Dynatrace AI Observability

1. In Dynatrace press `Ctrl+K` and search for **AI Observability**.
2. Find the request in Explorer (service `openai/openinference-js`).
3. Open the span to inspect `gen_ai.*` attributes and messages.

---

## Attribute reference

`OPENINFERENCE_ENABLE_GENAI_SEMCONV=true` makes `@arizeai/openinference-core` (2.9.0+) emit `gen_ai.*` attributes at span end, including:

- `gen_ai.request.model` / `gen_ai.response.model`
- `gen_ai.provider.name`
- `gen_ai.operation.name`
- `gen_ai.usage.input_tokens` / `gen_ai.usage.output_tokens`
- `gen_ai.input.messages` / `gen_ai.output.messages`
- `gen_ai.conversation.id` (from the session set in `app.js`)

The collector also:

- Copies the system prompt into `gen_ai.system_instructions`.
- Copies `gen_ai.request.model` into `gen_ai.response.model` when the response didn't report a model.
- Renames the JS core's `gen_ai.usage.cache_creation.input_tokens` to `gen_ai.usage.cache_write.input_tokens`.
- Drops the `llm.*` attributes that have a `gen_ai.*` counterpart.

---

## Metrics

OpenInference instrumentors don't emit metrics. This example derives the two required metrics from spans:

- `gen_ai.client.operation.duration`
- `gen_ai.client.token.usage` (dimension `gen_ai.token.type` = `input` / `output`)

---

## Troubleshooting

**No spans in Dynatrace:**
- Check `DT_ENDPOINT` and `DT_API_TOKEN`.
- Verify the token has `openTelemetryTrace.ingest`.
- Inspect collector logs (`make logs`).

**Spans in tracing but not in AI Observability:**
- Verify `gen_ai.request.model` and `gen_ai.provider.name` are present on spans.
- Make sure `instrumentation.js` is loaded with `--require` (`npm start` does this); importing it after `openai` leaves the client unpatched.

**Port conflict:**
- Ensure nothing else is listening on `4318`.
