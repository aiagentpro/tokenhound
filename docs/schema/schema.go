// Package schema embeds the published JSON Schemas: the Report (report.v1.json), the
// tokenhound.yaml config (config.v1.json), the baseline file (baseline.v1.json) and the
// benchmark ground truth (bench-truth.v1.json). It holds data only.
package schema

import _ "embed"

// Schema ids ($id) of the embedded schemas.
const (
	ReportV1ID   = "https://github.com/aiagentpro/tokenhound/docs/schema/report.v1.json"
	ConfigV1ID   = "https://github.com/aiagentpro/tokenhound/docs/schema/config.v1.json"
	BaselineV1ID = "https://github.com/aiagentpro/tokenhound/docs/schema/baseline.v1.json"
	// BenchTruthV1ID is the ground truth file of a benchmark build.
	BenchTruthV1ID = "https://github.com/aiagentpro/tokenhound/docs/schema/bench-truth.v1.json"
)

// ReportV1 is docs/schema/report.v1.json.
//
//go:embed report.v1.json
var ReportV1 []byte

// ConfigV1 is docs/schema/config.v1.json.
//
//go:embed config.v1.json
var ConfigV1 []byte

// BaselineV1 is docs/schema/baseline.v1.json.
//
//go:embed baseline.v1.json
var BaselineV1 []byte

// BenchTruthV1 is docs/schema/bench-truth.v1.json.
//
//go:embed bench-truth.v1.json
var BenchTruthV1 []byte
