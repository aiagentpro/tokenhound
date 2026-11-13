package gitx

import "github.com/aiagentpro/tokenhound/internal/secret"

// RevealOK is allowed in gitx.
func RevealOK(s secret.Secret) int { return len(s.Reveal()) }
