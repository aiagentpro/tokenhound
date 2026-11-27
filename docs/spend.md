# Spend registry and dollars at risk

TokenHound prices every finding in dollars at risk per day from `registry/spend/<provider>.yaml`,
one file per provider, validated by `registry/schema/spend.json` and embedded in the binary.
`tokenhound providers --spend` lists every tier (`--format json` for machines).

## Unconfirmed figures

All prices, rate limits and tier names in `registry/spend/` were written from public knowledge
on 2026-11-13 (the `as_of` date in each file) and have NOT been confirmed against the live
pricing pages named in each file's `source_url`. Treat every dollar figure as an order-of-magnitude
estimate until a maintainer confirms the file and advances `as_of`. Each file says so in its
header comment, and every Report shows the date in `dollars_method.spend_as_of`.

| Provider | Kind | Default tier | Source (unconfirmed) |
|----------|------|--------------|----------------------|
| anthropic | metered | tier-2 | https://www.anthropic.com/pricing |
| aws | metered | default | https://aws.amazon.com/bedrock/pricing/ |
| azure-openai | metered | standard | https://azure.microsoft.com/pricing/details/cognitive-services/openai-service/ |
| cerebras | metered | free | https://www.cerebras.ai/pricing |
| cohere | metered | production | https://cohere.com/pricing |
| deepseek | metered | default | https://api-docs.deepseek.com/quick_start/pricing |
| elevenlabs | metered | creator | https://elevenlabs.io/pricing/api |
| fireworks | metered | tier-1 | https://fireworks.ai/pricing |
| google-gemini | metered | tier-1 | https://ai.google.dev/gemini-api/docs/pricing |
| google-vertex | metered | default | https://cloud.google.com/vertex-ai/generative-ai/pricing |
| groq | metered | developer | https://groq.com/pricing |
| helicone | data-access | default | https://www.helicone.ai/pricing |
| huggingface | metered | default | https://huggingface.co/pricing |
| jina | metered | paid | https://jina.ai/embeddings |
| langfuse | data-access | default | https://langfuse.com/pricing |
| langsmith | data-access | default | https://www.langchain.com/pricing |
| mistral | metered | tier-1 | https://mistral.ai/pricing#api-pricing |
| openai | metered | tier-2 | https://openai.com/api/pricing/ |
| openrouter | metered | default | https://openrouter.ai/models |
| perplexity | metered | tier-1 | https://docs.perplexity.ai/guides/pricing |
| pinecone | data-access | default | https://www.pinecone.io/pricing/ |
| replicate | metered | default | https://replicate.com/pricing |
| stability | metered | default | https://platform.stability.ai/pricing |
| together | metered | tier-1 | https://www.together.ai/pricing |
| voyage | metered | tier-1 | https://docs.voyageai.com/docs/pricing |
| xai | metered | tier-1 | https://docs.x.ai/docs/models |

## File format

- `provider`, `as_of` (YYYY-MM-DD), `source_url`, `default_tier` and `tiers[]` are required.
- A tier has `id`, `name`, `limit_per_min`, `limit_unit` (`tokens` or `requests`), `model` (the most
  expensive model the tier reaches), `unit_price_usd` and an optional `spend_cap_usd_per_day`.
- `unit_price_usd` is money with at most two decimals, so a token price is written per large unit.
  `price_unit_size` says how many limit units the price buys (default 1; `1000000` for a price per
  1M tokens). The schema checks two decimals with an exact decimal check; the loader reads the
  written text into integer cents and never uses a float for spend maths.
- `spend_kind: data-access` marks providers with no metered model spend (observability, vector
  stores). They need `data_access_note` documenting the zero-dollar method and price at 0.00.
- Every provider id has exactly one spend file with the same file name; CI fails otherwise.

## How enrich prices a finding

```
dollars_at_risk_per_day = min(limit_per_min x unit_price_usd / price_unit_size x 1440, spend_cap_usd_per_day)
```

Computed in integer cents and rounded half away from zero to two decimals.

- **Tier.** If `verify_evidence.tier` names a registry tier (id or name, case and separators
  ignored) the tier is `verified`. Otherwise the provider `default_tier` is used and
  `dollars_method.assumed` is `true`.
- **Limit.** A per-minute limit in `verify_evidence.limits` wins over the tier default: the first key
  (sorted) that contains `limit` and the tier's unit word (`token` or `request`), not `remaining`
  or `reset`, with a positive integer value. `dollars_method.limit_source` says which was used.
- **Live** findings get `dollars_at_risk_per_day`, plus `tier`, `scopes` and `org` from the evidence
  (`tier` falls back to the default tier id).
- **Dead** findings get `dollars_at_risk_per_day: 0`.
- **Unverified** findings (not verified, unknown, rate limited) get
  `potential_dollars_at_risk_per_day` from the default tier and no `dollars_at_risk_per_day`.
- **Data-access** providers price at 0.00 for every status.
- Suppressed findings and providers without a spend file are not priced.
- **Account tokens are not priced.** A Claude Code OAuth token (`anthropic.oauth-token`) or a
  Claude session key (`anthropic.session-key`) belongs to a Claude subscription or a browser
  session, which have no metered API billing, so their registry patterns set `unpriced: true`.
  They get no `dollars_at_risk_per_day`, no `potential_dollars_at_risk_per_day` and no
  `dollars_method`, like a finding of a provider without a spend file, and add nothing to totals
  or cards. OpenAI `sk-None-` keys are ordinary metered OpenAI keys and are priced.

`dollars_method` lists `formula`, `tier`, `tier_source`, `assumed`, `limit_per_min`, `limit_source`,
`limit_unit`, `unit_price_usd`, `price_unit_size`, `model`, `cap_usd_per_day` and `spend_as_of`.
