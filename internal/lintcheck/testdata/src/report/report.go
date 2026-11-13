// Package report is a fixture reporter.
package report

import (
	"strings"

	tokenhound "github.com/aiagentpro/tokenhound"
	"github.com/aiagentpro/tokenhound/internal/netx"
	"github.com/aiagentpro/tokenhound/internal/warnx" // VIOLATION depguard report-imports
	"github.com/aiagentpro/tokenhound/model"
)

var (
	_ tokenhound.Warning
	_ model.Warning
	_ = netx.Client
	_ = warnx.From
	_ = strings.TrimSpace
)
