package downloader

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"GDM/config"
)

// RequestOptions 单次请求的附加选项（认证信息 / UA / Cookie / Referer）
type RequestOptions struct {
	UserAgent string `json:"userAgent"`
	Cookie    string `json:"cookie"`
	Referer   string `json:"referer"`
	Username  string `json:"username"`
	Password  string `json:"password"`
}

// Apply 将选项写入请求头
func (o RequestOptions) Apply(req *http.Request) {
	if o.UserAgent != "" {
		req.Header.Set("User-Agent", o.UserAgent)
	}
	if o.Cookie != "" {
		req.Header.Set("Cookie", o.Cookie)
	}
	if o.Referer != "" {
		req.Header.Set("Referer", o.Referer)
	}
	if o.Username != "" {
		req.SetBasicAuth(o.Username, o.Password)
	}
}

// withoutUA 返回一个去掉 User-Agent 的副本。
//
// 部分 CDN 的行为并不一致：JetBrains 的全球节点（CloudFront）会对非浏览器 UA
// 降速甚至拒绝，而中国节点（clf.jetbrains.com.cn）恰好相反，对浏览器 UA 返回 404。
// 因此需要具备「去掉 UA 再试一次」的回退能力。
func (o RequestOptions) withoutUA() RequestOptions {
	o.UserAgent = ""
	return o
}

// variants 返回 UA 组合：优先使用配置的 UA，其后是无 UA 的回退方案。
func (o RequestOptions) variants() []RequestOptions {
	if o.UserAgent == "" {
		return []RequestOptions{o}
	}
	return []RequestOptions{o, o.withoutUA()}
}

// idleTimeoutConn 为连接包装一层「读空闲超时」保护。
//
// http.Transport 的 ResponseHeaderTimeout 只约束响应头，读取响应体时没有任何超时：
// 若服务端 / CDN 出现半开连接（不关闭 socket 但不再发送数据），
// resp.Body.Read 会永久阻塞——既不报错也不重连，该分块就此僵死，
// 聚合速度会掉到「剩余存活连接」的水平且再也无法恢复。
//
// 这里在每次读取前把「读截止时间」设为「外部截止时间」与「空闲超时」的较早者：
//   - 用读截止时间而不是每次分配一个定时器，避免在高速下载时产生大量定时器对象；
//   - 与外部截止时间取较早者，保证 TLS 握手超时等既有保护不会被削弱。
type idleTimeoutConn struct {
	net.Conn
	idle time.Duration

	mu       sync.Mutex
	deadline time.Time // 外部设置的读截止时间
}

func newIdleTimeoutConn(c net.Conn, idle time.Duration) *idleTimeoutConn {
	return &idleTimeoutConn{Conn: c, idle: idle}
}

// Read 读取数据，同时启用空闲超时保护
func (c *idleTimeoutConn) Read(b []byte) (int, error) {
	_ = c.Conn.SetReadDeadline(c.effectiveDeadline())
	return c.Conn.Read(b)
}

// effectiveDeadline 计算本次读取生效的读截止时间
func (c *idleTimeoutConn) effectiveDeadline() time.Time {
	c.mu.Lock()
	outer := c.deadline
	c.mu.Unlock()

	if c.idle <= 0 {
		return outer
	}
	idleDeadline := time.Now().Add(c.idle)
	if outer.IsZero() || idleDeadline.Before(outer) {
		return idleDeadline
	}
	return outer
}

// SetReadDeadline 记录外部设置的读截止时间
func (c *idleTimeoutConn) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	c.deadline = t
	c.mu.Unlock()
	return c.Conn.SetReadDeadline(t)
}

// SetDeadline 记录外部设置的截止时间（TLS 握手阶段会用到）
func (c *idleTimeoutConn) SetDeadline(t time.Time) error {
	c.mu.Lock()
	c.deadline = t
	c.mu.Unlock()
	return c.Conn.SetDeadline(t)
}

// NewHTTPClient 按配置创建一个 HTTP 客户端（代理 / 超时）。
//
// 供本包之外的模块（如 YouTube 解析）复用同一套代理策略，
// 避免每个模块各写一套、导致代理行为与主下载流程不一致。
func NewHTTPClient(cfg *config.Config) (*http.Client, error) {
	return newHTTPClient(cfg)
}

// ProxyAddress 返回当前生效的代理地址（形如 http://127.0.0.1:7897）。
//
// 空字符串表示没有可用代理。
// 外部子进程（如 yt-dlp）无法继承 Go 端的代理配置，需要显式拿到这个地址。
func ProxyAddress(cfg *config.Config) string {
	if cfg == nil {
		return ""
	}
	switch cfg.Proxy.Type {
	case config.ProxyManual:
		if cfg.Proxy.Host == "" {
			return ""
		}
		proto := strings.ToLower(strings.TrimSpace(cfg.Proxy.Protocol))
		if proto == "" {
			proto = "http"
		}
		addr := net.JoinHostPort(cfg.Proxy.Host, strconv.Itoa(cfg.Proxy.Port))
		if proto == "socks" || proto == "socks5" {
			return "socks5://" + addr
		}
		return "http://" + addr
	case config.ProxySystem:
		info := DetectSystemProxy()
		return strings.TrimSpace(info.Address)
	}
	return ""
}

// newHTTPClient 根据配置构建 HTTP 客户端（代理 / 超时）
func newHTTPClient(cfg *config.Config) (*http.Client, error) {
	timeout := time.Duration(cfg.Connection.ConnectTimeout) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	// 读空闲超时：0 表示关闭该保护
	idle := time.Duration(cfg.Connection.IdleTimeout) * time.Second
	if idle < 0 {
		idle = 0
	}

	transport := &http.Transport{
		MaxIdleConns:          128,
		MaxIdleConnsPerHost:   64,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: timeout,
		ExpectContinueTimeout: 5 * time.Second,
		DisableCompression:    true, // 避免自动 gzip 影响 Range
		// 分块下载依赖多条独立连接：禁用 HTTP/2，避免多个 Range 请求
		// 复用同一条 TCP 连接导致带宽被单连接限流
		ForceAttemptHTTP2: false,
		TLSNextProto:      map[string]func(string, *tls.Conn) http.RoundTripper{},
	}

	// 底层拨号函数：最后统一套上「读空闲超时」包装
	dial := (&net.Dialer{
		Timeout:   timeout,
		KeepAlive: 30 * time.Second,
	}).DialContext

	switch cfg.Proxy.Type {
	case config.ProxySystem:
		// Windows 的「系统代理」保存在注册表里，而 http.ProxyFromEnvironment 只认环境变量，
		// 直接用它会导致「浏览器/IDM 走代理、本程序却直连」，
		// 表现为访问境外站点时只有几百 KB/s。
		// 这里改用自实现的解析器：读取真实系统代理，并跟随用户实时开关。
		transport.Proxy = systemProxyFunc()
	case config.ProxyManual:
		if cfg.Proxy.Host == "" {
			break
		}
		proto := strings.ToLower(cfg.Proxy.Protocol)
		if proto == "" {
			proto = "http"
		}
		addr := net.JoinHostPort(cfg.Proxy.Host, strconv.Itoa(cfg.Proxy.Port))

		var u *url.URL
		if proto == "socks5" || proto == "socks" {
			// 交给 transport 处理 SOCKS5：连接可以复用。
			// 若改用独立的 SOCKS dialer，每个分块都要重新握手，代价非常高。
			u = &url.URL{Scheme: "socks5", Host: addr}
		} else {
			u = &url.URL{Scheme: "http", Host: addr}
		}
		if cfg.Proxy.Username != "" {
			u.User = url.UserPassword(cfg.Proxy.Username, cfg.Proxy.Password)
		}
		transport.Proxy = http.ProxyURL(u)
	}

	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		if idle > 0 {
			return newIdleTimeoutConn(conn, idle), nil
		}
		return conn, nil
	}

	return &http.Client{
		Transport:     transport,
		CheckRedirect: stripAutoReferer,
	}, nil
}

// stripAutoReferer 处理跟随重定向时 Go 自动补上的 Referer 头。
//
// net/http 在每次重定向时都会把「上一个 URL」写进 Referer
// （见 net/http/client.go 的 refererForURL）。而很多 OSS / CDN 的 bucket
// 开了 Referer 白名单策略，空 Referer 放行、任何非白名单的 Referer 直接拒绝：
//
//	403 AccessDenied: You are denied by bucket referer policy
//
// 典型场景是网盘分享链接：pan.rawchen.com 用 302 跳到 dl1-v6.aliyundrive.cloud
// 的 OSS 签名地址，浏览器与 curl 不带 Referer 能下，Go 因为自动补了
// Referer: https://pan.rawchen.com/... 而被拒，表现为「浏览器能下、程序探测不出来」。
//
// 规则：用户显式配置了 Referer 就沿用用户的值；否则去掉 Go 自动补的那个。
func stripAutoReferer(req *http.Request, via []*http.Request) error {
	if len(via) == 0 {
		return nil
	}
	if ref := via[0].Header.Get("Referer"); ref != "" {
		req.Header.Set("Referer", ref)
	} else {
		req.Header.Del("Referer")
	}
	return nil
}
