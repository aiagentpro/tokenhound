package corpus

import (
	"fmt"
	"math/rand/v2"
	"regexp"
	"strings"
)

// Decoy is one generated decoy value.
type Decoy struct {
	Value    string
	Kind     string
	Provider string // the provider a near-miss imitates, else empty
}

// placeholders are documentation stand-ins for keys.
var placeholders = []string{
	"sk-...",
	"sk-your-key-here",
	"<YOUR_API_KEY>",
	"your-api-key-here",
	"sk-proj-REPLACE_ME",
	"${API_KEY}",
	"$OPENAI_API_KEY",
	"xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx",
	"changeme",
	"<insert-token-here>",
	"sk-ant-...",
	"gsk_your_groq_key",
	"hf_xxxxxxxxxxxxxxxx",
	"AKIA_EXAMPLE_KEY_ID",
	"pplx-your-key",
	"xai-REPLACE",
	"REDACTED",
	"<redacted>",
	"dummy-token",
	"sk-or-v1-...",
}

// nearMiss is a provider prefix followed by a body that is too short for any
// real key of that provider.
type nearMiss struct {
	provider string
	prefix   string
	alphabet string
	min, max int
}

const (
	alnum    = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"
	lowerHex = "0123456789abcdef"
	lower    = "abcdefghijklmnopqrstuvwxyz"
)

var nearMisses = []nearMiss{
	{"openai", "sk-proj-", alnum, 6, 14},
	{"openai", "sk-", alnum, 8, 16},
	{"anthropic", "sk-ant-api03-", alnum, 8, 24},
	{"groq", "gsk_", alnum, 6, 16},
	{"aws", "AKIA", lower, 8, 12},
	{"huggingface", "hf_", alnum, 4, 12},
	{"xai", "xai-", alnum, 6, 14},
	{"perplexity", "pplx-", alnum, 4, 12},
	{"openrouter", "sk-or-v1-", lowerHex, 8, 20},
	{"pinecone", "pcsk_", alnum, 4, 10},
	{"replicate", "r8_", alnum, 4, 10},
	{"fireworks", "fw_", alnum, 3, 8},
	{"jina", "jina_", alnum, 6, 14},
	{"voyage", "pa-", alnum, 4, 10},
	{"langfuse", "sk-lf-", lowerHex, 6, 12},
	{"cerebras", "csk-", lower, 6, 12},
	{"google-gemini", "AIza", alnum, 8, 20},
	{"elevenlabs", "sk_", lowerHex, 6, 16},
	{"helicone", "sk-helicone-", alnum, 4, 10},
	{"together", "tgp_v1_", alnum, 4, 12},
}

// decoyGen produces decoys whose rendered line matches no TokenHound pattern,
// keyword-gated ones included: templates put decoys next to provider env names,
// so a decoy that fit a keyword-gated pattern would be a key, not a decoy.
type decoyGen struct {
	rng      *rand.Rand
	patterns []*regexp.Regexp // every registry pattern
}

// next draws a decoy for the template line text (with its {{decoy}} slot).
func (g *decoyGen) next(ask, lineText string) (Decoy, error) {
	for range 1000 {
		kind := ask
		if kind == "" {
			kind = decoyKinds[g.rng.IntN(len(decoyKinds))]
		}
		d := g.make(kind)
		if !g.matchesPattern(renderDecoy(lineText, d.Value)) {
			return d, nil
		}
	}
	return Decoy{}, fmt.Errorf("%w: no decoy keeps this line free of key patterns: %q", ErrTemplate, lineText)
}

// renderDecoy puts a decoy value into a template line the way renderFile does.
func renderDecoy(lineText, value string) string {
	return slotRe.ReplaceAllLiteralString(lineText, value)
}

func (g *decoyGen) make(kind string) Decoy {
	switch kind {
	case DecoyPlaceholder:
		return Decoy{Value: placeholders[g.rng.IntN(len(placeholders))], Kind: kind}
	case DecoyHash:
		n := []int{56, 96, 128}[g.rng.IntN(3)] // sha224, sha384, sha512: no key pattern has these lengths
		return Decoy{Value: g.str(lowerHex, n), Kind: kind}
	case DecoyUUID:
		s := g.str(lowerHex, 32)
		return Decoy{Value: s[:8] + "-" + s[8:12] + "-4" + s[13:16] + "-a" + s[17:20] + "-" + s[20:], Kind: kind}
	default:
		nm := nearMisses[g.rng.IntN(len(nearMisses))]
		n := nm.min + g.rng.IntN(nm.max-nm.min+1)
		return Decoy{Value: nm.prefix + g.str(nm.alphabet, n), Kind: DecoyNearMiss, Provider: nm.provider}
	}
}

func (g *decoyGen) str(alphabet string, n int) string {
	var b strings.Builder
	for range n {
		b.WriteByte(alphabet[g.rng.IntN(len(alphabet))])
	}
	return b.String()
}

func (g *decoyGen) matchesPattern(s string) bool {
	for _, re := range g.patterns {
		if re.MatchString(s) {
			return true
		}
	}
	return false
}
