// Loaded with `node --require` so the OpenAI module is patched before app.js imports it.

// Emit OTel GenAI semantic-convention attributes (gen_ai.*) natively from OpenInference.
process.env.OPENINFERENCE_ENABLE_GENAI_SEMCONV ??= "true";

const { NodeSDK } = require("@opentelemetry/sdk-node");
const { resourceFromAttributes } = require("@opentelemetry/resources");
const { OTLPTraceExporter } = require("@opentelemetry/exporter-trace-otlp-proto");
const { OpenAIInstrumentation } = require("@arizeai/openinference-instrumentation-openai");

// The exporter reads OTEL_EXPORTER_OTLP_ENDPOINT (defaults to http://localhost:4318).
const sdk = new NodeSDK({
  resource: resourceFromAttributes({ "service.name": "openai/openinference-js" }),
  traceExporter: new OTLPTraceExporter(),
  instrumentations: [new OpenAIInstrumentation()],
});
sdk.start();

// Flush spans before the CLI process exits.
process.on("beforeExit", async () => {
  await sdk.shutdown();
});
