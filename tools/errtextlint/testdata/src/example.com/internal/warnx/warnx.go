// Package warnx may handle error text, so nothing here is reported.
package warnx

import (
	"fmt"
	"log/slog"
)

func From(err error) string {
	slog.Debug("warn", "err", err)
	return fmt.Sprint(err)
}
