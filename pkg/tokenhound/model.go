package tokenhound

import (
	"github.com/aiagentpro/tokenhound/internal/engine"
	"github.com/aiagentpro/tokenhound/pkg/model"
)

// The Finding and Report model lives in package model, so internal packages can share
// it without importing this package. Every exported model identifier is re-exported
// here: the types are aliases, so tokenhound.Finding and model.Finding are the same
// type.

// SchemaVersion is the version of the JSON Report schema (docs/schema/report.v1.json)
// that this model marshals to.
const SchemaVersion = model.SchemaVersion

// Model types. See package model for their documentation.
type (
	// Status is the verification status of a finding.
	Status = model.Status
	// StatusClass groups statuses for ranking, grading and fail_on.
	StatusClass = model.StatusClass
	// Confidence is how sure detection is that a match is a real key.
	Confidence = model.Confidence
	// Grade is an A to F exposure grade for a target or the whole report.
	Grade = model.Grade
	// LocationKind is where in a target a finding was seen.
	LocationKind = model.LocationKind
	// TargetKind is the kind of thing a scan target is.
	TargetKind = model.TargetKind
	// Visibility is whether a target is publicly readable.
	Visibility = model.Visibility
	// Target is one scanned thing: a repo, this machine, an image, an org repo or stdin.
	Target = model.Target
	// Location is one place a finding was seen. It never carries file content.
	Location = model.Location
	// VerifyEvidence is what a live verification response revealed.
	VerifyEvidence = model.VerifyEvidence
	// FirstSeen is the earliest commit that introduced a key.
	FirstSeen = model.FirstSeen
	// DollarsMethod lists the inputs behind a dollars-at-risk figure.
	DollarsMethod = model.DollarsMethod
	// FixPlanResult is the ordered list of steps to contain a finding (model.FixPlan),
	// as FixPlan returns it.
	FixPlanResult = model.FixPlan
	// FixStep is one fix plan step.
	FixStep = model.FixStep
	// FixKind is the kind of a fix plan step.
	FixKind = model.FixKind
	// CredentialPart is the redacted form of one part of a multi-part credential.
	CredentialPart = model.CredentialPart
	// Finding is one unique credential with every place it was seen.
	Finding = model.Finding
	// TargetGrade is the grade of one target with the reasons that set it.
	TargetGrade = model.TargetGrade
	// ProviderInfo describes a provider referenced by a finding.
	ProviderInfo = model.ProviderInfo
	// DetectorInfo describes a detector referenced by a finding.
	DetectorInfo = model.DetectorInfo
	// Meta describes the run that produced a Report.
	Meta = model.Meta
	// Report is the canonical result of a scan.
	Report = model.Report
	// SurfaceStatus is whether one agent surface was found, not installed or unreadable.
	SurfaceStatus = model.SurfaceStatus
	// Warning is a non-fatal problem: a documented code, a location and a detail code.
	Warning = model.Warning
	// EventKind is the kind of a scan progress event: EventFindingDetected,
	// EventLocationAdded or EventStatusUpdated.
	EventKind = model.EventKind
	// Event is a scan progress event sent on Results.Events. It is progress, never
	// final, and carries the redacted form of a key only.
	Event = model.Event
	// USD is an amount in US dollars that marshals with exactly two decimals.
	USD = model.USD
	// Timestamp is a point in time that marshals as RFC 3339 in UTC.
	Timestamp = model.Timestamp
	// IgnoreRule is one parsed ignore rule (docs/schema/ignore.v1.md).
	IgnoreRule = model.IgnoreRule
	// IgnoreKind is the kind of an ignore rule.
	IgnoreKind = model.IgnoreKind
	// IgnoreScope says which locations the path and loc rules of an ignore file match.
	IgnoreScope = model.IgnoreScope
	// Baseline is an accepted set of findings (docs/schema/baseline.v1.json).
	Baseline = model.Baseline
	// BaselineFinding is one accepted finding of a Baseline.
	BaselineFinding = model.BaselineFinding
)

// BaselineSchemaVersion is the version of the baseline file schema
// (docs/schema/baseline.v1.json) this model reads and writes.
const BaselineSchemaVersion = model.BaselineSchemaVersion

// Ignore rule kinds.
const (
	IgnorePath     = model.IgnorePath
	IgnoreID       = model.IgnoreID
	IgnoreDetector = model.IgnoreDetector
	IgnoreLoc      = model.IgnoreLoc
)

// Ignore scopes.
const (
	IgnoreScopeProject = model.IgnoreScopeProject
	IgnoreScopeMachine = model.IgnoreScopeMachine
)

// Suppression reasons of Finding.SuppressionReason, in precedence order.
const (
	ReasonIgnoreID          = model.ReasonIgnoreID
	ReasonIgnoreDetector    = model.ReasonIgnoreDetector
	ReasonIgnorePath        = model.ReasonIgnorePath
	ReasonIgnoreLoc         = model.ReasonIgnoreLoc
	ReasonInlineAllow       = model.ReasonInlineAllow
	ReasonTestMarker        = model.ReasonTestMarker
	ReasonImportedAllowlist = model.ReasonImportedAllowlist
)

// Surface statuses of Report.SurfacesChecked.
const (
	SurfaceFound        = model.SurfaceFound
	SurfaceNotInstalled = model.SurfaceNotInstalled
	SurfaceUnreadable   = model.SurfaceUnreadable
	SurfaceNotVisited   = model.SurfaceNotVisited
)

// Fix step kinds, in plan order.
const (
	FixRevoke      = model.FixRevoke
	FixReplace     = model.FixReplace
	FixPurge       = model.FixPurge
	FixCheckUsage  = model.FixCheckUsage
	FixScopeKeeper = model.FixScopeKeeper
)

// Verification statuses.
const (
	StatusLive        = model.StatusLive
	StatusDead        = model.StatusDead
	StatusUnknown     = model.StatusUnknown
	StatusRateLimited = model.StatusRateLimited
	StatusNotVerified = model.StatusNotVerified
)

// Status classes. Unverified covers not-verified, unknown and rate-limited.
const (
	ClassLive       = model.ClassLive
	ClassUnverified = model.ClassUnverified
	ClassDead       = model.ClassDead
)

// Confidence levels.
const (
	ConfidenceHigh   = model.ConfidenceHigh
	ConfidenceMedium = model.ConfidenceMedium
	ConfidenceLow    = model.ConfidenceLow
)

// Grades, best to worst.
const (
	GradeA = model.GradeA
	GradeB = model.GradeB
	GradeC = model.GradeC
	GradeD = model.GradeD
	GradeF = model.GradeF
)

// Location kinds.
const (
	LocationFile     = model.LocationFile
	LocationStaged   = model.LocationStaged
	LocationCommit   = model.LocationCommit
	LocationImage    = model.LocationImage
	LocationArchive  = model.LocationArchive
	LocationNotebook = model.LocationNotebook
	LocationSurface  = model.LocationSurface
	LocationStdin    = model.LocationStdin
)

// Target kinds.
const (
	TargetRepo    = model.TargetRepo
	TargetMachine = model.TargetMachine
	TargetImage   = model.TargetImage
	TargetOrgRepo = model.TargetOrgRepo
	TargetStdin   = model.TargetStdin
)

// Visibilities.
const (
	VisibilityPublic  = model.VisibilityPublic
	VisibilityPrivate = model.VisibilityPrivate
	VisibilityUnknown = model.VisibilityUnknown
)

// Warning codes. Every code is listed in docs/schema/report.v1.json.
const (
	// CodeFileUnreadable is a file that could not be opened or read.
	CodeFileUnreadable = model.CodeFileUnreadable
	// CodeInternalError is an error no other code describes.
	CodeInternalError = model.CodeInternalError
	// CodeReadFailed is a file, blob or stream that could not be read.
	CodeReadFailed = model.CodeReadFailed
	// CodeRegistryEntrySkipped is a registry file skipped while the rest loaded.
	CodeRegistryEntrySkipped = model.CodeRegistryEntrySkipped
	// CodeTimeout is a scan stopped by its timeout with partial results.
	CodeTimeout = model.CodeTimeout
	// CodeUntrustedConfigKey is a config value ignored because of its tier.
	CodeUntrustedConfigKey = model.CodeUntrustedConfigKey
	// CodeConfigPathOutsideRoot is a project config path outside the project root.
	CodeConfigPathOutsideRoot = model.CodeConfigPathOutsideRoot
	// CodeFileTooLarge is a file or stream over limits.max_file_bytes, skipped.
	CodeFileTooLarge = model.CodeFileTooLarge
	// CodeGitNotFound is a scan root inside a git repository that was walked without
	// git, so .gitignore was not applied.
	CodeGitNotFound = model.CodeGitNotFound
	// CodeBaselineMissing is a run with new_only on and no baseline file; every
	// finding then counts for fail_on.
	CodeBaselineMissing = model.CodeBaselineMissing
	// CodeBenchmarkNetworkBlocked is a request a benchmark build refused before any
	// dial (every purpose but verify). Default builds never emit it.
	CodeBenchmarkNetworkBlocked = model.CodeBenchmarkNetworkBlocked
)

// ReasonNotInGroundTruth is the status_reason of an unknown finding in a benchmark
// build whose credential the ground truth does not list. Default builds never set it.
const ReasonNotInGroundTruth = model.ReasonNotInGroundTruth

// Verification values of Meta.Verification.
const (
	// VerificationOn: keys were verified with read-only calls.
	VerificationOn = model.VerificationOn
	// VerificationOff: the run was offline and nothing was verified.
	VerificationOff = model.VerificationOff
)

// Event kinds: the only three kinds Results.Events sends. Every event is progress,
// never final; the final result is the Report that Results.Wait returns.
const (
	// EventFindingDetected is sent the first time a credential is seen. It is
	// progress, never final: the finding may still be suppressed or merged.
	EventFindingDetected = model.EventFindingDetected
	// EventLocationAdded is sent for every later sighting of a known credential. It
	// is progress, never final.
	EventLocationAdded = model.EventLocationAdded
	// EventStatusUpdated is sent when verification changes a finding's status. It is
	// progress, never final.
	EventStatusUpdated = model.EventStatusUpdated
)

// WarningCodes returns every documented warning code, sorted.
func WarningCodes() []string { return model.WarningCodes() }

// FixPlan returns the fix plan of f: f.FixPlan when it is set (every finding of a
// Report has one), else the plan the scan would have built, from the embedded
// registry. Both paths give identical plans for the same finding. It returns an
// empty plan only when the embedded registry fails to load. It never makes a network
// call and never reads key material.
func FixPlan(f Finding) FixPlanResult {
	if f.FixPlan != nil {
		return *f.FixPlan
	}
	p, err := engine.BuildFixPlan(f)
	if err != nil || p == nil {
		return FixPlanResult{}
	}
	return *p
}

// SuppressionReasons returns every suppression reason in precedence order.
func SuppressionReasons() []string { return model.SuppressionReasons() }
