// Package verify is a fixture stage that may call Reveal.
package verify

import "github.com/aiagentpro/tokenhound/internal/secret"

// Use is allowed: verify needs the key to build a request.
func Use(s secret.Secret) int { return len(s.Reveal()) }
