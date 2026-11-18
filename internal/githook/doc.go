// Package githook installs and uninstalls the TokenHound git pre-commit and pre-push
// hooks with a single owner (AD-18). It writes under the repository's hooks directory
// only when no hook manager (Husky, lefthook, the pre-commit framework or another
// core.hooksPath) owns the hooks; with one, it returns the manager's snippet instead.
// An existing hook is chained: it moves to <hook>.tokenhound-chained, runs first, and
// is restored byte for byte on uninstall. The generated scripts are deterministic
// POSIX sh, marked with "# tokenhound-managed v1" on their second line. The package
// never runs git: the caller reads the repository layout through internal/gitx.
package githook
