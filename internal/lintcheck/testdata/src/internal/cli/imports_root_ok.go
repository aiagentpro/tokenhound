package cli

// ALLOWED: internal/cli is a front door and calls the public root package (no hit
// expected).
import _ "github.com/aiagentpro/tokenhound/pkg/tokenhound"
