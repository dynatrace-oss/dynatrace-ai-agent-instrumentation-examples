# Mistral AI — Baseline Analysis

> **Baseline**: sdk-comparison-baseline.json v1.2.1 | **Path**: `mistral/oneagent/app.py` | **Profile**: generic | **Dashboard**: `abmodelversioning.dashboard.json`

## Instrumentation

- **Library**: `mistralai` SDK (`Mistral.chat.complete()`) — bare SDK, no OTel auto-instrumentation in application code.
- **Provider**: Mistral AI (`mistral-small-latest` model)
- **OTel setup**: No application-level OTel. Dynatrace OneAgent auto-instruments via the experimental **Mistral AI** sensor (Settings → OneAgent features → search "Mistral"). Also enable **Python FastAPI** sensor for HTTP entry-point spans. Experimental sensors are best-effort; not covered by DT support SLAs.

## Verdict: PARTIAL

| Check | Status | Detail |
|-------|--------|--------|
| Provider identity (`must_have_any`) | ✅ expected | OneAgent experimental Mistral AI sensor emits provider identity |
| `service.name` | ✅ | Set by OneAgent from K8s/process metadata |
| `gen_ai.request.model` | ✅ expected | Captured by experimental Mistral AI sensor (best-effort) |
| `gen_ai.response.model` | ✅ expected | Captured by experimental Mistral AI sensor (best-effort) |
| `gen_ai.usage.input_tokens` | ✅ expected | Captured by experimental Mistral AI sensor (best-effort) |
| `gen_ai.usage.output_tokens` | ✅ expected | Captured by experimental Mistral AI sensor (best-effort) |

## App view coverage

| View | Status | Root cause |
|------|--------|------------|
| All GenAI views gate | ✅ | Provider identity expected from experimental Mistral AI sensor |
| Prompts — content | ✅ | `gen_ai.input.messages` / `gen_ai.output.messages` captured when the opt-in **Experimental Python GenAI MistralAI prompt capture [Opt-In]** feature is enabled (OneAgent 1.349+) |
| Prompts — model column | ✅ | `gen_ai.request.model` expected from experimental Mistral AI sensor |
| Latency charts | ⚠️ | PPX extracts `gen_ai.client.operation.duration` from OneAgent spans (`dt.metrics.source == "openpipeline:spans"`) when `com.compuware.ppx-enable-genai-operation-duration-metrics.feature` is on |
| Cost dashboard (span tokens) | ✅ expected | Token counts on spans expected from experimental Mistral AI sensor |
| Cost dashboard (metric) | ⚠️ | PPX extracts `gen_ai.client.token.usage` from OneAgent spans when `com.compuware.ppx-enable-genai-token-usage-metrics.feature` is on |
| Service health tile | ✅ | OneAgent FastAPI sensor captures HTTP spans with status codes |
| Agent quick filter | N/A | Direct SDK, no agent framework |
| Provider quick filter | ✅ expected | Provider identity expected from experimental Mistral AI sensor |
| Guardrails | N/A | Not applicable |

## Silent failures

Attributes absent that cause empty charts with no visible error:

| Attribute | Missing feature |
|-----------|----------------|
| `gen_ai.client.operation.duration` | PPX extracts it from OneAgent spans when the matching PPX feature flag is on; latency charts stay empty while the flags are off |
| `gen_ai.client.token.usage` (metric) | PPX extracts it from OneAgent spans when the matching PPX feature flag is on; cost metric tiles stay empty while the flags are off |

## What to fix in the example app

**1. Enable the experimental Mistral AI sensor**

Enable the experimental **Mistral AI** sensor in Settings → OneAgent features (search "Mistral"). Restart the Python process after enabling.

**2. Enable the Python FastAPI sensor**

Enable the **Python FastAPI** sensor so HTTP entry-point spans nest the AI provider call correctly.

**3. Enable prompt capture**

Enable the opt-in **Experimental Python GenAI MistralAI prompt capture [Opt-In]** feature in Settings > OneAgent features (OneAgent 1.349+) and restart the Python process. Prompts may contain sensitive data, so review before enabling.

**4. Add an OTel metrics pipeline for latency and cost charts**

PPX extracts `gen_ai.client.operation.duration` and `gen_ai.client.token.usage` from OneAgent spans (`dt.metrics.source == "openpipeline:spans"`) when the PPX flags `com.compuware.ppx-enable-genai-token-usage-metrics.feature` and `com.compuware.ppx-enable-genai-operation-duration-metrics.feature` are on. Without those flags, add a separate OTel metrics pipeline.
