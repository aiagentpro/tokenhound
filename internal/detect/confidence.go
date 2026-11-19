package detect

import "github.com/aiagentpro/tokenhound/pkg/model"

// Confidence levels as integers: the rule table of docs/detection.md adds and clamps
// them.
const (
	levelLow    = 1
	levelMedium = 2
	levelHigh   = 3
)

func level(c model.Confidence) int {
	switch c {
	case model.ConfidenceHigh:
		return levelHigh
	case model.ConfidenceMedium:
		return levelMedium
	case model.ConfidenceLow:
		return levelLow
	}
	return 0
}

func fromLevel(l int) model.Confidence {
	switch {
	case l >= levelHigh:
		return model.ConfidenceHigh
	case l == levelMedium:
		return model.ConfidenceMedium
	}
	return model.ConfidenceLow
}

// patternConfidence is the rule table for a provider pattern: the declared
// confidence, +1 with keyword context, -1 when found in decoded content by a pattern
// without a literal prefix, clamped to [low, high]. The entropy minimum is a gate
// only (see Detect).
func patternConfidence(declared model.Confidence, keyword, decodedNoPrefix bool) model.Confidence {
	l := level(declared)
	if keyword {
		l++
	}
	if decodedNoPrefix {
		l--
	}
	return fromLevel(min(max(l, levelLow), levelHigh))
}

// genericConfidence is the rule table for the generic entropy detector: low, +1 when
// the value's entropy is at least genericHighEntropy, -1 when found in decoded
// content, clamped to [low, medium]. Keyword context is required by its regex, so it
// adds nothing.
func genericConfidence(entropy float64, decoded bool) model.Confidence {
	l := levelLow
	if entropy >= genericHighEntropy {
		l++
	}
	if decoded {
		l--
	}
	return fromLevel(min(max(l, levelLow), levelMedium))
}
