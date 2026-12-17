package youtube

import (
	"os"
	"path/filepath"
	"runtime"
)

// JS 运行时类型
const (
	// RuntimeQuickJS 装在内核目录里的 QuickJS（qjs.exe）
	//
	// 只认这一个：实测系统里的 node/deno 虽然能启动，但解不开 YouTube 的
	// n challenge，表现为「Requested format is not available」——
	// 视频与音频格式全都取不到，下载必然失败。QuickJS 则稳定可用。
	RuntimeQuickJS = "quickjs"
)

// 内核文件名
const (
	ytDlpName = "yt-dlp.exe"
	qjsName   = "qjs.exe"
)

// DefaultToolsDir 返回默认的内核目录。
//
// Windows 用 %LOCALAPPDATA%\GDM\tools，其余平台用用户主目录下的 GDM/tools；
// 放在用户目录而不是安装目录，避免 Program Files 的写权限问题。
func DefaultToolsDir() string {
	if runtime.GOOS == "windows" {
		if base := os.Getenv("LOCALAPPDATA"); base != "" {
			return filepath.Join(base, "GDM", "tools")
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, "GDM", "tools")
	}
	if base, err := os.UserConfigDir(); err == nil && base != "" {
		return filepath.Join(base, "GDM", "tools")
	}
	return "tools"
}

// YtDlpPath 返回 yt-dlp 可执行文件路径
func YtDlpPath(toolsDir string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(toolsDir, ytDlpName)
	}
	return filepath.Join(toolsDir, "yt-dlp")
}

// QjsPath 返回 QuickJS 可执行文件路径。
//
// yt-dlp 要求 Windows 下的 QuickJS 可执行文件必须命名为 qjs.exe。
func QjsPath(toolsDir string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(toolsDir, qjsName)
	}
	return filepath.Join(toolsDir, "qjs")
}
