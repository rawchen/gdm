package autostart

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"GDM/hiddenexec"
)

const (
	appName    = "GDM"
	darwinID   = "com.gdm.app"
	linuxEntry = "gdm.desktop"
)

// Set 设置或取消开机自启动
func Set(enabled bool) error {
	switch runtime.GOOS {
	case "windows":
		return setWindows(enabled)
	case "darwin":
		return setDarwin(enabled)
	case "linux":
		return setLinux(enabled)
	default:
		return fmt.Errorf("当前系统暂不支持开机自启动设置")
	}
}

// IsEnabled 返回当前是否已设置开机自启动
func IsEnabled() bool {
	switch runtime.GOOS {
	case "windows":
		out, err := hiddenexec.Command("reg", "query",
			`HKCU\Software\Microsoft\Windows\CurrentVersion\Run`, "/v", appName).Output()
		return err == nil && strings.Contains(string(out), appName)
	case "darwin":
		_, err := os.Stat(darwinPlistPath())
		return err == nil
	case "linux":
		_, err := os.Stat(linuxDesktopPath())
		return err == nil
	default:
		return false
	}
}

func executablePath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return exe, nil
}

func setWindows(enabled bool) error {
	key := `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`
	if !enabled {
		out, _ := hiddenexec.Command("reg", "delete", key, "/v", appName, "/f").CombinedOutput()
		if strings.Contains(string(out), "找不到") || strings.Contains(string(out), "ERROR") {
			return nil // 本来就没有注册
		}
		return nil
	}
	exe, err := executablePath()
	if err != nil {
		return err
	}
	cmd := hiddenexec.Command("reg", "add", key, "/v", appName, "/t", "REG_SZ", "/d", exe, "/f")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("设置开机自启失败: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

func setDarwin(enabled bool) error {
	path := darwinPlistPath()
	if !enabled {
		_ = hiddenexec.Command("launchctl", "unload", path).Run()
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	exe, err := executablePath()
	if err != nil {
		return err
	}
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key><string>%s</string>
    <key>ProgramArguments</key>
    <array><string>%s</string></array>
    <key>RunAtLoad</key><true/>
</dict>
</plist>
`, darwinID, exe)

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(plist), 0o644); err != nil {
		return err
	}
	_ = hiddenexec.Command("launchctl", "unload", path).Run()
	_ = hiddenexec.Command("launchctl", "load", path).Run()
	return nil
}

func setLinux(enabled bool) error {
	path := linuxDesktopPath()
	if !enabled {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	exe, err := executablePath()
	if err != nil {
		return err
	}
	content := fmt.Sprintf("[Desktop Entry]\nType=Application\nName=%s\nExec=%s\nTerminal=false\nX-GNOME-Autostart-enabled=true\n",
		appName, exe)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

func darwinPlistPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", darwinID+".plist")
}

func linuxDesktopPath() string {
	base, err := os.UserConfigDir()
	if err != nil {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "autostart", linuxEntry)
}
