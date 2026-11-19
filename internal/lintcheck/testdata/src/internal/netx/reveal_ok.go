package netx

import "github.com/aiagentpro/tokenhound/internal/secret"

// RevealOK is allowed in netx.
func RevealOK(s secret.Secret) int { return len(s.Reveal()) }
