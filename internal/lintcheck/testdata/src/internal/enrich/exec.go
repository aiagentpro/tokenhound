package enrich

import (
	"context"
	"os/exec"
)

// Run starts processes outside gitx.
func Run(ctx context.Context) {
	_ = exec.Command("git", "status")             // VIOLATION forbidigo AD-14 exec
	_ = exec.CommandContext(ctx, "git", "status") // VIOLATION forbidigo AD-14 exec
}
