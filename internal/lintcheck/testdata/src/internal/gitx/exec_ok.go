package gitx

import (
	"context"
	"os/exec"
)

// RunOK is allowed in gitx.
func RunOK(ctx context.Context) {
	_ = exec.Command("git", "status")
	_ = exec.CommandContext(ctx, "git", "status")
}
