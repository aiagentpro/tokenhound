// Package registry is a fixture that imports a non-model package.
package registry

// VIOLATION depguard infra-imports-only-model.
import _ "github.com/aiagentpro/tokenhound/internal/warnx"
