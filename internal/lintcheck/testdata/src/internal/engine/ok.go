// Package engine is the fixture package that may import every stage.
package engine

import (
	_ "github.com/aiagentpro/tokenhound/internal/decode"
	_ "github.com/aiagentpro/tokenhound/internal/detect"
	_ "github.com/aiagentpro/tokenhound/internal/enrich"
	_ "github.com/aiagentpro/tokenhound/internal/fixplan"
	_ "github.com/aiagentpro/tokenhound/internal/grade"
	_ "github.com/aiagentpro/tokenhound/internal/source"
	_ "github.com/aiagentpro/tokenhound/internal/suppress"
	_ "github.com/aiagentpro/tokenhound/internal/verify"
)

// Name exists so other fixtures can reference this package.
const Name = "engine"
