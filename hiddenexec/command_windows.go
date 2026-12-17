//go:build windows

// Package hiddenexec 提供不会在 Windows 上闪出控制台窗口的 exec.Command。
package hiddenexec

import (
	"context"
	"os/exec"
	"syscall"
)

// createNoWindow 对应 Win32 的 CREATE_NO_WINDOW 标志（0x08000000）。
//
// Go 的 syscall 包没有导出这个常量，这里按 Win32 的定义写死。
const createNoWindow = 0x08000000

// Command 在 Windows 上以「无控制台窗口」的方式启动进程。
//
// GUI 程序启动 yt-dlp.exe、reg.exe 等控制台程序时，
// Windows 会默认给它分配一个新控制台并弹出黑窗口：
// 进程跑得久时黑窗口就一直挂着，进程很快结束时黑窗口一闪而过。
// CREATE_NO_WINDOW 让子进程不分配控制台，HideWindow 再兜一层。
func Command(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	hide(cmd)
	return cmd
}

// CommandContext 与 Command 行为一致，只是多了 context 取消支持。
func CommandContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	hide(cmd)
	return cmd
}

// hide 设置进程启动属性，屏蔽控制台窗口
func hide(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
}
