package bilibili

import "strings"

// 图片缩略参数。
//
// B 站图片 CDN 支持在原图地址后追加尺寸参数，服务端会裁剪并转成 webp：
//
//	封面  @672w_378h_1c.webp → 672x378
//	头像  @96w_96h_1c.webp   → 96x96
//
// 封面原图常有几百 KB（1920x1080 的 jpg 约 640KB），
// 而界面上的封面只有 120x72，不裁剪等于为一个缩略图拉整张原图。
const (
	coverThumb  = "@672w_378h_1c.webp"
	avatarThumb = "@96w_96h_1c.webp"
)

// normalizeImageURL 把 B 站返回的图片地址统一成 https。
//
// B 站的视频详情接口（data.pic）与番剧季信息接口（cover）返回的都是
// http 明文地址，而桌面端页面运行在安全上下文中，
// 直接加载 http 图片会被浏览器当作混合内容拦掉，表现为封面裂图。
//
// 另外两种地址也一并处理：
//   - 协议相对地址（//i0.hdslb.com/...）：补全成 https
//   - 已是 https 的地址：原样保留
func normalizeImageURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	switch {
	case strings.HasPrefix(s, "//"):
		return "https:" + s
	case strings.HasPrefix(strings.ToLower(s), "http://"):
		return "https://" + s[len("http://"):]
	}
	return s
}

// coverURL 归一化封面地址，并追加缩略参数。
func coverURL(raw string) string {
	s := normalizeImageURL(raw)
	if s == "" {
		return ""
	}
	if hasImageSuffix(s) {
		return s
	}
	return s + coverThumb
}

// avatarURL 归一化头像地址，并追加缩略参数。
func avatarURL(raw string) string {
	s := normalizeImageURL(raw)
	if s == "" {
		return ""
	}
	if hasImageSuffix(s) {
		return s
	}
	return s + avatarThumb
}

// hasImageSuffix 判断地址里是否已经带了尺寸参数。
//
// 尺寸参数挂在最后一段路径上（如 xxx.jpg@672w_378h_1c.webp），
// 因此只看最后一段，避免误判路径里的其它 "@"。
func hasImageSuffix(s string) bool {
	last := s
	if idx := strings.LastIndex(s, "/"); idx >= 0 {
		last = s[idx+1:]
	}
	return strings.Contains(last, "@")
}
