package warnx

// VIOLATION depguard infra-imports-only-model: only netx and gitx may import secret.
import _ "github.com/aiagentpro/tokenhound/internal/secret"
