// Package cli is a fixture front door that imports a stage directly.
package cli

// VIOLATION depguard only-engine-imports-stages.
import "github.com/aiagentpro/tokenhound/internal/grade"

var _ = grade.Fetch

// Name exists so other fixtures can reference this package.
const Name = "cli"
