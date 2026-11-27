# Verification

TokenHound checks a key with one read-only request to the provider that issued it, and
labels the finding `live`, `dead`, `unknown` or `rate-limited`. It never calls a
generation endpoint, never revokes a key and never writes anything about verification
to disk. `--no-verify`, `verify: false` or `TOKENHOUND_VERIFY=false` turns it off: the
run makes no network call and every finding is `not-verified` (`status_reason`
`suppressed` or `unpaired` where those apply, otherwise `verification_off`). `--verify`
turns it back on for one run, over `verify: false` and `TOKENHOUND_VERIFY=false`.

## How a call is made

- The request is built only from the provider's registry `verify` block (a pattern's
  own block replaces the provider's) plus an auth scheme: method, URL, static headers.
  The method is GET or HEAD, or POST only when the block says `read_only: true`. No
  request ever carries a body.
- It goes through `internal/netx` with purpose `verify`: HTTPS only, hosts on the
  allowlist only (the hosts of every verify block, plus valid `network.allow_hosts`
  entries), and redirects are never followed.
- Skips make no call. The reason is, in order: `suppressed`, `unpaired`,
  `no_verify_spec` (no verify block for the provider or pattern; only the live adapter
  reports it, with verification off the reason is `verification_off`).
- A templated host (Azure OpenAI) is filled from the paired credential part. A value
  that is not one lowercase DNS label gives `unknown` / `unexpected_response` and no
  call.

## Results

| Response | status | status_reason | verified |
|----------|--------|---------------|----------|
| status in `live_when` | `live` | | true |
| status in `dead_when` | `dead` | | true |
| any other status | `unknown` | `unexpected_response` | false |
| redirect | `unknown` | `redirect` | false |
| no answer within the timeout (default 10 s, `verify.timeout`) | `unknown` | `timeout` | false |
| any other network failure | `unknown` | `network_error` | false |
| 429 after 3 retries | `rate-limited` | `rate_limited` | false |
| not finished at the run's verify deadline (`VerifyOptions.Deadline`; the agent hook uses 3 s) | `unknown` | `deadline` | false |

A 429 is retried at most 3 times (4 requests in all) after a wait of 500 ms, 1 s and
2 s, or the `Retry-After` seconds when the response gives them; no wait is longer than
30 s. Calls to one provider pass a token bucket from `verify.rate` (default 2 per
second, burst 2); a run has at most `verify.max_concurrency` calls in flight (default
8). One call is made per finding id: the result is cached in memory for the run, and
concurrent sightings of the same key share it.

## Evidence

On a live response, `verify.extract` names JSON paths (dot paths with array indexes,
for example `$.data.items[0].name`) and header names. The Report keeps strings only
(limits are stringified), each capped at 128 characters. A value that contains any
part of the key (a part of 4 or more characters, or any 11 characters of it) is
dropped. Raw bodies and headers never reach the Report.

## Auth schemes

| Scheme | What is sent |
|--------|--------------|
| `bearer` | `Authorization: Bearer <key>` |
| `header` | the key in the header named by `auth.name` |
| `query` | the key in the query parameter named by `auth.name` |
| `basic` | HTTP Basic with the key as the user name and an empty password |
| `azure-key` | the key in the `api-key` header |
| `gcp-key` | the key in the `x-goog-api-key` header |
| `aws-sigv4` | AWS Signature Version 4 (standard library HMAC-SHA256): GET, empty payload hash, signed headers `host` and `x-amz-date`; service and region come from a host of the form `<service>.<region>.amazonaws.com`; the access key id and secret come from the credential parts `access_key_id` and `secret_access_key` |

An unknown scheme, or `header` or `query` without a name, gives `unknown` /
`unexpected_response` and no call.

## Endpoints

Every endpoint, dead status code and header name below is chosen from provider
documentation and is **unconfirmed against the live services**: a provider may answer
differently (for example 403 instead of 401 for a revoked key), which shows up as
`unknown` / `unexpected_response`, never as a wrong `live` or `dead`.

| Provider (pattern) | Call | Auth | Live | Dead |
|--------------------|------|------|------|------|
| anthropic | GET `https://api.anthropic.com/v1/models`, header `anthropic-version` | header `x-api-key` | 200 | 401 |
| anthropic (admin-key) | GET `https://api.anthropic.com/v1/organizations/me`, header `anthropic-version` | header `x-api-key` | 200 | 401 |
| anthropic (oauth-token, session-key) | none: `detect_only`, findings are `not-verified` / `no_verify_spec` | - | - | - |
| aws (access key pair) | GET `https://bedrock.us-east-1.amazonaws.com/foundation-models` | `aws-sigv4` | 200 | 403 |
| aws (bedrock-api-key) | GET `https://bedrock.us-east-1.amazonaws.com/foundation-models` | `bearer` | 200 | 401, 403 |
| azure-openai | GET `https://<resource>.openai.azure.com/openai/models?api-version=2024-10-21` | `azure-key` | 200 | 401, 403 |
| cohere | GET `https://api.cohere.com/v1/models` | `bearer` | 200 | 401 |
| deepseek | GET `https://api.deepseek.com/models` | `bearer` | 200 | 401 |
| google-gemini | GET `https://generativelanguage.googleapis.com/v1beta/models` | `gcp-key` | 200 | 400, 403 |
| google-vertex | GET `https://aiplatform.googleapis.com/v1beta1/publishers/google/models` | `gcp-key` | 200 | 400, 401, 403 |
| groq | GET `https://api.groq.com/openai/v1/models` | `bearer` | 200 | 401 |
| huggingface | GET `https://huggingface.co/api/whoami-v2` | `bearer` | 200 | 401 |
| mistral | GET `https://api.mistral.ai/v1/models` | `bearer` | 200 | 401 |
| openai (every pattern, including none-key) | GET `https://api.openai.com/v1/models`; evidence: org from header `openai-organization` | `bearer` | 200 | 401 |
| openrouter | GET `https://openrouter.ai/api/v1/key` | `bearer` | 200 | 401 |
| perplexity | GET `https://api.perplexity.ai/models` | `bearer` | 200 | 401 |
| xai | GET `https://api.x.ai/v1/models` | `bearer` | 200 | 400, 401, 403 |

The other twelve providers (Together AI, Fireworks AI, Replicate, ElevenLabs, Stability
AI, Voyage AI, Jina AI, Pinecone, LangSmith, Langfuse, Helicone, Cerebras) have no
verify block until Epic 5, so their findings are `not-verified` / `no_verify_spec`.

The Report describes the method per provider: `providers.<id>.verify_host` and
`verify_note` (for example `read-only GET call to api.openai.com (models)`).

## Benchmark build

A binary built with `-tags benchmark` answers verify requests from a ground truth file
instead of the providers and never dials. Release binaries never contain it. See
[benchmark.md](benchmark.md).
