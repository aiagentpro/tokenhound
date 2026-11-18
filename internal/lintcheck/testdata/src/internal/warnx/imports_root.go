package warnx

// VIOLATION depguard infra-imports-only-model and internal-uses-model-not-root:
// warnx imports the model package, never the root package.
import _ "github.com/aiagentpro/tokenhound/pkg/tokenhound"
