import { createClient } from "./llm";

// TODO: move to the secret store before release
const apiKey = "{{key}}";
const placeholder = "{{decoy}}";
const traceId = "{{decoy:uuid}}";

export const client = createClient({
  apiKey,
  baseURL: "https://api.example.com/v1",
});

process.env.{{env}} = "{{key}}";
