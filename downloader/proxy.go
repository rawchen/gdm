package downloader

import (
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"GDM/models"
)

// DetectSystemProxy 检测当前生效的系统代理，供界面提示使用。
func DetectSystemProxy() models.SystemProxyInfo {
	sp := readSystemProxy()
	info := models.SystemProxyInfo{
		Enabled: sp.Enabled,
		Bypass:  strings.Join(sp.Bypass, "; "),
		PAC:     sp.PAC,
		Source:  "none",
	}
	if sp.URL != nil {
		info.Address = sp.URL.String()
		info.Source = "system"
		return info
	}
	for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			info.Address = v
			info.Source = "env"
			break
		}
	}
	return info
}

// systemProxyTTL 系统代理的缓存周期。
//
// 系统代理随时可能被打开或关闭（用户开关 Clash Verge / v2rayN 等），
// 因此这里采用「短周期缓存 + 请求时惰性刷新」：
// 既避免每个请求都去读注册表，又能在开启代理后一两秒内自动跟随。
const systemProxyTTL = 2 * time.Second

// sysProxy 描述从系统设置中读取到的代理信息。
type sysProxy struct {
	// URL 解析出来的代理地址；为 nil 表示没有可用的固定代理。
	URL *url.URL
	// Bypass 绕过列表（对应注册表 ProxyOverride）。
	Bypass []string
	// PAC 自动配置脚本地址（对应注册表 AutoConfigURL）。
	PAC string
	// Enabled 系统代理开关是否处于打开状态。
	Enabled bool
}

// systemProxyFunc 返回一个「每次请求都重新判定」的代理函数。
//
// 与 http.ProxyFromEnvironment 不同，这里会读取操作系统的真实代理设置，
// 从而在用户开启/关闭系统代理后自动切换，无需重启程序。
func systemProxyFunc() func(*http.Request) (*url.URL, error) {
	var (
		mu      sync.Mutex
		cached  *url.URL
		bypass  []string
		expires time.Time
	)
	return func(req *http.Request) (*url.URL, error) {
		mu.Lock()
		defer mu.Unlock()

		if time.Now().After(expires) {
			sp := readSystemProxy()
			cached, bypass = sp.URL, sp.Bypass
			expires = time.Now().Add(systemProxyTTL)
		}
		if cached == nil {
			// 系统没有可用代理：退回环境变量（HTTP_PROXY / HTTPS_PROXY）。
			return http.ProxyFromEnvironment(req)
		}
		if matchBypass(req.URL.Hostname(), bypass) {
			// 命中绕过列表：直连
			return nil, nil
		}
		return cached, nil
	}
}

// matchBypass 判断主机是否命中系统的代理绕过列表。
//
// Windows 的 ProxyOverride 是以分号分隔的规则列表，常见写法：
//   - <local>          不带点的本机名（例：intranet）直连
//   - *.local          后缀匹配
//   - 127.*            前缀通配
//   - example.com      精确匹配
func matchBypass(host string, bypass []string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return false
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(host, ".")

	for _, b := range bypass {
		b = strings.ToLower(strings.TrimSpace(b))
		if b == "" {
			continue
		}
		switch {
		case b == "<local>":
			if !strings.Contains(host, ".") {
				return true
			}
		case strings.HasPrefix(b, "*."):
			if strings.HasSuffix(host, b[1:]) {
				return true
			}
		case strings.Contains(b, "*"):
			parts := strings.SplitN(b, "*", 2)
			if strings.HasPrefix(host, parts[0]) && strings.HasSuffix(host, parts[1]) {
				return true
			}
		default:
			if host == b {
				return true
			}
		}
	}
	return false
}

// splitBypass 拆分分号分隔的绕过列表
func splitBypass(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ";")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// parseProxyServer 解析注册表 ProxyServer 字段。
//
// 支持三种写法：
//   - "127.0.0.1:7897"                       所有协议共用
//   - "http=1.2.3.4:8080;https=1.2.3.4:8080"  按目标协议区分
//   - "socks=127.0.0.1:1080"                 SOCKS5
//
// 注意 WinINET 里的 "https=..." 表示「访问 https 目标时使用的代理」，
// 代理本身通常仍是普通 HTTP 代理，因此要转成 http:// 而不是 https://。
func parseProxyServer(server string) *url.URL {
	server = strings.TrimSpace(server)
	if server == "" {
		return nil
	}
	if !strings.Contains(server, "=") {
		return proxyURLFrom(server, "http")
	}

	var fallback *url.URL
	for _, part := range strings.Split(server, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		idx := strings.Index(part, "=")
		if idx < 0 {
			continue
		}
		proto := strings.ToLower(strings.TrimSpace(part[:idx]))
		addr := strings.TrimSpace(part[idx+1:])
		switch proto {
		case "https", "http":
			// 下载目标都是 https，优先使用 https= 指定的代理
			if u := proxyURLFrom(addr, "http"); u != nil {
				if proto == "https" {
					return u
				}
				if fallback == nil {
					fallback = u
				}
			}
		case "socks", "socks5":
			if u := proxyURLFrom(addr, "socks5"); u != nil {
				if fallback == nil {
					fallback = u
				}
			}
		}
	}
	return fallback
}

// proxyURLFrom 把 "host:port" 形式的地址补全成完整的代理 URL
func proxyURLFrom(addr, proto string) *url.URL {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return nil
	}
	if !strings.Contains(addr, "://") {
		switch proto {
		case "socks5":
			addr = "socks5://" + addr
		default:
			addr = "http://" + addr
		}
	}
	u, err := url.Parse(addr)
	if err != nil || u.Host == "" {
		return nil
	}
	return u
}
