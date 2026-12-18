package e2e

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// GenAI events are records that OpenPipeline extracts from spans carrying
// gen_ai.input.messages into the dedicated genai.events config scope (bucket
// default_gen_ai). The extraction copies every span attribute onto the record
// and stamps a few constant fields.
const (
	genAIEventType      = "genai.prompt"
	genAIEventProvider  = "dynatrace.genai"
	genAIEventSource    = "data_extraction"
	genAIEventBucket    = "default_gen_ai"
	genAIEventsPipeline = "genai.events:default"
)

// genAIEventsFetch is the DQL fetch statement for the event records.
// Override with E2E_GENAI_EVENTS_FETCH if the records are served from another
// table than bizevents.
func genAIEventsFetch() string {
	return envOr("E2E_GENAI_EVENTS_FETCH", `fetch bizevents, bucket:{"`+genAIEventBucket+`"}, from: now()-30m`)
}

// TestGenAIEventsExtraction checks that OpenPipeline extracts a genai.prompt
// event from an OpenInference GenAI span that carries prompt content.
//
// It requires the genai.events feature flags on the tenant under test; without
// them no records are produced and the test times out.
func TestGenAIEventsExtraction(t *testing.T) {
	const service = "openai/openinference"
	startCLIApp(t, service)

	// Anchor span: the span the event must have been extracted from.
	span := pollAnchorSpan(t, `fetch spans, from: now()-10m
| filter service.name == "`+service+`"
| filter isNotNull(gen_ai.input.messages)
| filter isNull(span.status_code) or span.status_code != "error"
| sort timestamp desc
| limit 1`)

	event := pollGenAIEvent(t, service, fmt.Sprint(span["span.id"]))
	assertGenAIEvent(t, event, span)
}

// pollAnchorSpan waits for a span matching dql (run-scoped) and returns it.
func pollAnchorSpan(t *testing.T, dql string) map[string]interface{} {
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
	return records[0]
}

// pollGenAIEvent waits for the genai.prompt event extracted from the span with
// the given span.id and returns it. Fails the test if none shows up in time.
func pollGenAIEvent(t *testing.T, service, spanID string) map[string]interface{} {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	// test.run.id is a span resource attribute and is copied onto the event.
	// span.id is a uid on events, so it must be compared via toUid.
	dql := fmt.Sprintf(
		"%s\n| filter event.type == %q\n| filter service.name == %q\n| filter test.run.id == %q\n| filter span.id == toUid(%q)\n| fieldsAdd bucket = dt.system.bucket\n| limit 1",
		genAIEventsFetch(), genAIEventType, service, testRunID, spanID,
	)

	var lastErr error
	for {
		records, err := dtClient.Execute(ctx, dql)
		if err == nil && len(records) > 0 {
			return records[0]
		}
		if err != nil {
			// A missing token scope never resolves by waiting.
			if strings.Contains(err.Error(), "NOT_AUTHORIZED_FOR_TABLE") {
				t.Fatalf("DT_API_TOKEN lacks the storage:bizevents:read scope needed to query GenAI events: %v", err)
			}
			lastErr = err
		}
		select {
		case <-ctx.Done():
			logGenAIEventDiagnostics(t, service)
			t.Fatalf("no %s event extracted for span %s of %q (are the genai.events feature flags enabled on this tenant?); last query error: %v",
				genAIEventType, spanID, service, lastErr)
		case <-time.After(15 * time.Second):
		}
	}
}

// logGenAIEventDiagnostics logs how many genai.prompt events exist for the
// service with progressively fewer filters, to tell "flags off / no access to the
// bucket" apart from "events exist but the test's filters miss them".
func logGenAIEventDiagnostics(t *testing.T, service string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	base := fmt.Sprintf("| filter event.type == %q\n| filter service.name == %q\n", genAIEventType, service)
	queries := map[string]string{
		"service, bucket":           genAIEventsFetch() + "\n" + base + "| summarize c = count()",
		"service, any bucket":       `fetch bizevents, from: now()-30m` + "\n" + base + "| summarize c = count()",
		"service, bucket, this run": genAIEventsFetch() + "\n" + base + fmt.Sprintf("| filter test.run.id == %q\n| summarize c = count()", testRunID),
		"any service, bucket, 30m":  genAIEventsFetch() + "\n" + fmt.Sprintf("| filter event.type == %q\n| summarize c = count()", genAIEventType),
	}
	for name, dql := range queries {
		records, err := dtClient.Execute(ctx, dql)
		t.Logf("diagnostic %-26s records=%v err=%v", name, records, err)
	}
}

// assertGenAIEvent verifies the constant fields written by the extraction and
// that the span's content attributes were carried over.
func assertGenAIEvent(t *testing.T, event, span map[string]interface{}) {
	t.Helper()

	want := map[string]string{
		"event.type":             genAIEventType,
		"event.provider":         genAIEventProvider,
		"dt.openpipeline.source": genAIEventSource,
		"bucket":                 genAIEventBucket, // dt.system.bucket, added by the query
		"service.name":           fmt.Sprint(span["service.name"]),
	}
	for field, expected := range want {
		if got := fmt.Sprint(event[field]); got != expected {
			t.Errorf("event field %s = %q, want %q", field, got, expected)
		}
	}

	if pipelines := fmt.Sprint(event["dt.openpipeline.pipelines"]); !strings.Contains(pipelines, genAIEventsPipeline) {
		t.Errorf("event dt.openpipeline.pipelines = %q, want it to contain %q", pipelines, genAIEventsPipeline)
	}

	// Unlike a BizEvent, the record has no event.kind.
	if v, ok := event["event.kind"]; ok && v != nil {
		t.Errorf("event.kind = %v, want it absent", v)
	}

	// Span attributes are copied onto the record (INCLUDE_ALL).
	for _, field := range []string{"gen_ai.input.messages", "trace.id", "span.id"} {
		if event[field] == nil {
			t.Errorf("event is missing span attribute %s", field)
		}
	}
	if span["gen_ai.input.messages"] != nil && fmt.Sprint(span["gen_ai.input.messages"]) != fmt.Sprint(event["gen_ai.input.messages"]) {
		t.Errorf("event gen_ai.input.messages differs from its source span")
	}
}
