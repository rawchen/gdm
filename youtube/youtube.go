package youtube

import (
	"encoding/base64"
	"net/url"
	"regexp"
	"strings"

	"GDM/models"
)

// ResolverName 解析器标识。
//
// 与任务模型里的 Resolver 字段对应：下载引擎发现直链过期时，
// 按这个标识找回重新签发地址的逻辑。
const ResolverName = "youtube"

// 下载 YouTube 直链时使用的浏览器 UA 与 Referer。
//
// GoogleVideo 的 CDN 会对非浏览器 UA 做限速（甚至拒绝），
// 因此这里固定使用浏览器 UA，不跟随全局设置变化。
const (
	// UA 浏览器 User-Agent
	UA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/122.0.0.0 Safari/537.36"
	// Referer 站点 Referer
	Referer = "https://www.youtube.com/"
)

// QualityAudio 仅音频选项的标签。
//
// 视频清晰度用 "1080p" 这类标签标识，纯音频用这个固定标签区分。
const QualityAudio = "audio"

// videoIDRe 匹配纯视频 ID（11 位 [A-Za-z0-9_-]）
var videoIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

// IsYouTubeURL 判断链接是否指向 YouTube。
//
// 支持三种常见写法：
//   - 完整链接（https://www.youtube.com/watch?v=…）
//   - 短链接（https://youtu.be/…）
//   - 纯视频 ID（dQw4w9WgXcQ）
func IsYouTubeURL(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	if videoIDRe.MatchString(s) {
		return true
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	host = strings.TrimPrefix(host, "www.")
	switch host {
	case "youtu.be", "youtube-nocookie.com":
		return true
	}
	if host == "youtube.com" || strings.HasSuffix(host, ".youtube.com") {
		return true
	}
	// 各国站点的独立域名（youtube.de / youtube.co.jp 等）
	if strings.HasPrefix(host, "youtube.") && len(host) > len("youtube.") {
		return true
	}
	return false
}

// PageURL 把用户输入的链接规范化成 yt-dlp 能识别的视频页地址。
//
// 纯视频 ID 会被补成标准 watch 链接。
func PageURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if videoIDRe.MatchString(s) {
		return "https://www.youtube.com/watch?v=" + s
	}
	return s
}

// FindQuality 按标签查找清晰度。
//
// label 为空时返回最高可用清晰度；标签找不到时同样退回最高，
// 避免因界面与后端版本不一致导致直接失败。
func FindQuality(info *Info, label string) *Quality {
	if info == nil {
		return nil
	}
	if label == QualityAudio {
		return info.AudioOnly
	}
	if label != "" {
		for i := range info.Qualities {
			if info.Qualities[i].Label == label {
				return &info.Qualities[i]
			}
		}
	}
	if len(info.Qualities) > 0 {
		return &info.Qualities[0]
	}
	return info.AudioOnly
}

// ToFileInfo 转成下载器使用的文件信息。
//
// 远端只需要下载两条流的样本数据（渐进式是 mdat，分片式是分片区），
// 本地生成的头部（ftyp + 合并后的 moov）作为 PrefixData 写进文件，
// 因此整个过程不需要 ffmpeg。
func (p *Plan) ToFileInfo() *models.FileInfo {
	info := &models.FileInfo{
		FileName:     p.FileName,
		TotalSize:    p.TotalSize,
		Resumable:    true,
		Ext:          p.Ext,
		ContentType:  contentTypeOf(p.Ext),
		Parts:        p.Parts,
		DataOffset:   p.DataOffset,
		PrefixData:   base64.StdEncoding.EncodeToString(p.Prefix),
		Resolver:     ResolverName,
		ResolverData: p.ResolverData,
		UserAgent:    UA,
	}
	if len(p.Parts) > 0 {
		info.URL = p.Parts[0].URL
	}
	return info
}

// contentTypeOf 按扩展名给出 MIME 类型
func contentTypeOf(ext string) string {
	switch strings.ToLower(strings.TrimPrefix(ext, ".")) {
	case "mp4":
		return "video/mp4"
	case "m4a":
		return "audio/mp4"
	case "webm":
		return "video/webm"
	default:
		return "application/octet-stream"
	}
}

// buildFileName 用标题与清晰度拼出文件名
//
// 标题过长时截断，给清晰度后缀留出空间，避免超出路径长度限制。
func buildFileName(title, quality, ext string) string {
	base := sanitize(title)
	if base == "" {
		base = "YouTube"
	}
	// 按字符截断，不能按字节切，否则会把多字节字符切成乱码
	if r := []rune(base); len(r) > 100 {
		base = strings.TrimSpace(string(r[:100]))
	}
	return base + " [" + quality + "]." + ext
}
