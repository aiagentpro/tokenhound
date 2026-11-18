// Package suppress is a fixture stage that leaks error text.
package suppress

import (
	"log/slog"
	"net/url"

	"github.com/aiagentpro/tokenhound/pkg/model"
)

// Warn puts foreign error text into a warning and a log attribute.
func Warn(err error, uerr *url.Error) model.Warning {
	slog.Warn("scan", slog.String("err", err.Error()))       // VIOLATION forbidigo AD-3 errtext
	slog.Warn("scan", slog.String("err", uerr.Error()))      // VIOLATION forbidigo AD-3 errtext
	return model.Warning{Code: "x", DetailCode: err.Error()} // VIOLATION forbidigo AD-3 errtext
}
