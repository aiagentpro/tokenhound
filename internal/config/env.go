package config

import (
	"maps"
	"math"
	"strconv"
	"strings"

	"github.com/aiagentpro/tokenhound/internal/yamlschema"
)

// kind is how a raw environment or flag string becomes a config value.
type kind int

const (
	kindString kind = iota
	kindBool
	kindInt
	kindNumber
	kindCSV
)

// setting maps one environment variable or flag to a config key.
type setting struct {
	name string   // TOKENHOUND_ suffix or flag name
	path []string // config key path
	kind kind
}

// envTable is the closed list of TOKENHOUND_* variables; other names are ignored.
var envTable = []setting{
	{"VERIFY", []string{"verify"}, kindBool},
	{"VERIFY_MAX_CONCURRENCY", []string{"verify", "max_concurrency"}, kindInt},
	{"VERIFY_TIMEOUT", []string{"verify", "timeout"}, kindString},
	{"FAIL_ON_STATUS", []string{"fail_on", "status"}, kindCSV},
	{"FAIL_ON_MIN_DOLLARS_AT_RISK", []string{"fail_on", "min_dollars_at_risk"}, kindNumber},
	{"FAIL_ON_WARNINGS", []string{"fail_on", "warnings"}, kindCSV},
	{"TIMEOUT", []string{"timeout"}, kindString},
	{"GRADE_F_THRESHOLD_USD_PER_DAY", []string{"grade", "f_threshold_usd_per_day"}, kindNumber},
	{"HOOK_MODE", []string{"hook", "mode"}, kindString},
	{"HOOK_ON_ERROR", []string{"hook", "on_error"}, kindString},
	{"PING", []string{"ping"}, kindBool},
	{"NETWORK_HTTPS_PROXY", []string{"network", "https_proxy"}, kindString},
	{"NETWORK_NO_PROXY", []string{"network", "no_proxy"}, kindString},
	{"NETWORK_CA_BUNDLE", []string{"network", "ca_bundle"}, kindString},
	{"NETWORK_ALLOW_HOSTS", []string{"network", "allow_hosts"}, kindCSV},
	{"LIMITS_MAX_FILE_BYTES", []string{"limits", "max_file_bytes"}, kindInt},
	{"NEW_ONLY", []string{"new_only"}, kindBool},
}

// envFailOnWarnings is the one variable whose empty value is meaningful.
const envFailOnWarnings = "FAIL_ON_WARNINGS"

// EnvNames returns every environment variable the config reads, in table order.
func EnvNames() []string {
	out := make([]string, len(envTable))
	for i, s := range envTable {
		out[i] = EnvPrefix + s.name
	}
	return out
}

// Flag names, for issues about flag values.
const (
	FlagNoVerify         = "--no-verify"
	FlagFailOnStatus     = "--fail-on-status"
	FlagFailOnWarnings   = "--fail-on-warnings"
	FlagFailOnMinDollars = "--fail-on-min-dollars"
	FlagTimeout          = "--timeout"
	FlagNewOnly          = "--new-only"
)

// envLayer reads the TOKENHOUND_* variables. Relative paths resolve against Cwd.
func (r *resolver) envLayer() layer {
	out := layer{}
	for _, s := range envTable {
		raw, ok := r.in.LookupEnv(EnvPrefix + s.name)
		// A set but empty variable is unset, except FAIL_ON_WARNINGS, where empty
		// is the empty list.
		if !ok || (strings.TrimSpace(raw) == "" && s.name != envFailOnWarnings) {
			continue
		}
		r.rawLeaf(EnvPrefix+s.name, s, raw, TierEnv, out)
	}
	r.resolvePaths(out, r.cwd)
	return out
}

// flagLayer reads the flags.
func (r *resolver) flagLayer() layer {
	out := layer{}
	f := r.in.Flags
	if f.Verify != nil {
		r.value(FlagNoVerify, []string{"verify"}, *f.Verify, TierFlag, out)
	}
	if f.NewOnly != nil {
		r.value(FlagNewOnly, []string{"new_only"}, *f.NewOnly, TierFlag, out)
	}
	for _, it := range []struct {
		raw *string
		s   setting
	}{
		{f.FailOnStatus, setting{FlagFailOnStatus, []string{"fail_on", "status"}, kindCSV}},
		{f.FailOnWarnings, setting{FlagFailOnWarnings, []string{"fail_on", "warnings"}, kindCSV}},
		{f.FailOnMinDollars, setting{FlagFailOnMinDollars, []string{"fail_on", "min_dollars_at_risk"}, kindNumber}},
		{f.Timeout, setting{FlagTimeout, []string{"timeout"}, kindString}},
	} {
		if it.raw != nil {
			r.rawLeaf(it.s.name, it.s, *it.raw, TierFlag, out)
		}
	}
	return out
}

// rawLeaf parses raw per s.kind and adds the value under s.path to out. Issues name
// the variable or flag and the key, never the value.
func (r *resolver) rawLeaf(name string, s setting, raw string, tier Tier, out layer) {
	field := strings.Join(s.path, ".")
	var v any
	switch s.kind {
	case kindBool:
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "true", "1":
			v = true
		case "false", "0":
			v = false
		default:
			r.iss = append(r.iss, yamlschema.Issue{File: name, Field: field, Message: "value must be true, false, 1 or 0"})
			return
		}
	case kindInt:
		n, ok := integral(strings.TrimSpace(raw))
		if !ok {
			r.iss = append(r.iss, yamlschema.Issue{File: name, Field: field, Message: "value must be of type integer"})
			return
		}
		v = n
	case kindNumber:
		n, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
		if err != nil || math.IsInf(n, 0) || math.IsNaN(n) {
			r.iss = append(r.iss, yamlschema.Issue{File: name, Field: field, Message: "value must be of type number"})
			return
		}
		v = n
	case kindCSV:
		items := []any{}
		if strings.TrimSpace(raw) != "" {
			for _, it := range strings.Split(raw, ",") {
				items = append(items, strings.TrimSpace(it))
			}
		}
		v = items
	default:
		v = raw
	}
	r.value(name, s.path, v, tier, out)
}

// value validates the single value v at path with the config schema and adds its
// leaves to out. Issues carry name as their file and no line.
func (r *resolver) value(name string, path []string, v any, tier Tier, out layer) {
	tree := v
	for i := len(path) - 1; i >= 0; i-- {
		tree = map[string]any{path[i]: tree}
	}
	inst, ok := toInstance(tree)
	if !ok {
		r.iss = append(r.iss, yamlschema.Issue{File: name, Field: strings.Join(path, "."), Message: "invalid value"})
		return
	}
	var iss yamlschema.Issues
	if !yamlschema.Validate(r.sch, yamlschema.Doc{Val: inst}, name, &iss) {
		for _, is := range iss {
			is.Line = 0
			r.iss = append(r.iss, is)
		}
		return
	}
	vals := layer{}
	flatten(inst, nil, func(key string, _ []string, v any) {
		vals[key] = leaf{key: key, val: v, file: name, tier: tier}
	})
	r.checkDurations(vals)
	maps.Copy(out, vals)
}
