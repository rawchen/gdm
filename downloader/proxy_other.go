//go:build !windows

package downloader

// readSystemProxy 非 Windows 平台没有注册表形式的「系统代理」设置，
// 统一返回空结果，由调用方回退到环境变量（HTTP_PROXY / HTTPS_PROXY）。
func readSystemProxy() sysProxy {
	return sysProxy{}
}
