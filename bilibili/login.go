package bilibili

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// 二维码登录状态码
const (
	// QRStatusSuccess 登录成功
	QRStatusSuccess = 0
	// QRStatusExpired 二维码已失效
	QRStatusExpired = 86038
	// QRStatusScanned 已扫码，等待确认
	QRStatusScanned = 86090
	// QRStatusWait 未扫码
	QRStatusWait = 86101
	// QRStatusConfirmed 已确认（部分版本）
	QRStatusConfirmed = 86101
)

// QRCode 二维码信息
type QRCode struct {
	// Key 二维码标识，轮询时带上
	Key string `json:"key"`
	// URL 二维码内容（扫码后跳转的地址）
	URL string `json:"url"`
	// Image 二维码图片（PNG 的 base64，不含 data URI 前缀）
	Image string `json:"image"`
}

// LoginResult 轮询结果
type LoginResult struct {
	// Status 状态码
	Status int `json:"status"`
	// Message 状态描述
	Message string `json:"message"`
	// Cookie 登录成功后的 Cookie
	Cookie string `json:"cookie"`
	// Success 是否登录成功
	Success bool `json:"success"`
}

// GenerateQR 申请登录二维码
func (c *Client) GenerateQR(ctx context.Context) (*QRCode, error) {
	q := url.Values{}
	q.Set("source", "main-fe-header")
	var data struct {
		URL       string `json:"url"`
		QRCodeKey string `json:"qrcode_key"`
	}
	if err := c.request(ctx, apiQRGenerate, q, &data); err != nil {
		return nil, err
	}
	if data.QRCodeKey == "" || data.URL == "" {
		return nil, fmt.Errorf("获取二维码失败：接口未返回数据")
	}
	return &QRCode{Key: data.QRCodeKey, URL: data.URL}, nil
}

// PollQR 轮询二维码登录状态
func (c *Client) PollQR(ctx context.Context, key string) (*LoginResult, error) {
	q := url.Values{}
	q.Set("qrcode_key", key)
	var data struct {
		Code         int    `json:"code"`
		Message      string `json:"message"`
		URL          string `json:"url"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := c.request(ctx, apiQRPoll, q, &data); err != nil {
		return nil, err
	}
	res := &LoginResult{Status: data.Code, Message: data.Message}
	switch data.Code {
	case QRStatusSuccess:
		// 扫码成功后，poll 返回的 url 是一个携带账号凭据的跳转链接，
		// SESSDATA 等字段在它的查询参数里，并不是现成的 Cookie 串，
		// 必须解析出来，否则后续请求都是未登录状态。
		cookie := c.extractLoginCookie(ctx, data.URL)
		if cookie == "" {
			// 少数情况下凭据在 refresh_token 里，这里兜底
			cookie = c.extractLoginCookie(ctx, data.RefreshToken)
		}
		if cookie == "" {
			res.Message = "登录成功但未获取到 Cookie"
			return res, nil
		}
		// 补上 buvid3 等设备标识，提升接口稳定性
		cookie = c.mergeDeviceCookie(ctx, cookie)
		// 校验凭据是否真的生效，避免界面显示「已登录」却拿不到高画质
		if nav, err := NewClient(cookie).Nav(ctx); err != nil {
			if IsNotLogin(err) {
				res.Success = false
				res.Message = "登录凭据无效，请重新扫码"
				return res, nil
			}
		} else if !nav.IsLogin {
			res.Success = false
			res.Message = "登录凭据无效，请重新扫码"
			return res, nil
		}
		res.Cookie = cookie
		res.Success = true
		if res.Message == "" {
			res.Message = "登录成功"
		}
	case QRStatusScanned:
		res.Message = "已扫码，请在手机上确认登录"
	case QRStatusExpired:
		res.Message = "二维码已失效，请重新获取"
	default:
		res.Message = "请使用 B 站客户端扫描二维码"
	}
	return res, nil
}

// normalizeCookie 整理扫码返回的 Cookie 串
func normalizeCookie(raw string) string {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "Cookie: ")
	parts := strings.Split(raw, ";")
	kept := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		kept = append(kept, p)
	}
	return strings.Join(kept, "; ")
}

// loginCookieKeys 登录回传里需要保留的 Cookie 字段
var loginCookieKeys = []string{
	"SESSDATA",
	"bili_jct",
	"DedeUserID",
	"DedeUserID__ckMd5",
	"buvid3",
	"buvid4",
	"b_nut",
	"b_lsid",
	"sid",
	"ssid",
}

// extractLoginCookie 从扫码登录的回传信息里提取 Cookie。
//
// B 站 web 扫码登录成功后，poll 接口返回的 url 形如
//
//	https://passport.biligame.com/crossDomain?SESSDATA=xxx&bili_jct=xxx&...
//
// 账号凭据在查询参数里，需要解析成 Cookie 串；
// 个别版本的凭据改由跳转链接的 Set-Cookie 下发，这时请求一次即可拿到。
func (c *Client) extractLoginCookie(ctx context.Context, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		// 已经是 Cookie 串的形态
		return normalizeCookie(raw)
	}
	if u, err := url.Parse(raw); err == nil && u.Scheme != "" {
		if ck := cookieFromValues(u.Query(), u.Fragment); ck != "" {
			return ck
		}
		if ck := c.fetchSetCookies(ctx, raw); ck != "" {
			return ck
		}
	}
	// 认不出格式时不要把整条跳转链接当成 Cookie 存下来，
	// 否则后续请求带着它，服务端会一直当成未登录。
	return ""
}

// cookieFromValues 从查询参数里挑出登录所需字段拼成 Cookie 串
func cookieFromValues(q url.Values, fragment string) string {
	values := q
	// 少数版本把参数放在 fragment 里
	if fragment != "" {
		if f, err := url.ParseQuery(fragment); err == nil {
			for k, vs := range f {
				if _, ok := values[k]; !ok {
					values[k] = vs
				}
			}
		}
	}
	parts := make([]string, 0, len(loginCookieKeys))
	for _, k := range loginCookieKeys {
		if v := strings.TrimSpace(values.Get(k)); v != "" {
			parts = append(parts, k+"="+v)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, "; ")
}

// fetchSetCookies 请求登录回传链接，收集服务端下发的 Cookie。
//
// 跨域凭据中转是分几跳种下的（先在中间域种一份，再跳到 bilibili 域种一份），
// 每一跳的 Set-Cookie 都要收集，只看最后一跳会漏掉真正的凭据。
func (c *Client) fetchSetCookies(ctx context.Context, rawURL string) string {
	if c.http == nil {
		return ""
	}
	parts := make([]string, 0, 8)
	seen := make(map[string]bool)
	add := func(cks []*http.Cookie) {
		for _, ck := range cks {
			if ck.Name == "" || seen[ck.Name] {
				continue
			}
			seen[ck.Name] = true
			parts = append(parts, ck.Name+"="+ck.Value)
		}
	}

	transport := c.http.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	client := &http.Client{
		Timeout:   20 * time.Second,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			// 收集上一跳响应里下发的 Cookie：
			// 跨域凭据中转是分几跳种下的，只看最后一跳会漏掉真正的凭据
			if len(via) > 0 && via[len(via)-1].Response != nil {
				add(via[len(via)-1].Response.Cookies())
			}
			if len(via) >= 10 {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return ""
	}
	c.applyHeaders(req, false)
	resp, err := client.Do(req)
	if err != nil {
		// 请求出错时，之前几跳可能已经拿到凭据，已在 CheckRedirect 里收集
		return strings.Join(parts, "; ")
	}
	if resp != nil {
		defer resp.Body.Close()
		add(resp.Cookies())
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, "; ")
}

// mergeDeviceCookie 合并设备标识 Cookie（buvid3 等）。
//
// B 站部分接口在没有设备标识时返回 -352 风控错误，
// 带上 buvid3 后成功率明显更高。
func (c *Client) mergeDeviceCookie(ctx context.Context, cookie string) string {
	if strings.Contains(cookie, "buvid3=") {
		return cookie
	}
	spi, err := c.fetchSPI(ctx)
	if err != nil || spi == "" {
		return cookie
	}
	if cookie == "" {
		return spi
	}
	return cookie + "; " + spi
}

// fetchSPI 获取 buvid3 / buvid4
func (c *Client) fetchSPI(ctx context.Context) (string, error) {
	var data struct {
		B3 string `json:"b_3"`
		B4 string `json:"b_4"`
	}
	if err := c.request(ctx, "https://api.bilibili.com/x/frontend/finger/spi", nil, &data); err != nil {
		return "", err
	}
	var parts []string
	if data.B3 != "" {
		parts = append(parts, "buvid3="+data.B3)
	}
	if data.B4 != "" {
		parts = append(parts, "buvid4="+data.B4)
	}
	return strings.Join(parts, "; "), nil
}

// Logout 退出登录
func (c *Client) Logout(ctx context.Context) error {
	q := url.Values{}
	q.Set("bili_ticket", "")
	return c.request(ctx, apiLogout, q, nil)
}

// ParseCookieString 从任意文本中提取 SESSDATA 等关键 Cookie
func ParseCookieString(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	// 支持 "SESSDATA=xxx; bili_jct=yyy" 或 "SESSDATA=xxx, bili_jct=yyy"
	raw = strings.ReplaceAll(raw, ",", ";")
	parts := strings.Split(raw, ";")
	kept := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if idx := strings.Index(p, "="); idx <= 0 {
			continue
		}
		kept = append(kept, p)
	}
	return strings.Join(kept, "; ")
}
