// Package detect is a fixture stage that imports another stage.
package detect

// VIOLATION depguard stage-detect: stages never import each other.
import "github.com/aiagentpro/tokenhound/internal/verify"

var _ = verify.Use
