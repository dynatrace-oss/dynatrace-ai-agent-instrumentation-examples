const { randomUUID } = require("node:crypto");
const { context } = require("@opentelemetry/api");
const { setSession } = require("@arizeai/openinference-core");
const { OpenAI, AzureOpenAI } = require("openai");

const MODEL = process.env.MODEL || "gpt-4o";

function createClient() {
  if (process.env.OPENAI_API_VERSION) {
    return new AzureOpenAI({
      endpoint: process.env.OPENAI_API_BASE,
      apiKey: process.env.OPENAI_API_KEY,
      apiVersion: process.env.OPENAI_API_VERSION,
    });
  }
  return new OpenAI({
    baseURL: process.env.OPENAI_API_BASE || undefined,
    apiKey: process.env.OPENAI_API_KEY,
  });
}

async function main() {
  const client = createClient();
  // session.id becomes gen_ai.conversation.id on every span in this context.
  await context.with(setSession(context.active(), { sessionId: randomUUID() }), async () => {
    const stream = await client.chat.completions.create({
      model: MODEL,
      messages: [
        { role: "system", content: "You are a haiku poet." },
        { role: "user", content: "Write a haiku." },
      ],
      max_completion_tokens: 2000,
      stream: true,
      stream_options: { include_usage: true },
      temperature: 1.0,
    });
    for await (const chunk of stream) {
      const content = chunk.choices?.[0]?.delta?.content;
      if (content) process.stdout.write(content);
    }
    process.stdout.write("\n");
  });
}

main().catch((err) => {
  console.error(err);
  process.exitCode = 1;
});
