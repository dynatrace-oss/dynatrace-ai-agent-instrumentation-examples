import os

from openinference.instrumentation.pydantic_ai import OpenInferenceSpanProcessor
from opentelemetry import trace
from opentelemetry.exporter.otlp.proto.http.trace_exporter import OTLPSpanExporter
from opentelemetry.sdk.resources import (
    OTELResourceDetector,
    OsResourceDetector,
    ProcessResourceDetector,
    Resource,
    get_aggregated_resources,
)
from opentelemetry.sdk.trace import TracerProvider
from opentelemetry.sdk.trace.export import ConsoleSpanExporter, SimpleSpanProcessor
from opentelemetry.semconv.attributes import service_attributes
from pydantic_ai import Agent, InstrumentationSettings

SERVICE_NAME = "pydantic-ai/openinference"
MODEL_ID: str = os.environ.get("BEDROCK_MODEL_ID", "us.anthropic.claude-haiku-4-5-20251001-v1:0")

# OTLP endpoint is read from OTEL_EXPORTER_OTLP_ENDPOINT (defaults to http://localhost:4318).
resource = get_aggregated_resources(
    detectors=[OTELResourceDetector(), ProcessResourceDetector(), OsResourceDetector()],
    initial_resource=Resource.create({service_attributes.SERVICE_NAME: SERVICE_NAME}),
)
tracer_provider = TracerProvider(resource=resource)
# Adds OpenInference attributes (openinference.span.kind, llm.*, input/output.value) to
# pydantic-ai's own gen_ai.* spans. Must be registered before the exporting processors.
tracer_provider.add_span_processor(OpenInferenceSpanProcessor())
tracer_provider.add_span_processor(SimpleSpanProcessor(OTLPSpanExporter()))
tracer_provider.add_span_processor(SimpleSpanProcessor(ConsoleSpanExporter()))
trace.set_tracer_provider(tracer_provider)

# version=2 emits gen_ai.input/output.messages and gen_ai.system_instructions as span
# attributes; include_content keeps the prompt text for the AI Observability app.
Agent.instrument_all(
    InstrumentationSettings(tracer_provider=tracer_provider, include_content=True, version=2)
)


def get_weather(city: str) -> str:
    """Return the current weather for a city."""
    return f"It is sunny and 22 degrees Celsius in {city}."


def build_agent() -> Agent:
    if os.environ.get("PYDANTIC_AI_TEST_MODEL"):
        # Offline mode for checking the emitted attributes without cloud credentials.
        from pydantic_ai.models.test import TestModel

        model = TestModel()
    else:
        from pydantic_ai.models.bedrock import BedrockConverseModel
        from pydantic_ai.providers.bedrock import BedrockProvider

        # Calls Claude on AWS Bedrock with the standard AWS credential chain.
        provider = BedrockProvider(region_name=os.environ.get("AWS_DEFAULT_REGION", "us-east-1"))
        model = BedrockConverseModel(MODEL_ID, provider=provider)
    return Agent(
        model,
        name="weather_poet",
        system_prompt="You are a haiku poet. Use the weather tool, then answer with one haiku.",
        tools=[get_weather],
    )


if __name__ == "__main__":
    topic = os.environ.get("TOPIC", "Vienna")
    result = build_agent().run_sync(f"Write a haiku about today's weather in {topic}.")
    print(result.output)
    tracer_provider.shutdown()
