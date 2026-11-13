// Package schema embeds the published JSON Schemas: the Report (report.v1.json) and
// the tokenhound.yaml config (config.v1.json). It holds data only.
package schema

import _ "embed"

// Schema ids ($id) of the embedded schemas.
const (
	ReportV1ID = "https://github.com/aiagentpro/tokenhound/docs/schema/report.v1.json"
	ConfigV1ID = "https://github.com/aiagentpro/tokenhound/docs/schema/config.v1.json"
)

// ReportV1 is docs/schema/report.v1.json.
//
//go:embed report.v1.json
var ReportV1 []byte

// ConfigV1 is docs/schema/config.v1.json.
//
//go:embed config.v1.json
var ConfigV1 []byte
