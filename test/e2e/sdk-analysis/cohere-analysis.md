# Cohere — Baseline Analysis

> **Baseline**: sdk-comparison-baseline.json v1.2.1 | **Path**: `cohere/oneagent/app.py` | **Profile**: generic | **Dashboard**: `abmodelversioning.dashboard.json`

## Instrumentation

- **Library**: `cohere` SDK (`cohere.ClientV2`) — bare SDK, no OTel auto-instrumentation in application code.
- **Provider**: Cohere
- **OTel setup**: No application-level OTel. Dynatrace OneAgent auto-instruments via the experimental **Cohere** sensor (Settings → OneAgent features → search "Cohere"). Also enable **Python FastAPI** sensor for HTTP entry-point spans. Experimental sensors are best-effort; not covered by DT support SLAs.

## Verdict: PARTIAL

| Check | Status | Detail |
|-------|--------|--------|
| Provider identity (`must_have_any`) | ✅ expected | OneAgent experimental Cohere sensor emits provider identity |
| `service.name` | ✅ | Set by OneAgent from K8s/process metadata |
| `gen_ai.request.model` | ✅ expected | Captured by experimental Cohere sensor (best-effort) |
| `gen_ai.response.model` | ✅ expected | Captured by experimental Cohere sensor (best-effort) |
| `gen_ai.usage.input_tokens` | ✅ expected | Captured by experimental Cohere sensor (best-effort) |
| `gen_ai.usage.output_tokens` | ✅ expected | Captured by experimental Cohere sensor (best-effort) |

## App view coverage

| View | Status | Root cause |
|------|--------|------------|
| All GenAI views gate | ✅ | Provider identity expected from experimental Cohere sensor |
| Prompts — content | ✅ | `gen_ai.input.messages` / `gen_ai.output.messages` captured when the opt-in **Experimental Python GenAI Cohere prompt capture [Opt-In]** feature is enabled (OneAgent 1.347+) |
| Prompts — model column | ✅ | `gen_ai.request.model` expected from experimental Cohere sensor |
| Latency charts | ⚠️ | PPX extracts `gen_ai.client.operation.duration` from OneAgent spans (`dt.metrics.source == "openpipeline:spans"`) when `com.compuware.ppx-enable-genai-operation-duration-metrics.feature` is on |
| Cost dashboard (span tokens) | ✅ expected | Token counts on spans expected from experimental Cohere sensor |
| Cost dashboard (metric) | ⚠️ | PPX extracts `gen_ai.client.token.usage` from OneAgent spans when `com.compuware.ppx-enable-genai-token-usage-metrics.feature` is on |
| Service health tile | ✅ | OneAgent FastAPI sensor captures HTTP spans with status codes |
| Agent quick filter | N/A | Direct SDK, no agent framework |
| Provider quick filter | ✅ expected | Provider identity expected from experimental Cohere sensor |
| Guardrails | N/A | Not applicable |

## Silent failures

Attributes absent that cause empty charts with no visible error:

| Attribute | Missing feature |
|-----------|----------------|
| `gen_ai.client.operation.duration` | PPX extracts it from OneAgent spans when the matching PPX feature flag is on; latency charts stay empty while the flags are off |
| `gen_ai.client.token.usage` (metric) | PPX extracts it from OneAgent spans when the matching PPX feature flag is on; cost metric tiles stay empty while the flags are off |

## What to fix in the example app

**1. Enable the experimental Cohere sensor**

Enable the experimental **Cohere** sensor in Settings → OneAgent features (search "Cohere"). Restart the Python process after enabling.

**2. Enable the Python FastAPI sensor**

Enable the **Python FastAPI** sensor so HTTP entry-point spans nest the AI provider call correctly.

**3. Enable prompt capture**

Enable the opt-in **Experimental Python GenAI Cohere prompt capture [Opt-In]** feature in Settings > OneAgent features (OneAgent 1.347+) and restart the Python process. Prompts may contain sensitive data, so review before enabling.

**4. Add an OTel metrics pipeline for latency and cost charts**

PPX extracts `gen_ai.client.operation.duration` and `gen_ai.client.token.usage` from OneAgent spans (`dt.metrics.source == "openpipeline:spans"`) when the PPX flags `com.compuware.ppx-enable-genai-token-usage-metrics.feature` and `com.compuware.ppx-enable-genai-operation-duration-metrics.feature` are on. Without those flags, add a separate OTel metrics pipeline.
