//go:build !windows

package hiddenexec

import "os/exec"

// Command 在非 Windows 平台上与 exec.Command 行为一致。
func Command(name string, args ...string) *exec.Cmd {
	return exec.Command(name, args...)
}
