// Package warnx is the fixture package that may read error text.
package warnx

import "github.com/aiagentpro/tokenhound/pkg/model"

// From is allowed to inspect error text and to import the model package.
func From(err error) model.Warning {
	return model.Warning{Code: "x", DetailCode: err.Error()[:0]}
}
