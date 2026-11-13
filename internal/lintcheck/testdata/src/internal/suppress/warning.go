// Package suppress is a fixture stage that leaks error text.
package suppress

import (
	"log/slog"
	"net/url"

	tokenhound "github.com/aiagentpro/tokenhound"
)

// Warn puts foreign error text into a warning and a log attribute.
func Warn(err error, uerr *url.Error) tokenhound.Warning {
	slog.Warn("scan", slog.String("err", err.Error()))            // VIOLATION forbidigo AD-3 errtext
	slog.Warn("scan", slog.String("err", uerr.Error()))           // VIOLATION forbidigo AD-3 errtext
	return tokenhound.Warning{Code: "x", DetailCode: err.Error()} // VIOLATION forbidigo AD-3 errtext
}
