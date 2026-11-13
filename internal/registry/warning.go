package registry

// Warning codes and detail codes. Warnings carry codes and a location only (AD-3): no
// error text and no file content. Story 1.4 maps them into the report model.
const (
	// CodeEntrySkipped marks a registry file that was skipped while the rest of the
	// snapshot loaded.
	CodeEntrySkipped = "registry_entry_skipped"

	// DetailUnknownAuthScheme: the file names a verify auth scheme this binary does
	// not implement.
	DetailUnknownAuthScheme = "unknown_auth_scheme"
)

// Warning is a non-fatal loader finding in the AD-3 shape {code, location,
// detail_code}.
type Warning struct {
	Code       string `json:"code"`
	Location   string `json:"location"`
	DetailCode string `json:"detail_code"`
}

// AuthSchemes are the verify auth schemes this binary implements. A provider file
// naming any other scheme is skipped with a warning instead of failing the load, so
// an older binary can read a newer snapshot.
var authSchemes = knownSet("bearer", "header", "query", "basic", "aws-sigv4", "azure-key", "gcp-key")

// AuthSchemes returns the implemented verify auth schemes, sorted.
func AuthSchemes() []string { return authSchemes.sorted() }

type stringSet map[string]bool

func knownSet(names ...string) stringSet {
	s := make(stringSet, len(names))
	for _, n := range names {
		s[n] = true
	}
	return s
}

func (s stringSet) sorted() []string {
	out := make([]string, 0, len(s))
	for n := range s {
		out = append(out, n)
	}
	sortStrings(out)
	return out
}

// checkKnown is the single skip hook for names the binary may not implement (auth
// schemes here; parse formats for surfaces later). It returns a skip warning for
// location when value is a string outside known, and nil otherwise. Values of any
// other type are left to schema validation.
func checkKnown(known stringSet, value any, location, detailCode string) *Warning {
	name, ok := value.(string)
	if !ok || known[name] {
		return nil
	}
	return &Warning{Code: CodeEntrySkipped, Location: location, DetailCode: detailCode}
}
