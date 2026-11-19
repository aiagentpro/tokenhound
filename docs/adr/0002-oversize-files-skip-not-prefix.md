# ADR 0002: Oversize files are skipped, and CI fails on the skip

Status: accepted

## Context

A file larger than `limits.max_file_bytes` (default 10 MiB) cannot be read whole.
There are two ways to treat it: scan a bounded prefix, or skip it with a warning.

## Decision

Skip the file with a `file_too_large` warning. Do not scan a prefix.

A key that straddles the cut would be reported with a wrong value or missed with no
sign, which is worse than a clear skip. A skip is explicit: the warning names the file.

Because a skipped file may hide a key, `Defaults(ci=true)` sets
`fail_on.warnings` to `[timeout, file_too_large]` when `CI=true`. Outside CI the default
stays empty, so a local scan exits 0 on `file_too_large` unless `fail_on.warnings` lists
it. A project `tokenhound.yaml` can only add to `fail_on`, never drop entries (trust
tiers, `internal/config`), so a repository cannot weaken the CI default.

Files with a NUL byte in their first 8 KiB are binary: they are skipped without a
warning and counted in `meta.binary_skipped`. The binary check runs before the size
check, so a large image or archive in a repository does not fail a CI build.
