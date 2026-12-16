//go:build windows

package downloader

import (
	"strings"

	"golang.org/x/sys/windows/registry"
)

// internetSettingsPath Windows 系统代理（WinINET）设置在注册表中的位置
const internetSettingsPath = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`

// readSystemProxy 读取 Windows 的「系统代理」设置。
//
// 关键点：Go 的 http.ProxyFromEnvironment 只认环境变量 HTTP_PROXY/HTTPS_PROXY，
// 而 Windows 上的系统代理是写在注册表里的——Clash Verge、v2rayN、sing-box 等工具
// 开启「系统代理」时正是写这个键。
// 浏览器与 IDM 会读它，Go 程序默认不会，于是出现：
//
//	浏览器/IDM 走代理 → 速度正常；本程序直连 → 境外站点只有几百 KB/s
//
// 这里直接读取注册表，才能让「系统代理」这一选项真正生效。
func readSystemProxy() sysProxy {
	var sp sysProxy

	k, err := registry.OpenKey(registry.CURRENT_USER, internetSettingsPath, registry.QUERY_VALUE)
	if err != nil {
		return sp
	}
	defer k.Close()

	if v, _, err := k.GetIntegerValue("ProxyEnable"); err == nil {
		sp.Enabled = v != 0
	}
	server, _, _ := k.GetStringValue("ProxyServer")
	override, _, _ := k.GetStringValue("ProxyOverride")
	pac, _, _ := k.GetStringValue("AutoConfigURL")

	sp.Bypass = splitBypass(override)
	sp.PAC = strings.TrimSpace(pac)
	if sp.Enabled {
		sp.URL = parseProxyServer(server)
	}
	return sp
}
