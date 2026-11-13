// Package verify is the fifth pipeline stage: it checks keys with read-only,
// registry-declared requests through netx and sets status, status_reason and
// verify_evidence. It never calls a generation, revoke or rotate endpoint.
package verify
