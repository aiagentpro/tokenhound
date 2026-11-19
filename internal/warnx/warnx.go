package warnx

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/aiagentpro/tokenhound/pkg/model"
)

// Detail codes. A detail code says why, in a fixed vocabulary, so no error text is
// needed.
const (
	// DetailDeadlineExceeded: a deadline or network timeout expired.
	DetailDeadlineExceeded = "deadline_exceeded"
	// DetailCanceled: the operation was canceled.
	DetailCanceled = "canceled"
	// DetailNotFound: a file or object does not exist.
	DetailNotFound = "not_found"
	// DetailPermissionDenied: access was refused.
	DetailPermissionDenied = "permission_denied"
	// DetailNetworkError: a network or URL operation failed.
	DetailNetworkError = "network_error"
	// DetailParseError: JSON or number syntax was invalid.
	DetailParseError = "parse_error"
	// DetailUnclassified: no other detail code applies.
	DetailUnclassified = "unclassified"
)

// detailRE is the detail_code pattern of docs/schema/report.v1.json (non-empty form).
var detailRE = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// Error is an error that already knows its warning. Wrap it further with %w as
// needed; From finds it with errors.As. Its text holds only the code and location.
type Error struct {
	code     string
	location string
	detail   string
	err      error
}

// Error returns the code and location only, never the wrapped error's text.
func (e *Error) Error() string {
	if e.location == "" {
		return "warning " + e.code
	}
	return "warning " + e.code + " at " + e.location
}

// Unwrap returns the wrapped error.
func (e *Error) Unwrap() error { return e.err }

// New returns an error that From turns into a Warning with code and location. The
// detail code is classified from err. Location is sanitised: URLs lose userinfo,
// query and fragment.
func New(code, location string, err error) error {
	return &Error{code: code, location: sanitize(location), err: err}
}

// WithDetail is New with an explicit detail code, which must match
// ^[a-z][a-z0-9_]*$; otherwise the detail is classified from err.
func WithDetail(code, location, detailCode string, err error) error {
	return &Error{code: code, location: sanitize(location), detail: detailCode, err: err}
}

// From turns err into a Warning without reading any error text. A warnx error found
// anywhere in the chain gives its code and location; else an error with a
// WarningCode() method that returns a documented code gives that code; any other
// error gives internal_error with no location. Unknown codes become internal_error.
// From(nil) is the zero Warning.
func From(err error) model.Warning {
	if err == nil {
		return model.Warning{}
	}
	var we *Error
	if !errors.As(err, &we) {
		// An error that names its own warning code (netx: a request a benchmark build
		// refused) keeps it when the code is documented.
		var coded interface{ WarningCode() string }
		if errors.As(err, &coded) {
			if code := coded.WarningCode(); code != "" && slices.Contains(model.WarningCodes(), code) {
				return model.Warning{Code: code}
			}
		}
		return model.Warning{Code: model.CodeInternalError, DetailCode: classify(err)}
	}
	code := we.code
	if !slices.Contains(model.WarningCodes(), code) {
		code = model.CodeInternalError
	}
	detail := we.detail
	if !detailRE.MatchString(detail) {
		detail = classify(we.err)
	}
	return model.Warning{Code: code, Location: we.location, DetailCode: detail}
}

// classify maps an error chain to a detail code using errors.Is and errors.As only.
func classify(err error) string {
	if err == nil {
		return ""
	}
	var (
		timeout interface{ Timeout() bool }
		syntax  *json.SyntaxError
		netErr  net.Error
	)
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded),
		errors.As(err, &timeout) && timeout.Timeout():
		return DetailDeadlineExceeded
	case errors.Is(err, context.Canceled):
		return DetailCanceled
	case errors.Is(err, fs.ErrNotExist):
		return DetailNotFound
	case errors.Is(err, fs.ErrPermission):
		return DetailPermissionDenied
	case errors.As(err, &syntax), errors.Is(err, strconv.ErrSyntax), errors.Is(err, strconv.ErrRange):
		return DetailParseError
	case errors.As(err, &netErr):
		return DetailNetworkError
	}
	return DetailUnclassified
}

// sanitize reduces a URL location to scheme://host[:port]: userinfo, path, query and
// fragment can all carry credentials (webhook paths, /bot<token>/). A location that
// looks like a URL but does not parse is dropped. Other locations are kept.
func sanitize(location string) string {
	if !strings.Contains(location, "://") {
		return location
	}
	u, err := url.Parse(location)
	if err != nil {
		return ""
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host}).String()
}
