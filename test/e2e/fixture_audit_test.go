package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// AttributeCheck defines one attribute to verify against a span.
// AnyOf lists the primary attribute plus accepted fallbacks in priority order.
// If AnyOf is empty only Name is checked.
type AttributeCheck struct {
	Name   string
	RuleID string
	AnyOf  []string
}

// AttributeResult is the outcome of one AttributeCheck.
type AttributeResult struct {
	RuleID       string `json:"rule_id"`
	Attribute    string `json:"attribute"`
	Status       string `json:"status"` // required: "pass"|"pass_via_fallback"|"fail"; optional: "present"|"present_via_fallback"|"absent"
	FallbackUsed string `json:"fallback_used,omitempty"`
}

// MetricResult is the outcome of one metric-existence check.
type MetricResult struct {
	Metric string `json:"metric"`
	Status string `json:"status"` // "present" | "absent"
}

// SpanReport holds the full audit result for one SDK/instrumentation run.
type SpanReport struct {
	SDK             string            `json:"sdk"`
	Instrumentation string            `json:"instrumentation"`
	Profile         string            `json:"profile"`
	Verdict         string            `json:"verdict"` // "FULL"|"PASS"|"FAIL"
	Note            string            `json:"note,omitempty"`
	Required        []AttributeResult `json:"required"`
	Optional        []AttributeResult `json:"optional"`
	Metrics         []MetricResult    `json:"metrics,omitempty"`
	Untracked       []string          `json:"untracked,omitempty"` // gen_ai.* attributes seen on the trace but not in the baseline
	TestRunID       string            `json:"test_run_id"`
	GeneratedAt     string            `json:"generated_at"`
}

// Profile pairs required and optional checks for a baseline profile.
type Profile struct {
	Name     string
	Required []AttributeCheck
	Optional []AttributeCheck
}

// ---------------------------------------------------------------------------
// Baseline profile definitions — mirror sdk-comparison-baseline.json v1.2.1
// ---------------------------------------------------------------------------

var genericRequired = []AttributeCheck{
	{Name: "gen_ai.provider.name", RuleID: "AR-001/AR-002",
		AnyOf: []string{"gen_ai.provider.name", "gen_ai.system"}},
	{Name: "service.name", RuleID: "AR-003"},
	{Name: "gen_ai.request.model", RuleID: "AR-004"},
	{Name: "gen_ai.response.model", RuleID: "AR-005"},
	{Name: "gen_ai.usage.input_tokens", RuleID: "AR-006",
		AnyOf: []string{"gen_ai.usage.input_tokens", "gen_ai.usage.prompt_tokens"}},
	{Name: "gen_ai.usage.output_tokens", RuleID: "AR-007",
		AnyOf: []string{"gen_ai.usage.output_tokens", "gen_ai.usage.completion_tokens"}},
}

var genericOptional = []AttributeCheck{
	{Name: "gen_ai.operation.name", RuleID: "AR-008"},
	{Name: "llm.request.type", RuleID: "AR-009"},
	{Name: "gen_ai.agent.name", RuleID: "AR-010"},
	{Name: "gen_ai.input.messages", RuleID: "AR-011",
		AnyOf: []string{"gen_ai.input.messages", "gen_ai.prompt.0.content"}},
	{Name: "gen_ai.output.messages", RuleID: "AR-012",
		AnyOf: []string{"gen_ai.output.messages", "gen_ai.completion.0.content"}},
	{Name: "gen_ai.token.type", RuleID: "AR-024"},
	{Name: "gen_ai.conversation.id", RuleID: "AR-041"},
	{Name: "gen_ai.request.temperature", RuleID: "AR-042"},
	{Name: "gen_ai.system_instructions", RuleID: "AR-043"},
	// AR-044 (gen_ai.client.token.usage) is a metric, not a span attribute — it is
	// verified via the metric-existence check (see auditSpanWithMetrics), not here.
	{Name: "span.status_code", RuleID: "AR-047"},
	// Not every model or call reports cache or reasoning tokens, so all optional.
	{Name: "gen_ai.usage.cache_read.input_tokens", RuleID: "AR-067"},
	{Name: "gen_ai.usage.reasoning.output_tokens", RuleID: "AR-069"},
	{Name: "gen_ai.usage.cache_write.input_tokens", RuleID: "AR-092"},
}

// GenericProfile covers all provider-agnostic dashboard views.
var GenericProfile = Profile{
	Name:     "generic",
	Required: genericRequired,
	Optional: genericOptional,
}

// BedrockProfile extends generic with AWS Bedrock guardrail attributes.
var BedrockProfile Profile

func init() {
	BedrockProfile = Profile{
		Name: "bedrock",
		Required: append(append([]AttributeCheck{}, genericRequired...),
			AttributeCheck{Name: "gen_ai.bedrock.guardrail.activation", RuleID: "AR-017"},
			AttributeCheck{Name: "gen_ai.bedrock.guardrail.content", RuleID: "AR-018"},
			AttributeCheck{Name: "gen_ai.bedrock.guardrail.sensitive_info", RuleID: "AR-019"},
		),
		Optional: append(append([]AttributeCheck{}, genericOptional...),
			AttributeCheck{Name: "gen_ai.bedrock.guardrail.topics", RuleID: "AR-020"},
			AttributeCheck{Name: "gen_ai.bedrock.guardrail.words", RuleID: "AR-021"},
			AttributeCheck{Name: "gen_ai.bedrock.guardrail.contextual", RuleID: "AR-040"},
			AttributeCheck{Name: "gen_ai.prompt.caching", RuleID: "AR-045"},
			AttributeCheck{Name: "gen_ai.guardrail.grounding_type", RuleID: "AR-046"},
			AttributeCheck{Name: "gen_ai.guardrail.id", RuleID: "AR-050"},
			AttributeCheck{Name: "gen_ai.guardrail.version", RuleID: "AR-051"},
		),
	}
}

// GuardrailProfile checks only Bedrock guardrail-assessment attributes. Bedrock
// only attaches this data to the trace that actually tripped the guardrail —
// a demo's baseline (non-triggering) trace will never carry it. Auditing it
// together with the generic/bedrock profile made the verdict depend on which
// of the two traces auditSpan happened to anchor on, so it's evaluated as its
// own report against its own dedicated (deterministically sorted) anchor span
// via auditGuardrailSpan.
var GuardrailProfile = Profile{
	Name: "bedrock-guardrail",
	Required: []AttributeCheck{
		{Name: "gen_ai.bedrock.guardrail.activation", RuleID: "AR-017"},
		{Name: "gen_ai.bedrock.guardrail.content", RuleID: "AR-018"},
		{Name: "gen_ai.bedrock.guardrail.sensitive_info", RuleID: "AR-019"},
		{Name: "gen_ai.guardrail.id", RuleID: "AR-050"},
		{Name: "gen_ai.guardrail.version", RuleID: "AR-051"},
	},
	Optional: []AttributeCheck{
		{Name: "gen_ai.bedrock.guardrail.topics", RuleID: "AR-020"},
		{Name: "gen_ai.bedrock.guardrail.words", RuleID: "AR-021"},
		{Name: "gen_ai.bedrock.guardrail.contextual", RuleID: "AR-040"},
		{Name: "gen_ai.guardrail.grounding_type", RuleID: "AR-046"},
	},
}

// ApplyGuardrailProfile checks Bedrock's standalone ApplyGuardrail API
// (client.apply_guardrail), which openinference-instrumentation-bedrock traces as
// its own OpenInference "GUARDRAIL"-kind span — structurally distinct from the
// Converse guardrailConfig path GuardrailProfile checks. It intentionally does NOT
// check gen_ai.bedrock.guardrail.{content,topics,words,sensitive_info} the way
// GuardrailProfile does: the ApplyGuardrail wrapper never puts that assessment
// breakdown into span attributes at all (only action/actionReason/outputs), so
// there's nothing for a collector transform to reconstruct it from. It also does
// not check for a gen_ai.bedrock.guardrail.* / gen_ai.guardrail.id projection more
// generally — genainormalizer's "openinference" source has no such mapping (its
// LookupTable only renames LLM-kind model/token/tool/agent/session attributes; see
// genainormalizerprocessor/internal/openinference/mappings.go upstream), and no
// collector config in this repo adds one for aws-bedrock/openinference either
// (sdk-comparison-baseline.md documents gen_ai.guardrail.id as "extracted from
// llm.invocation_parameters by the collector transform/llm-invocation-params
// processor (OpenInference path)", but no such processor exists anywhere in this
// repo — that line is aspirational baseline, not shipped normalization). So this
// profile checks the raw OpenInference span/IO attributes the wrapper actually
// sets. Note that openinference.span.kind itself does not survive as-is: the
// generic LookupTable renames it to gen_ai.operation.name (with remove_originals
// dropping the original), so the DQL anchor query for this profile must filter on
// gen_ai.operation.name == "GUARDRAIL", not openinference.span.kind.
var ApplyGuardrailProfile = Profile{
	Name: "bedrock-apply-guardrail",
	Required: []AttributeCheck{
		{Name: "gen_ai.operation.name"},
		{Name: "output.value"},
		{Name: "metadata"},
	},
	Optional: []AttributeCheck{
		{Name: "input.value"},
	},
}

var OneAgentGuardrailProfile = Profile{
	Name: "oneagent-bedrock-guardrail",
	Required: []AttributeCheck{
		{Name: "gen_ai.guardrail.input.sensitive_information.piis", RuleID: "AR-057"},
		{Name: "gen_ai.guardrail.input.content", RuleID: "AR-058"},
		{Name: "gen_ai.guardrail.input.topic.names", RuleID: "AR-059"},
		{Name: "gen_ai.guardrail.id", RuleID: "AR-050"},
		{Name: "gen_ai.guardrail.version", RuleID: "AR-051"},
	},
	Optional: []AttributeCheck{
		{Name: "gen_ai.guardrail.output.contextual", RuleID: "AR-060"},
		{Name: "gen_ai.guardrail.input.words.matches", RuleID: "AR-061"},
	},
}

// LangChainOneAgentProfile checks what OneAgent's Python LangChain sensor itself
// emits, merged over one workflow run's trace: the service name and the operation
// kind (workflow, task, agent, tool, retrieval), plus the optional tool name and
// description and the embeddings dimension count. It deliberately leaves out model,
// token, provider and message attributes: those belong to the chat span of the
// provider sensor (Google GenAI), and the framework spans never carry them. It
// mirrors the standalone "oneagent-langchain" profile in
// sdk-comparison-baseline.json, which has no dashboard.
var LangChainOneAgentProfile = Profile{
	Name: "oneagent-langchain",
	Required: []AttributeCheck{
		{Name: "service.name", RuleID: "AR-003"},
		{Name: "gen_ai.operation.kind", RuleID: "AR-066"},
	},
	Optional: []AttributeCheck{
		{Name: "gen_ai.tool.name", RuleID: "AR-089"},
		{Name: "gen_ai.tool.description", RuleID: "AR-090"},
		{Name: "gen_ai.embeddings.dimension.count", RuleID: "AR-091"},
	},
}

// CrewAIOneAgentProfile checks what OneAgent's Python CrewAI sensor itself emits,
// merged over one crew run's trace: the workflow span's token usage and kind, and
// the agent name and model the task and agent spans carry (see the OAAD CrewAI
// sensor page). It deliberately leaves out the provider, response model, operation
// name and messages: those belong to the LLM-call span of the provider sensor
// (OpenAI), which needs its own OneAgent features, so a bare CrewAI setup must
// still pass. It mirrors the standalone "oneagent-crewai" profile in
// sdk-comparison-baseline.json, which has no dashboard.
var CrewAIOneAgentProfile = Profile{
	Name: "oneagent-crewai",
	Required: []AttributeCheck{
		{Name: "service.name", RuleID: "AR-003"},
		{Name: "gen_ai.request.model", RuleID: "AR-004"},
		{Name: "gen_ai.usage.input_tokens", RuleID: "AR-006"},
		{Name: "gen_ai.usage.output_tokens", RuleID: "AR-007"},
		{Name: "gen_ai.agent.name", RuleID: "AR-010"},
		{Name: "gen_ai.operation.kind", RuleID: "AR-066"},
	},
}

// OpenAIOneAgentGuardrailProfile checks the guardrail attributes OneAgent's Python
// OpenAI sensor derives from Azure OpenAI content-filter payloads when the GenAI
// captureGuardrails feature is enabled. The sensor writes its own provider-neutral
// gen_ai.guardrail.* namespace — not the Bedrock-scoped gen_ai.bedrock.guardrail.*
// attributes (AR-017..AR-019), which this SDK can never emit because it never talks
// to Bedrock, and not the raw gen_ai.prompt.prompt_filter_results /
// gen_ai.completion.content_filter_results blobs (AR-015/AR-016) either, which
// OneAgent-sourced spans never carry.
//
// Only the category-filter attribute is required, via an AnyOf over the input and
// output side: which side fires depends on whether Azure filtered the prompt or the
// completion, and a single request trips one or the other, never reliably both.
// Blocklist names need a custom blocklist configured on the deployment, and the PII
// attribute exists on the output side only — Azure never reports PII on the prompt —
// so both stay optional.
var OpenAIOneAgentGuardrailProfile = Profile{
	Name: "oneagent-openai-guardrail",
	Required: []AttributeCheck{
		{Name: "gen_ai.guardrail.input.content", RuleID: "AR-058",
			AnyOf: []string{"gen_ai.guardrail.input.content", "gen_ai.guardrail.output.content"}},
	},
	Optional: []AttributeCheck{
		{Name: "gen_ai.guardrail.output.content", RuleID: "AR-062"},
		{Name: "gen_ai.guardrail.input.words.lists", RuleID: "AR-063"},
		{Name: "gen_ai.guardrail.output.words.lists", RuleID: "AR-064"},
		{Name: "gen_ai.guardrail.output.sensitive_information.piis", RuleID: "AR-065"},
	},
}

// OpenAIProfile extends generic with OpenAI prompt-caching attributes.
var OpenAIProfile Profile

func init() {
	OpenAIProfile = Profile{
		Name:     "openai",
		Required: append([]AttributeCheck{}, genericRequired...),
		Optional: append(append([]AttributeCheck{}, genericOptional...),
			AttributeCheck{Name: "gen_ai.prompt_caching", RuleID: "AR-022"},
			AttributeCheck{Name: "gen_ai.cache.type", RuleID: "AR-023"},
		),
	}
}

// AnthropicProfile extends generic with Anthropic (native and Bedrock) prompt-caching
// attributes. Only one of the two ever populates on a given span — a request either
// writes the cache or reads from it, never both — so both are optional rather than
// required.
var AnthropicProfile Profile

func init() {
	AnthropicProfile = Profile{
		Name:     "anthropic",
		Required: append([]AttributeCheck{}, genericRequired...),
		Optional: append(append([]AttributeCheck{}, genericOptional...),
			AttributeCheck{Name: "gen_ai.usage.prompt_caching.read_tokens", RuleID: "AR-052"},
			AttributeCheck{Name: "gen_ai.usage.prompt_caching.write_tokens", RuleID: "AR-053"},
		),
	}
}

// AzureProfile extends generic with Azure content filter attributes.
var AzureProfile Profile

func init() {
	AzureProfile = Profile{
		Name: "azure",
		Required: append(append([]AttributeCheck{}, genericRequired...),
			AttributeCheck{Name: "gen_ai.prompt.prompt_filter_results", RuleID: "AR-015"},
			AttributeCheck{Name: "gen_ai.completion.content_filter_results", RuleID: "AR-016"},
		),
		Optional: append([]AttributeCheck{}, genericOptional...),
	}
}

// ---------------------------------------------------------------------------
// Core functions
// ---------------------------------------------------------------------------

// evaluateCheck checks one attribute against a span record.
// required controls whether the absent status is "fail" or "absent".
func evaluateCheck(span map[string]interface{}, c AttributeCheck, required bool) AttributeResult {
	res := AttributeResult{RuleID: c.RuleID, Attribute: c.Name}

	candidates := c.AnyOf
	if len(candidates) == 0 {
		candidates = []string{c.Name}
	}

	for i, attr := range candidates {
		v, ok := span[attr]
		if !ok || v == nil || fmt.Sprint(v) == "" {
			continue
		}
		if i == 0 {
			if required {
				res.Status = "pass"
			} else {
				res.Status = "present"
			}
		} else {
			res.FallbackUsed = attr
			if required {
				res.Status = "pass_via_fallback"
			} else {
				res.Status = "present_via_fallback"
			}
		}
		return res
	}

	if required {
		res.Status = "fail"
	} else {
		res.Status = "absent"
	}
	return res
}

// buildReport evaluates all required and optional checks for a profile against
// a single span record. Results are sorted by RuleID for determinism.
func buildReport(sdk, instrumentation string, p Profile, span map[string]interface{}) SpanReport {
	required := make([]AttributeResult, len(p.Required))
	for i, c := range p.Required {
		required[i] = evaluateCheck(span, c, true)
	}
	sort.Slice(required, func(i, j int) bool { return required[i].RuleID < required[j].RuleID })

	optional := make([]AttributeResult, len(p.Optional))
	for i, c := range p.Optional {
		optional[i] = evaluateCheck(span, c, false)
	}
	sort.Slice(optional, func(i, j int) bool { return optional[i].RuleID < optional[j].RuleID })

	verdict := "PASS"
	for _, r := range required {
		if r.Status == "fail" {
			verdict = "FAIL"
			break
		}
	}
	if verdict == "PASS" {
		allOptPresent := true
		for _, r := range optional {
			if r.Status == "absent" {
				allOptPresent = false
				break
			}
		}
		if allOptPresent {
			verdict = "FULL"
		}
	}

	return SpanReport{
		SDK:             sdk,
		Instrumentation: instrumentation,
		Profile:         p.Name,
		Verdict:         verdict,
		Required:        required,
		Optional:        optional,
		Untracked:       untrackedAttributes(span, baselineNames()),
		GeneratedAt:     time.Now().UTC().Format(time.RFC3339),
	}
}

// indexedLegacyAttr matches legacy indexed message keys such as gen_ai.prompt.0.content.
var indexedLegacyAttr = regexp.MustCompile(`^gen_ai\.(prompt|completion)\.\d+\.`)

// untrackedAttributes returns the sorted gen_ai.* keys of span that are not in known.
func untrackedAttributes(span map[string]interface{}, known map[string]bool) []string {
	var out []string
	for k, v := range span {
		if !strings.HasPrefix(k, "gen_ai.") || known[k] || indexedLegacyAttr.MatchString(k) {
			continue
		}
		if v == nil || fmt.Sprint(v) == "" {
			continue
		}
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

var (
	baselineNamesOnce sync.Once
	baselineNameSet   map[string]bool
)

// baselineNames returns every attribute and metric name listed in
// sdk-comparison-baseline.json, including normalization fallbacks.
func baselineNames() map[string]bool {
	baselineNamesOnce.Do(func() {
		baselineNameSet = map[string]bool{}
		data, err := os.ReadFile(filepath.Join(repoRoot(), "test", "e2e", "sdk-comparison-baseline.json"))
		if err != nil {
			fmt.Fprintf(os.Stderr, "warning: read baseline: %v\n", err)
			return
		}
		names, err := parseBaselineNames(data)
		if err != nil {
			fmt.Fprintf(os.Stderr, "warning: parse baseline: %v\n", err)
			return
		}
		baselineNameSet = names
	})
	return baselineNameSet
}

// parseBaselineNames collects the names from the baseline's attributes,
// non_sdk_fields, rule-ID map and normalization rules.
func parseBaselineNames(data []byte) (map[string]bool, error) {
	var b struct {
		Attributes []struct {
			Name string `json:"name"`
		} `json:"attributes"`
		NonSDKFields []struct {
			Name string `json:"name"`
		} `json:"non_sdk_fields"`
		Contract struct {
			RuleIDs       map[string]string `json:"attribute_rule_ids"`
			Normalization struct {
				Equivalents     [][]string          `json:"equivalents_any_of"`
				LegacyFallbacks map[string][]string `json:"legacy_fallbacks"`
			} `json:"normalization"`
		} `json:"comparison_contract"`
	}
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, err
	}
	names := map[string]bool{}
	for _, a := range b.Attributes {
		names[a.Name] = true
	}
	for _, f := range b.NonSDKFields {
		names[f.Name] = true
	}
	for n := range b.Contract.RuleIDs {
		names[n] = true
	}
	for _, group := range b.Contract.Normalization.Equivalents {
		for _, n := range group {
			names[n] = true
		}
	}
	for k, vs := range b.Contract.Normalization.LegacyFallbacks {
		names[k] = true
		for _, n := range vs {
			names[n] = true
		}
	}
	return names, nil
}

// writeReport writes both a JSON and a markdown report to test/e2e/reports/.
func writeReport(t *testing.T, r SpanReport) {
	t.Helper()
	dir := filepath.Join(repoRoot(), "test", "e2e", "reports")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Logf("warning: create reports dir: %v", err)
		return
	}
	base := filepath.Join(dir, r.SDK+"-"+r.Instrumentation)
	if r.TestRunID == "" {
		r.TestRunID = testRunID
	}

	jsonData, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		t.Logf("warning: marshal report: %v", err)
		return
	}
	if err := os.WriteFile(base+".json", jsonData, 0o644); err != nil {
		t.Logf("warning: write report json: %v", err)
	}
	if err := os.WriteFile(base+".md", []byte(buildMarkdown(r)), 0o644); err != nil {
		t.Logf("warning: write report md: %v", err)
	}
}

func buildMarkdown(r SpanReport) string {
	verdictIcons := map[string]string{"FULL": "🌟", "PASS": "✅", "FAIL": "❌"}
	icon := verdictIcons[r.Verdict]

	var sb strings.Builder
	fmt.Fprintf(&sb, "# %s / %s — Span Audit Report\n\n", r.SDK, r.Instrumentation)
	fmt.Fprintf(&sb, "**Profile:** %s | **Verdict:** %s %s | **Generated:** %s\n\n",
		r.Profile, icon, r.Verdict, r.GeneratedAt)
	if r.TestRunID != "" {
		fmt.Fprintf(&sb, "**Test run ID:** `%s` (span resource attribute `test.run.id`)\n\n",
			r.TestRunID)
	}
	if r.Note != "" {
		fmt.Fprintf(&sb, "> **Note:** %s\n\n", r.Note)
	}

	sb.WriteString("## Required Attributes\n\n")
	sb.WriteString("| Rule ID | Attribute | Status | Notes |\n")
	sb.WriteString("|---------|-----------|--------|-------|\n")
	for _, a := range r.Required {
		notes := ""
		if a.FallbackUsed != "" {
			notes = "via `" + a.FallbackUsed + "`"
		}
		fmt.Fprintf(&sb, "| %s | `%s` | %s %s | %s |\n",
			a.RuleID, a.Attribute, statusIcon(a.Status), a.Status, notes)
	}

	sb.WriteString("\n## Optional Attributes\n\n")
	sb.WriteString("| Rule ID | Attribute | Status |\n")
	sb.WriteString("|---------|-----------|--------|\n")
	for _, a := range r.Optional {
		fmt.Fprintf(&sb, "| %s | `%s` | %s %s |\n",
			a.RuleID, a.Attribute, statusIcon(a.Status), a.Status)
	}

	if len(r.Metrics) > 0 {
		sb.WriteString("\n## Metrics\n\n")
		sb.WriteString("| Metric | Status |\n")
		sb.WriteString("|--------|--------|\n")
		for _, m := range r.Metrics {
			icon := "❌"
			if m.Status == "present" {
				icon = "✅"
			}
			fmt.Fprintf(&sb, "| `%s` | %s %s |\n", m.Metric, icon, m.Status)
		}
	}

	if len(r.Untracked) > 0 {
		sb.WriteString("\n## Untracked GenAI Attributes\n\n")
		sb.WriteString("Seen on this trace but not in `sdk-comparison-baseline.json`. Informational only; consider adding them to the baseline.\n\n")
		for _, a := range r.Untracked {
			fmt.Fprintf(&sb, "- `%s`\n", a)
		}
	}

	return sb.String()
}

func statusIcon(status string) string {
	switch status {
	case "pass", "pass_via_fallback", "present", "present_via_fallback":
		return "✅"
	case "fail":
		return "❌"
	case "absent":
		return "⚪"
	default:
		return "❓"
	}
}

// assertNotErrorSpan fails the test if the span carries span.status_code == "error".
// The DQL filter already excludes error spans, but this catches any that slip through.
func assertNotErrorSpan(t *testing.T, span map[string]interface{}) {
	t.Helper()
	if v, ok := span["span.status_code"]; ok && fmt.Sprint(v) == "error" {
		t.Fatalf("matched an error span (span.status_code=error); check the app for failures: %v", span)
	}
}

// scopedDQL inserts a run-isolation filter immediately after the fetch statement
// (before any sort/limit) to prevent DQL from matching spans from concurrent or
// recent pipeline runs.
//
// # Isolation strategy
//
// Two branches handle the two instrumentation types in this repo:
//
//  1. OTel SDK apps (Python, Node.js, …)
//     testRunID is set once in TestMain and exported to every child process via
//     OTEL_RESOURCE_ATTRIBUTES="test.run.id=<id>". The OTel SDK merges that env
//     var into the resource automatically (Resource.create() in Python,
//     NodeSDK auto-detection in Node.js), so every span carries test.run.id as
//     a resource attribute. DQL matches on the exact value → zero cross-run
//     interference even when two pipelines run simultaneously.
//
//  2. OneAgent apps
//     OneAgent also propagates OTEL_RESOURCE_ATTRIBUTES onto its spans, so they
//     carry test.run.id and match the first branch. The fallback branch
//     (isNull(test.run.id) AND timestamp >= suiteStartTime) is kept as a safety
//     net for any instrumentation that drops the attribute.
//
// The filter is inserted after the first line (the fetch statement) so it
// evaluates before any sort or limit that the caller may have written.
func scopedDQL(dql string) string {
	filter := fmt.Sprintf(
		"| filter test.run.id == %q or (isNull(test.run.id) and timestamp >= \"%s\")\n",
		testRunID,
		suiteStartTime.UTC().Format(time.RFC3339),
	)
	// Insert after the first line (fetch statement) so the filter evaluates
	// before sort/limit, not after.
	if idx := strings.Index(dql, "\n"); idx >= 0 {
		return dql[:idx+1] + filter + dql[idx+1:]
	}
	return dql + "\n" + filter
}

// auditSpan polls DT until a span matching dql is found (5-minute timeout),
// then fetches all spans in the same trace to build a complete attribute picture.
// Writes JSON + markdown reports to test/e2e/reports/. Logs (but does NOT fail)
// any required attribute gaps. The test fails only if no anchor span is found.
// An optional note string is included in the report (e.g. to document mock backends).
func auditSpan(t *testing.T, sdk, instrumentation string, p Profile, dql string, note ...string) {
	t.Helper()
	report, spanCount := buildSpanReport(t, sdk, instrumentation, p, dql, note...)
	writeReport(t, report)
	logAuditResult(t, report, spanCount)
}

// auditSpanMerged is like auditSpan but polls for one anchor span per DQL in dqls,
// independently, then merges every span from every anchor's trace into a single
// picture before evaluating the profile. Use this when an attribute pair can only
// ever appear on different anchor spans in the same test run — e.g. a cache WRITE
// on one call and a cache READ on a later call — so a single-anchor auditSpan would
// only ever see one of the two, never both. Each dql must independently narrow down
// to its own anchor (e.g. by filtering on the specific attribute it is meant to
// surface); running them one at a time avoids PollUntilSpans returning early with
// fewer results than expected (it returns as soon as it sees any record, not once a
// target count is reached, so a single query with `limit N` can't reliably wait for
// N distinct spans).
func auditSpanMerged(t *testing.T, sdk, instrumentation string, p Profile, dqls []string, note ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), spanPollTimeout())
	defer cancel()

	var allSpans []map[string]interface{}
	for _, dql := range dqls {
		records, err := dtClient.PollUntilSpans(ctx, scopedDQL(dql), 15*time.Second)
		if err != nil {
			t.Fatalf("poll DT spans: %v", err)
		}
		if len(records) == 0 {
			t.Fatalf("no spans returned from DT for query: %s", dql)
		}
		assertNotErrorSpan(t, records[0])
		allSpans = append(allSpans, fetchTraceSpans(t, ctx, records[0])...)
	}

	report := buildReport(sdk, instrumentation, p, mergeSpans(allSpans))
	if len(note) > 0 {
		report.Note = note[0]
	}
	writeReport(t, report)
	logAuditResult(t, report, len(allSpans))
}

// spanPollTimeout is how long to poll Dynatrace for an anchor span before
// failing. Defaults to 8 minutes to absorb slow app startup (dependency install,
// collector image pull, first LLM call). Override with the E2E_SPAN_POLL_TIMEOUT
// env var (a Go duration, e.g. "10m").
func spanPollTimeout() time.Duration {
	if v := os.Getenv("E2E_SPAN_POLL_TIMEOUT"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return 8 * time.Minute
}

// buildSpanReport polls DT until a span matching dql is found (spanPollTimeout),
// fetches all spans in the same trace, and returns the evaluated report plus the
// number of spans in the trace. It does NOT write the report, so callers can
// attach extra results (e.g. metric checks) before writing. Fails the test if no
// anchor span is found.
func buildSpanReport(t *testing.T, sdk, instrumentation string, p Profile, dql string, note ...string) (SpanReport, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), spanPollTimeout())
	defer cancel()

	records, err := dtClient.PollUntilSpans(ctx, scopedDQL(dql), 15*time.Second)
	if err != nil {
		t.Fatalf("poll DT spans: %v", err)
	}
	if len(records) == 0 {
		t.Fatalf("no spans returned from DT")
	}
	assertNotErrorSpan(t, records[0])

	spans := fetchTraceSpans(t, ctx, records[0])
	report := buildReport(sdk, instrumentation, p, mergeSpans(spans))
	if len(note) > 0 {
		report.Note = note[0]
	}
	return report, len(spans)
}

// logAuditResult logs any missing required attributes and the final verdict line.
func logAuditResult(t *testing.T, report SpanReport, spanCount int) {
	t.Helper()
	for _, r := range report.Required {
		if r.Status == "fail" {
			t.Logf("required attribute missing [%s] %s", r.RuleID, r.Attribute)
		}
	}
	for _, m := range report.Metrics {
		if m.Status != "present" {
			t.Logf("metric missing: %s", m.Metric)
		}
	}
	if len(report.Untracked) > 0 {
		t.Logf("untracked gen_ai attributes (not in baseline): %s", strings.Join(report.Untracked, ", "))
	}
	t.Logf("audit verdict: %s (%d spans in trace) — report written to reports/%s-%s.{json,md}",
		report.Verdict, spanCount, report.SDK, report.Instrumentation)
}

// auditSpanOptional is like auditSpan but skips the (sub)test when no anchor
// span is found within the timeout instead of failing. Use for provider-specific
// audits where the provider may not have been selected in the current run.
// An optional note string is included in the report (e.g. to document mock backends).
func auditSpanOptional(t *testing.T, sdk, instrumentation string, p Profile, dql string, note ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), spanPollTimeout())
	defer cancel()

	records, err := dtClient.PollUntilSpans(ctx, scopedDQL(dql), 15*time.Second)
	if err != nil || len(records) == 0 {
		t.Skipf("no %s/%s spans found — provider likely not selected this run", sdk, instrumentation)
		return
	}
	assertNotErrorSpan(t, records[0])

	spans := fetchTraceSpans(t, ctx, records[0])
	report := buildReport(sdk, instrumentation, p, mergeSpans(spans))
	if len(note) > 0 {
		report.Note = note[0]
	}
	writeReport(t, report)

	for _, r := range report.Required {
		if r.Status == "fail" {
			t.Logf("required attribute missing [%s] %s", r.RuleID, r.Attribute)
		}
	}
	if len(report.Untracked) > 0 {
		t.Logf("untracked gen_ai attributes (not in baseline): %s", strings.Join(report.Untracked, ", "))
	}
	t.Logf("audit verdict: %s (%d spans in trace) — report written to reports/%s-%s.{json,md}",
		report.Verdict, len(spans), sdk, instrumentation)
}

// auditGuardrailSpan is like auditSpanOptional but always evaluates against
// GuardrailProfile. It skips (rather than fails) the test when no anchor span
// is found, since it is only ever called after triggerHaikuGuardrail /
// triggerAgentGuardrail — which themselves no-op when BEDROCK_GUARDRAIL_ID is
// unset, so no guardrail-triggering request would have been sent at all.
// Reports are written under "<instrumentation>-guardrail" so they never
// collide with the baseline auditSpan report for the same suite.
func auditGuardrailSpan(t *testing.T, sdk, instrumentation, dql string, note ...string) {
	t.Helper()
	auditSpanOptional(t, sdk, instrumentation+"-guardrail", GuardrailProfile, dql, note...)
}

func auditOneAgentGuardrailSpan(t *testing.T, sdk, instrumentation, dql string, note ...string) {
	t.Helper()
	auditSpanOptional(t, sdk, instrumentation+"-guardrail", OneAgentGuardrailProfile, dql, note...)
}

// auditOpenAIGuardrailSpan audits the Azure OpenAI content-filter activation
// captured by OneAgent's Python OpenAI sensor against
// OpenAIOneAgentGuardrailProfile. It cannot reuse auditSpanOptional: when Azure
// filters the prompt the SDK raises BadRequestError and OneAgent marks the span
// span.status_code = "error" — the expected outcome here — whereas
// auditSpanOptional treats an error span as a failure via assertNotErrorSpan.
// Skips (rather than fails) when no anchor span is found, since the trigger
// no-ops off Azure and the filter only attaches attributes on a request it
// actually intervened on. Reports are written under "<instrumentation>-guardrail"
// so they never collide with the baseline auditSpan report for the same suite.
func auditOpenAIGuardrailSpan(t *testing.T, sdk, instrumentation, dql string, note ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), spanPollTimeout())
	defer cancel()

	records, err := dtClient.PollUntilSpans(ctx, scopedDQL(dql), 15*time.Second)
	if err != nil || len(records) == 0 {
		t.Skipf("no %s/%s guardrail spans found — content filter did not intervene this run", sdk, instrumentation)
		return
	}

	spans := fetchTraceSpans(t, ctx, records[0])
	report := buildReport(sdk, instrumentation+"-guardrail", OpenAIOneAgentGuardrailProfile, mergeSpans(spans))
	if len(note) > 0 {
		report.Note = note[0]
	}
	writeReport(t, report)
	logAuditResult(t, report, len(spans))
}

// auditApplyGuardrailSpan audits the guardrail-triggering call from
// triggerApplyGuardrail against ApplyGuardrailProfile. It cannot reuse
// auditSpanOptional/auditGuardrailSpan: _apply_guardrail_wrapper
// (openinference-instrumentation-bedrock) sets the span's OTel status to ERROR
// when the guardrail actually blocks content — the expected, asserted-for outcome
// here — whereas every other audit helper in this file treats
// span.status_code == "error" as a failure via assertNotErrorSpan. Skips (rather
// than fails) when no anchor span is found, since triggerApplyGuardrail no-ops
// when BEDROCK_GUARDRAIL_ID is unset. Reports are written under
// "<instrumentation>-apply-guardrail" so they never collide with the baseline or
// GuardrailProfile reports for the same suite.
func auditApplyGuardrailSpan(t *testing.T, sdk, instrumentation, dql string, note ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), spanPollTimeout())
	defer cancel()

	records, err := dtClient.PollUntilSpans(ctx, scopedDQL(dql), 15*time.Second)
	if err != nil || len(records) == 0 {
		t.Skipf("no %s/%s apply_guardrail spans found — guardrail likely not configured this run", sdk, instrumentation)
		return
	}
	if v, ok := records[0]["span.status_code"]; !ok || fmt.Sprint(v) != "error" {
		t.Fatalf("expected the guardrail-triggering apply_guardrail span to have span.status_code=error (guardrail should have blocked the request): %v", records[0])
	}

	spans := fetchTraceSpans(t, ctx, records[0])
	report := buildReport(sdk, instrumentation+"-apply-guardrail", ApplyGuardrailProfile, mergeSpans(spans))
	if len(note) > 0 {
		report.Note = note[0]
	}
	writeReport(t, report)

	for _, r := range report.Required {
		if r.Status == "fail" {
			t.Logf("required attribute missing [%s] %s", r.RuleID, r.Attribute)
		}
	}
	if len(report.Untracked) > 0 {
		t.Logf("untracked gen_ai attributes (not in baseline): %s", strings.Join(report.Untracked, ", "))
	}
	t.Logf("audit verdict: %s (%d spans in trace) — report written to reports/%s-%s.{json,md}",
		report.Verdict, len(spans), sdk, instrumentation+"-apply-guardrail")
}

// fetchTraceSpans fetches all spans belonging to the same trace as anchor,
// scoped to the same service.name. Polls until the span count stabilizes
// (traceStablePolls consecutive equal non-zero counts) so spans that arrive in
// Dynatrace at different times are not missed. Uses a fresh 2-minute budget independent
// of the anchor-poll context.
// traceStablePolls is how many consecutive polls (15s apart) must return the
// same span count before a trace counts as complete. Ingestion can pause for a
// full poll interval while later spans are still in flight.
const traceStablePolls = 3

func fetchTraceSpans(t *testing.T, _ context.Context, anchor map[string]interface{}) []map[string]interface{} {
	t.Helper()

	traceID, ok := anchor["trace.id"]
	if !ok || traceID == nil {
		t.Logf("trace.id absent in anchor span; using anchor only")
		return []map[string]interface{}{anchor}
	}
	// Strip hyphens — DQL toUid() expects a 32-char hex string.
	traceIDStr := strings.ReplaceAll(fmt.Sprint(traceID), "-", "")

	svcName := fmt.Sprint(anchor["service.name"])
	dql := fmt.Sprintf(
		"fetch spans, from: now()-10m\n| filter service.name == %q\n| filter trace.id == toUid(%q)",
		svcName, traceIDStr,
	)

	// Fresh 2-minute budget so anchor-poll time does not reduce this window.
	stableCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	lastCount := -1
	stablePolls := 0
	var lastSpans []map[string]interface{}

	for {
		spans, err := dtClient.Execute(stableCtx, dql)
		if err != nil {
			t.Logf("warning: fetch trace spans: %v; using anchor only", err)
			return []map[string]interface{}{anchor}
		}

		if len(spans) > 0 && len(spans) == lastCount {
			stablePolls++
		} else {
			stablePolls = 1
		}
		if len(spans) > 0 && stablePolls >= traceStablePolls {
			t.Logf("trace spans stabilized at %d", len(spans))
			return spans
		}
		lastCount = len(spans)
		lastSpans = spans

		select {
		case <-stableCtx.Done():
			if len(lastSpans) > 0 {
				t.Logf("warning: trace span count did not stabilize within timeout; using %d spans", len(lastSpans))
				return lastSpans
			}
			return []map[string]interface{}{anchor}
		case <-time.After(15 * time.Second):
		}
	}
}

// mergeSpans folds multiple span records into one map: for each attribute, the
// first non-empty value across all spans wins. This lets a single evaluateCheck
// call see attributes spread across different spans of the same trace.
func mergeSpans(spans []map[string]interface{}) map[string]interface{} {
	merged := make(map[string]interface{})
	for _, span := range spans {
		for k, v := range span {
			if _, exists := merged[k]; !exists && v != nil && fmt.Sprint(v) != "" {
				merged[k] = v
			}
		}
	}
	return merged
}
