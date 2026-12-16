//go:build windows

// Package hiddenexec 提供不会在 Windows 上闪出控制台窗口的 exec.Command。
package hiddenexec

import (
	"os/exec"
	"syscall"
)

// Command 在 Windows 上以 CREATE_NO_WINDOW 方式启动进程。
// GUI 程序启动 reg.exe、cmd.exe 等控制台程序时，默认会临时创建控制台窗口；
// HideWindow 可以阻止该窗口出现。
func Command(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd
}
