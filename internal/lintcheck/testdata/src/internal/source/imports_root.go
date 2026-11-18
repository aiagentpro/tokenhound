package source

// VIOLATION depguard internal-uses-model-not-root: internal packages import the model
// package, never the root package.
import _ "github.com/aiagentpro/tokenhound/pkg/tokenhound"
