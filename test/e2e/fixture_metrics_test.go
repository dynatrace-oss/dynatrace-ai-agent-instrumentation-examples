package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// genAIClientMetrics are the two core OTel GenAI client metrics the AI
// Observability app charts (cost and latency).
//
// Exported individually as well, because a demo can honestly emit one without the
// other: pydantic-ai emits token usage natively but no duration metric at all, so
// a direct-export run asserts genAIClientTokenUsageMetric alone.
const (
	genAIClientTokenUsageMetric        = "gen_ai.client.token.usage"
	genAIClientOperationDurationMetric = "gen_ai.client.operation.duration"
)

var genAIClientMetrics = []string{
	genAIClientTokenUsageMetric,
	genAIClientOperationDurationMetric,
}

// genAIAgentDurationMetrics are the GenAI agent and tool duration metrics. No
// instrumentation library emits them today, so they are derived from the
// corresponding spans by collector span_metrics connectors — only demos run
// through such a collector will have them.
//
// gen_ai.invoke_workflow.duration is deliberately NOT in this shared list: it
// only exists for frameworks that have a real workflow span, so demos that have
// one append it themselves rather than every collector demo being asserted
// against a metric it cannot honestly emit.
//
// The two are also exported individually, because a demo can honestly emit one
// without the other: an agent with no registered tools starts no execute_tool
// span, so it asserts genAIInvokeAgentDurationMetric alone rather than
// hardcoding the key a second time.
const (
	genAIInvokeAgentDurationMetric    = "gen_ai.invoke_agent.duration"
	genAIExecuteToolDurationMetric    = "gen_ai.execute_tool.duration"
	genAIInvokeWorkflowDurationMetric = "gen_ai.invoke_workflow.duration"
)

var genAIAgentDurationMetrics = []string{
	genAIInvokeAgentDurationMetric,
	genAIExecuteToolDurationMetric,
}

// metricSourcePPX is the dt.metrics.source of GenAI metrics that PPX (OpenPipeline)
// extracts from spans, as opposed to "opentelemetry" for SDK/collector-emitted ones.
const metricSourcePPX = "openpipeline:spans"

// pollMetricExists polls Dynatrace until the given OTel metric has at least one
// non-zero data point for the service, or the 5-minute timeout elapses. It
// returns whether the metric was found.
//
// Query errors (e.g. the metric key not yet ingested early in the run) are
// treated as retryable rather than fatal, so the check waits for the first data
// points. Isolation is time-based: OTLP metric data points do not carry
// test.run.id as a dimension, so the window is anchored at suiteStartTime to
// exclude earlier runs. Combined with a unique service.name this is sufficient
// for an existence check. Metrics are exported on a periodic reader interval, so
// the first data points can lag spans by up to ~60s — the budget absorbs that.
func pollMetricExists(t *testing.T, serviceName, metricKey string) bool {
	t.Helper()
	return pollMetricExistsFromSource(t, serviceName, metricKey, "", 5*time.Minute)
}

// pollMetricExistsFromSource is pollMetricExists that additionally requires
// dt.metrics.source == source when source is non-empty.
func pollMetricExistsFromSource(t *testing.T, serviceName, metricKey, source string, timeout time.Duration) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	from := fmt.Sprintf("%q", suiteStartTime.UTC().Format(time.RFC3339))
	dql := fmt.Sprintf(
		"timeseries val = sum(%s), by:{ service.name, dt.metrics.source }, from: %s\n"+
			"| filter service.name == %q\n",
		metricKey, from, serviceName,
	)
	if source != "" {
		dql += fmt.Sprintf("| filter dt.metrics.source == %q\n", source)
	}
	dql += "| filter arraySum(val) > 0"

	for {
		records, err := dtClient.Execute(ctx, dql)
		if err == nil && len(records) > 0 {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(15 * time.Second):
		}
	}
}

// auditSpanWithMetrics runs the span audit and additionally checks that each
// metric in metricKeys exists for serviceName, recording every result in the
// same report (written to test/e2e/reports/). A missing metric fails the test
// (via Errorf) but does not abort before the report is written, so the report
// always reflects the full outcome.
func auditSpanWithMetrics(t *testing.T, sdk, instrumentation string, p Profile, dql, serviceName string, metricKeys []string, note ...string) {
	t.Helper()
	auditSpanWithMetricsFromSource(t, sdk, instrumentation, p, dql, serviceName, metricKeys, "", note...)
}

// auditSpanWithMetricsFromSource is auditSpanWithMetrics that also requires
// dt.metrics.source == source (when non-empty), e.g. metricSourcePPX.
func auditSpanWithMetricsFromSource(t *testing.T, sdk, instrumentation string, p Profile, dql, serviceName string, metricKeys []string, source string, note ...string) {
	t.Helper()
	report, spanCount := buildSpanReport(t, sdk, instrumentation, p, dql, note...)

	for _, key := range metricKeys {
		status := "absent"
		if pollMetricExistsFromSource(t, serviceName, key, source, 5*time.Minute) {
			status = "present"
		} else {
			t.Errorf("metric %q not found for service %q within timeout", key, serviceName)
		}
		report.Metrics = append(report.Metrics, MetricResult{Metric: key, Status: status})
	}

	writeReport(t, report)
	logAuditResult(t, report, spanCount)
}

// auditSpanOptionalWithMetrics is like auditSpanWithMetrics but skips the
// (sub)test when no anchor span is found within the timeout instead of failing.
// Use for provider-specific audits where the provider may not have been
// selected in the current run.
func auditSpanOptionalWithMetrics(t *testing.T, sdk, instrumentation string, p Profile, dql, serviceName string, metricKeys []string, note ...string) {
	t.Helper()
	auditSpanOptionalWithMetricsFromSource(t, sdk, instrumentation, p, dql, serviceName, metricKeys, "", note...)
}

// auditSpanOptionalWithMetricsFromSource is auditSpanOptionalWithMetrics that
// also requires dt.metrics.source == source (when non-empty).
func auditSpanOptionalWithMetricsFromSource(t *testing.T, sdk, instrumentation string, p Profile, dql, serviceName string, metricKeys []string, source string, note ...string) {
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

	for _, key := range metricKeys {
		status := "absent"
		if pollMetricExistsFromSource(t, serviceName, key, source, 5*time.Minute) {
			status = "present"
		} else {
			t.Errorf("metric %q not found for service %q within timeout", key, serviceName)
		}
		report.Metrics = append(report.Metrics, MetricResult{Metric: key, Status: status})
	}

	writeReport(t, report)
	logAuditResult(t, report, len(spans))
}

// assertPPXDurationAndTokenMetrics checks that PPX extracted
// gen_ai.client.operation.duration and gen_ai.client.token.usage from the
// service's OneAgent spans (dt.metrics.source == "openpipeline:spans").
func assertPPXDurationAndTokenMetrics(t *testing.T, serviceName string) {
	t.Helper()
	assertPPXMetrics(t, serviceName, genAIClientOperationDurationMetric, genAIClientTokenUsageMetric)
}

// assertPPXDurationMetric is like assertPPXDurationAndTokenMetrics for samples
// whose OneAgent spans carry no token attributes.
func assertPPXDurationMetric(t *testing.T, serviceName string) {
	t.Helper()
	assertPPXMetrics(t, serviceName, genAIClientOperationDurationMetric)
}

// assertPPXMetrics polls each metric (source openpipeline:spans), fails the test
// for any that is missing, and records every result in the suite's existing
// span-audit report (named after serviceName: "<sdk>/<instrumentation>").
func assertPPXMetrics(t *testing.T, serviceName string, keys ...string) {
	t.Helper()
	var results []MetricResult
	for _, key := range keys {
		status := "absent"
		if pollMetricExistsFromSource(t, serviceName, key, metricSourcePPX, 5*time.Minute) {
			status = "present"
		} else {
			t.Errorf("metric %q with dt.metrics.source=%q not found for service %q within timeout", key, metricSourcePPX, serviceName)
		}
		results = append(results, MetricResult{Metric: key, Status: status})
	}
	appendMetricsToReport(t, serviceName, results)
}

// appendMetricsToReport adds metric results to the report written earlier by the
// span audit for serviceName and rewrites it.
func appendMetricsToReport(t *testing.T, serviceName string, results []MetricResult) {
	t.Helper()
	sdk, instrumentation, ok := strings.Cut(serviceName, "/")
	if !ok {
		t.Logf("warning: cannot derive report name from service %q", serviceName)
		return
	}
	path := filepath.Join(repoRoot(), "test", "e2e", "reports", sdk+"-"+instrumentation+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Logf("warning: read report %s: %v", path, err)
		return
	}
	var report SpanReport
	if err := json.Unmarshal(data, &report); err != nil {
		t.Logf("warning: parse report %s: %v", path, err)
		return
	}
	report.Metrics = append(report.Metrics, results...)
	writeReport(t, report)
}
