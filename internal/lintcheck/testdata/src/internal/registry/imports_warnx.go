// Package registry is a fixture that imports a non-model package.
package registry

// VIOLATION depguard registry-imports-model-and-data.
import _ "github.com/aiagentpro/tokenhound/internal/warnx"
