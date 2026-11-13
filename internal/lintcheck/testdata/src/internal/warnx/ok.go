// Package warnx is the fixture package that may read error text.
package warnx

import tokenhound "github.com/aiagentpro/tokenhound"

// From is allowed to inspect error text.
func From(err error) tokenhound.Warning {
	return tokenhound.Warning{Code: "x", DetailCode: err.Error()[:0]}
}
