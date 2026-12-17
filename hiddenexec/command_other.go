//go:build !windows

package hiddenexec

import (
	"context"
	"os/exec"
)

// Command 在非 Windows 平台上与 exec.Command 行为一致。
func Command(name string, args ...string) *exec.Cmd {
	return exec.Command(name, args...)
}

// CommandContext 在非 Windows 平台上与 exec.CommandContext 行为一致。
func CommandContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, name, args...)
}
