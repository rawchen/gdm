// Package bilibili 实现 B 站视频的解析与下载。
//
// 直接对接 api.bilibili.com，不依赖第三方解析接口：
//   - 扫码登录（passport 二维码接口）获取 SESSDATA 等 Cookie
//   - x/web-interface/view 取视频与分 P 信息
//   - x/player/wbi/playurl 取 DASH 音视频分流地址
//   - 音视频分属两个文件，下载后按 ISO BMFF 规则合并成单个 mp4
package bilibili

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultUA 桌面浏览器 UA。B 站对 UA 有风控，用真实浏览器的 UA 更稳定。
	DefaultUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
		"(KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
	// Referer B 站接口要求携带来源，否则可能返回 -403
	Referer = "https://www.bilibili.com/"
	// Origin 部分接口校验来源
	Origin = "https://www.bilibili.com"
)

// API 地址
const (
	apiNav          = "https://api.bilibili.com/x/web-interface/nav"
	apiWBIImg       = "https://api.bilibili.com/x/web-interface/wbi/img"
	apiView         = "https://api.bilibili.com/x/web-interface/view"
	apiPagelist     = "https://api.bilibili.com/x/player/pagelist"
	apiPlayURL      = "https://api.bilibili.com/x/player/playurl"
	apiPlayURLWBI   = "https://api.bilibili.com/x/player/wbi/playurl"
	apiQRGenerate   = "https://passport.bilibili.com/x/passport-login/web/qrcode/generate"
	apiQRPoll       = "https://passport.bilibili.com/x/passport-login/web/qrcode/poll"
	apiLogout       = "https://passport.bilibili.com/login/exit/v2"
	apiBangumiView  = "https://api.bilibili.com/pgc/view/web/season"
	apiBangumiParts = "https://api.bilibili.com/pgc/view/web/episode"
)

// Client B 站 API 客户端
type Client struct {
	http   *http.Client
	cookie string
	ua     string

	mu       sync.Mutex
	wbiKeys  *wbiKey
	wbiTime  time.Time
	navCache *NavInfo
}

// NewClient 创建客户端。cookie 为空时按未登录访问。
func NewClient(cookie string) *Client {
	return &Client{
		http: &http.Client{
			Timeout: 30 * time.Second,
			Transport: &http.Transport{
				// B 站 CDN 会分配多个节点，个别节点不通是常态，
				// 连接超时压到 5 秒，好让故障切换足够快。
				DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
				TLSHandshakeTimeout:   8 * time.Second,
				ResponseHeaderTimeout: 15 * time.Second,
				MaxIdleConnsPerHost:   16,
				DisableCompression:    true,
			},
			// B 站短链（b23.tv）需要跟随跳转
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 10 {
					return http.ErrUseLastResponse
				}
				return nil
			},
		},
		cookie: strings.TrimSpace(cookie),
		ua:     DefaultUA,
	}
}

// SetCookie 更新登录态
func (c *Client) SetCookie(cookie string) {
	c.mu.Lock()
	c.cookie = strings.TrimSpace(cookie)
	c.wbiKeys = nil
	c.navCache = nil
	c.mu.Unlock()
}

// Cookie 返回当前登录态
func (c *Client) Cookie() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cookie
}

// IsLogin 是否已登录
func (c *Client) IsLogin(ctx context.Context) bool {
	nav, err := c.Nav(ctx)
	if err != nil {
		return false
	}
	return nav.IsLogin
}

// response 是 B 站接口的统一响应结构
type response struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	TTL     int             `json:"ttl"`
	Data    json.RawMessage `json:"data"`
}

// APIError B 站接口返回的业务错误。
//
// 保留错误码，便于区分「未登录」这类可预期的状态与真正的请求失败。
type APIError struct {
	// Code B 站错误码，-101 表示账号未登录
	Code int
	// Message 错误描述
	Message string
}

// Error 实现 error 接口
func (e *APIError) Error() string {
	return fmt.Sprintf("B 站接口错误: %s", e.Message)
}

// IsNotLogin 判断错误是否是「账号未登录」
func IsNotLogin(err error) bool {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Code == codeNotLogin
	}
	return false
}

// B 站接口错误码
const (
	// codeNotLogin 账号未登录
	codeNotLogin = -101
)

// request 发起一次 GET 请求并解析统一响应结构
func (c *Client) request(ctx context.Context, rawURL string, query url.Values, out interface{}) error {
	full := rawURL
	if len(query) > 0 {
		full = rawURL + "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, full, nil)
	if err != nil {
		return err
	}
	c.applyHeaders(req, false)

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("B 站接口返回 HTTP %d", resp.StatusCode)
	}
	var env response
	if err := json.Unmarshal(body, &env); err != nil {
		return fmt.Errorf("解析 B 站响应失败: %w", err)
	}
	if env.Code != 0 {
		msg := env.Message
		if msg == "" {
			msg = fmt.Sprintf("code=%d", env.Code)
		}
		return &APIError{Code: env.Code, Message: msg}
	}
	if out == nil || len(env.Data) == 0 {
		return nil
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return fmt.Errorf("解析 B 站数据失败: %w", err)
	}
	return nil
}

// applyHeaders 附加 B 站要求的请求头
func (c *Client) applyHeaders(req *http.Request, jsonBody bool) {
	c.mu.Lock()
	cookie := c.cookie
	ua := c.ua
	c.mu.Unlock()

	req.Header.Set("User-Agent", ua)
	req.Header.Set("Referer", Referer)
	req.Header.Set("Origin", Origin)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
}

// getHTML 抓取网页（用于解析短链跳转）
func (c *Client) getHTML(ctx context.Context, rawURL string) (string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", DefaultUA)
	req.Header.Set("Referer", Referer)
	resp, err := c.http.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", "", err
	}
	return string(body), resp.Request.URL.String(), nil
}

// ---- WBI 签名 ----

// wbiKey 是 WBI 签名用的 img_key / sub_key
type wbiKey struct {
	imgKey string
	subKey string
}

// mixinKeyEncTab WBI 混淆表
var mixinKeyEncTab = []int{
	46, 47, 18, 2, 53, 8, 23, 32, 15, 50, 10, 31, 58, 3, 45, 35, 27, 43, 5, 49,
	33, 9, 42, 19, 29, 28, 14, 39, 12, 38, 41, 13, 37, 48, 7, 16, 24, 55, 40,
	61, 26, 17, 0, 1, 60, 51, 30, 4, 22, 25, 54, 21, 56, 59, 6, 63, 57, 62, 11,
	36, 20, 34, 44, 52,
}

// getMixinKey 按混淆表重排 img_key + sub_key 得到 mixin key
func getMixinKey(imgKey, subKey string) string {
	raw := imgKey + subKey
	if len(raw) > 64 {
		raw = raw[:64]
	}
	var sb strings.Builder
	for _, idx := range mixinKeyEncTab {
		if idx < len(raw) {
			sb.WriteByte(raw[idx])
		}
	}
	return sb.String()
}

// getWBIKeys 取得 WBI 密钥（带缓存，10 分钟刷新一次）
func (c *Client) getWBIKeys(ctx context.Context) (*wbiKey, error) {
	c.mu.Lock()
	if c.wbiKeys != nil && time.Since(c.wbiTime) < 10*time.Minute {
		keys := c.wbiKeys
		c.mu.Unlock()
		return keys, nil
	}
	c.mu.Unlock()

	keys, err := c.fetchWBIKeys(ctx)
	if err != nil {
		return nil, fmt.Errorf("获取 WBI 密钥失败: %w", err)
	}
	c.mu.Lock()
	c.wbiKeys = keys
	c.wbiTime = time.Now()
	c.mu.Unlock()
	return keys, nil
}

// fetchWBIKeys 取 WBI 密钥。
//
// 已登录时从 nav 接口顺带取（nav 还会返回账号信息）；
// 未登录时 nav 会直接返回 -101 错误，取不到密钥，
// 这时改用公开的密钥下发接口，否则 WBI 播放接口完全用不了。
func (c *Client) fetchWBIKeys(ctx context.Context) (*wbiKey, error) {
	nav, err := c.Nav(ctx)
	if err == nil && nav != nil && nav.WbiImg.ImgURL != "" && nav.WbiImg.SubURL != "" {
		return &wbiKey{
			imgKey: pickKey(nav.WbiImg.ImgURL),
			subKey: pickKey(nav.WbiImg.SubURL),
		}, nil
	}

	var data struct {
		ImgURL string `json:"img_url"`
		SubURL string `json:"sub_url"`
	}
	if err := c.request(ctx, apiWBIImg, nil, &data); err != nil {
		return nil, err
	}
	if data.ImgURL == "" || data.SubURL == "" {
		return nil, fmt.Errorf("接口未返回密钥")
	}
	return &wbiKey{
		imgKey: pickKey(data.ImgURL),
		subKey: pickKey(data.SubURL),
	}, nil
}

// pickKey 从形如 https://i0.hdslb.com/bfs/wbi/xxx.png 的地址中取出文件名
func pickKey(rawURL string) string {
	if idx := strings.LastIndex(rawURL, "/"); idx >= 0 {
		rawURL = rawURL[idx+1:]
	}
	if idx := strings.LastIndex(rawURL, "."); idx >= 0 {
		rawURL = rawURL[:idx]
	}
	return rawURL
}

// signWBI 为参数加上 WBI 签名（wts + w_rid）
func (c *Client) signWBI(ctx context.Context, query url.Values) error {
	keys, err := c.getWBIKeys(ctx)
	if err != nil {
		return err
	}
	query.Set("wts", strconv.FormatInt(time.Now().Unix(), 10))
	return signWBIWith(query, getMixinKey(keys.imgKey, keys.subKey))
}

// signWBIWith 用给定的 mixin key 计算 w_rid
func signWBIWith(query url.Values, mixinKey string) error {
	// 过滤掉 !'()* 这些字符
	encoded := query.Encode()
	parts := strings.Split(encoded, "&")
	kept := parts[:0]
	for _, p := range parts {
		k := p
		if idx := strings.Index(p, "="); idx >= 0 {
			k = p[:idx]
		}
		if strings.ContainsAny(k, "!'()*") {
			continue
		}
		kept = append(kept, p)
	}
	parts = kept
	sort.Strings(parts)

	payload := strings.Join(parts, "&")
	sum := md5.Sum([]byte(payload + mixinKey))
	query.Set("w_rid", hex.EncodeToString(sum[:]))
	return nil
}
