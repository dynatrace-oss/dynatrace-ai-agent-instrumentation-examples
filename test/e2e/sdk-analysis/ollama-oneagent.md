# Ollama — Baseline Analysis

> **Baseline**: sdk-comparison-baseline.json v1.2.1 | **Path**: `ollama/oneagent/app.py` | **Profile**: generic | **Dashboard**: `abmodelversioning.dashboard.json`

## Instrumentation

- **Library**: `ollama` Python SDK (`ollama.Client`) — bare SDK, no OTel auto-instrumentation in application code.
- **Provider**: Ollama (local server, `llama3.2` model, default `http://localhost:11434`). No external cloud provider.
- **OTel setup**: No application-level OTel configuration. The app is a minimal FastAPI service. Instrumentation comes from the Dynatrace OneAgent injected at the pod level. OneAgent provides auto-instrumentation via the experimental **Ollama** sensor (Settings → OneAgent features → search "Ollama"). The **Python FastAPI** sensor must also be enabled for HTTP entry-point spans. Experimental sensors are best-effort and not covered by DT support SLAs; attribute collection and schema may change without notice.

## Verdict: PARTIAL

| Check | Status | Detail |
|-------|--------|--------|
| Provider identity (`must_have_any`) | ✅ | Expected via experimental Ollama sensor — `gen_ai.system` or `gen_ai.provider.name` captured automatically |
| `service.name` | ✅ | Set by OneAgent from K8s pod/deployment metadata |
| `gen_ai.request.model` | ✅ | Expected via experimental Ollama sensor |
| `gen_ai.response.model` | ✅ | Expected via experimental Ollama sensor |
| `gen_ai.usage.input_tokens` | ✅ | Expected via experimental Ollama sensor |
| `gen_ai.usage.output_tokens` | ✅ | Expected via experimental Ollama sensor |

## App view coverage

| View | Status | Root cause |
|------|--------|------------|
| All GenAI views gate | ✅ | Provider identity captured by experimental Ollama sensor |
| Prompts — content | ✅ | `gen_ai.input.messages` / `gen_ai.output.messages` captured when the opt-in **Experimental Python GenAI Ollama prompt capture [Opt-In]** feature is enabled (OneAgent 1.349+) |
| Prompts — model column | ✅ | `gen_ai.request.model` expected via experimental sensor |
| Latency charts | ⚠️ | PPX extracts `gen_ai.client.operation.duration` from OneAgent spans (`dt.metrics.source == "openpipeline:spans"`) when `com.compuware.ppx-enable-genai-operation-duration-metrics.feature` is on |
| Cost dashboard (span tokens) | ✅ | Token count attributes expected on spans via experimental sensor |
| Cost dashboard (metric) | ⚠️ | PPX extracts `gen_ai.client.token.usage` from OneAgent spans (`dt.metrics.source == "openpipeline:spans"`) when `com.compuware.ppx-enable-genai-token-usage-metrics.feature` is on |
| Service health tile | ✅ | Span status captured via experimental sensor |
| Agent quick filter | N/A | Ollama SDK is used directly — no agent framework |
| Provider quick filter | ✅ | Provider identity attribute captured by experimental sensor |
| Guardrails (Azure) | N/A | Not Azure |
| Guardrails (Bedrock) | N/A | Not Bedrock |
| Cache hit rate (OpenAI) | N/A | Not OpenAI |

## Dashboard Coverage

| Dashboard View | Populated? | Missing attributes |
|----------------|------------|--------------------|
| All GenAI spans | ✅ Expected | Provider identity captured by experimental Ollama sensor |
| Prompts list / detail | ✅ Expected | Model column and prompt/response content populated (prompt capture feature enabled) |
| Latency charts (p99/mean) | ❌ Empty | `gen_ai.client.operation.duration` (AR-025) is extracted by PPX from OneAgent spans when its flag is on |
| Cost dashboard tiles (span) | ✅ Expected | Token span attributes captured by experimental sensor |
| Cost dashboard tiles (metric) | ❌ Empty | `gen_ai.client.token.usage` metric (AR-044) is extracted by PPX from OneAgent spans when its flag is on |
| Service health tile | ✅ Expected | Span status captured |
| Agent quick filter | N/A | Not an agent app |
| Audit trail | ❌ Not applicable | No `gen_ai.auditing` bizevents emitted |
| Evaluation results | ❌ Not applicable | No evaluation bizevents emitted |

## Silent failures

Attributes absent that cause empty charts with no visible error:

| Attribute | Rule ID | Missing feature |
|-----------|---------|----------------|
| `gen_ai.client.operation.duration` | AR-025 | Latency charts empty while the flags are off; PPX extracts the metric from OneAgent spans when its flag is on |
| `gen_ai.client.token.usage` (metric) | AR-044 | Cost dashboard metric tiles empty; OTel metrics pipeline not present |

## What to fix in the example app

**1. Enable the experimental Ollama sensor in OneAgent features**

Go to Settings → OneAgent features → search "Ollama" → enable the experimental sensor. Restart the monitored process. The sensor is best-effort; attribute collection and schema may change without notice and is not covered by DT support SLAs.

**2. Enable the Python FastAPI sensor**

Go to Settings → OneAgent features → enable **Python FastAPI** to capture HTTP entry-point spans.

**3. Enable prompt capture**

Enable the opt-in **Experimental Python GenAI Ollama prompt capture [Opt-In]** feature in Settings > OneAgent features (OneAgent 1.349+) and restart the Python process. Prompts may contain sensitive data, so review before enabling.

**4. OTel metrics pipeline (optional — for latency and cost metric charts)**

PPX extracts `gen_ai.client.operation.duration` and `gen_ai.client.token.usage` from OneAgent spans (`dt.metrics.source == "openpipeline:spans"`) when the PPX flags `com.compuware.ppx-enable-genai-token-usage-metrics.feature` and `com.compuware.ppx-enable-genai-operation-duration-metrics.feature` are on. Without those flags, add a separate OTel SDK pipeline with a `MeterProvider` and `OTLPMetricExporter`.
