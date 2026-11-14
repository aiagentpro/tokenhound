package detect

import "github.com/aiagentpro/tokenhound/internal/secret"

// RevealOK is allowed in detect.
func RevealOK(s secret.Secret) int { return len(s.Reveal()) }
