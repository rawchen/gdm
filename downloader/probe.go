package downloader

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"

	"GDM/config"
	"GDM/models"
)

// ValidateURL 校验下载链接是否合法
func ValidateURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fmt.Errorf("下载链接不能为空")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("下载链接格式不正确: %v", err)
	}
	if u.Scheme == "" || u.Host == "" {
		return fmt.Errorf("下载链接需要包含协议与主机名")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("仅支持 HTTP / HTTPS 协议")
	}
	return nil
}

// Probe 探测文件信息（大小、是否支持断点续传、文件名等）
func Probe(rawURL string, opts RequestOptions, cfg *config.Config) (*models.FileInfo, error) {
	if err := ValidateURL(rawURL); err != nil {
		return nil, err
	}
	client, err := newHTTPClient(cfg)
	if err != nil {
		return nil, err
	}

	info := &models.FileInfo{URL: rawURL}

	// 依次尝试「带 UA」与「不带 UA」：不同 CDN 节点对 UA 的策略完全相反，
	// 只要有一种能拿到文件信息即可。
	//
	// 探测阶段确定的可用组合会被记录到 FileInfo.UserAgent，
	// 下载阶段直接沿用，从而避免下载途中再发生「全局降级」把整任务拖慢。
	var (
		found  bool
		usedUA string
	)
	for _, variant := range opts.variants() {
		got, ok := probeOnce(rawURL, variant, client)
		if !ok {
			continue
		}
		// 已有可用结果时，只有新结果能拿到文件大小才替换
		if !found || (got.TotalSize > 0 && info.TotalSize <= 0) {
			info = got
			usedUA = variant.UserAgent
			found = true
		}
		if info.TotalSize > 0 {
			break
		}
	}

	if !found {
		return nil, fmt.Errorf("无法获取文件信息，请检查链接是否有效")
	}
	if info.FileName == "" {
		info.FileName = guessFileName(rawURL)
	}
	info.Ext = strings.TrimPrefix(strings.ToLower(path.Ext(info.FileName)), ".")
	info.UserAgent = usedUA
	return info, nil
}

// probeOnce 使用指定的请求头组合探测一次文件信息。
// 第二个返回值表示该组合是否拿到了可用响应（HEAD 或 Range GET 至少一个成功）。
func probeOnce(rawURL string, opts RequestOptions, client *http.Client) (*models.FileInfo, bool) {
	info := &models.FileInfo{URL: rawURL}

	// 优先 HEAD
	headReq, err := http.NewRequest(http.MethodHead, rawURL, nil)
	if err != nil {
		return nil, false
	}
	opts.Apply(headReq)
	resp, err := client.Do(headReq)
	headOK := false
	if err == nil {
		resp.Body.Close()
		if resp.StatusCode < 400 {
			applyHeaders(info, resp)
			headOK = true
		}
	}
	if info.TotalSize > 0 {
		return info, true
	}

	// HEAD 不可用（或未给出大小）时退化为 Range GET
	getInfo, err := probeViaGet(rawURL, opts, client)
	if err != nil || getInfo == nil {
		if headOK {
			return info, true
		}
		return nil, false
	}
	mergeFileInfo(info, getInfo)
	return info, true
}

// mergeFileInfo 用 GET 探测的结果补齐 HEAD 缺失的字段
func mergeFileInfo(info, getInfo *models.FileInfo) {
	if info.TotalSize <= 0 {
		info.TotalSize = getInfo.TotalSize
	}
	if info.ContentType == "" {
		info.ContentType = getInfo.ContentType
	}
	if !info.Resumable && getInfo.Resumable {
		info.Resumable = true
		info.AcceptRanges = getInfo.AcceptRanges
	}
	if info.ETag == "" {
		info.ETag = getInfo.ETag
	}
	if info.LastModified == "" {
		info.LastModified = getInfo.LastModified
	}
	if info.FileName == "" {
		info.FileName = getInfo.FileName
	}
	// 真实地址（跳转后的最终 URL）：HEAD 失败退回 Range GET 时，
	// 最终地址只存在于 GET 的响应里，必须补齐，
	// 否则任务仍会用原始分享链接下载（会反复跳转、Range 还可能丢失）。
	if info.FinalURL == "" {
		info.FinalURL = getInfo.FinalURL
	}
}

func probeViaGet(rawURL string, opts RequestOptions, client *http.Client) (*models.FileInfo, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	opts.Apply(req)
	req.Header.Set("Range", "bytes=0-0")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	info := &models.FileInfo{}
	applyHeaders(info, resp)
	// Content-Range: bytes 0-0/12345
	if cr := resp.Header.Get("Content-Range"); cr != "" {
		if idx := strings.LastIndex(cr, "/"); idx >= 0 {
			total := strings.TrimSpace(cr[idx+1:])
			if total != "*" {
				if n, err := strconv.ParseInt(total, 10, 64); err == nil {
					info.TotalSize = n
				}
			}
		}
	}
	if resp.StatusCode == http.StatusPartialContent {
		info.Resumable = true
		info.AcceptRanges = "bytes"
	}
	// 读取并丢弃少量数据
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return info, nil
}

func applyHeaders(info *models.FileInfo, resp *http.Response) {
	info.FinalURL = resp.Request.URL.String()
	if v := resp.Header.Get("Content-Length"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			info.TotalSize = n
		}
	}
	info.ContentType = resp.Header.Get("Content-Type")
	info.ETag = resp.Header.Get("ETag")
	info.LastModified = resp.Header.Get("Last-Modified")
	if ar := resp.Header.Get("Accept-Ranges"); strings.EqualFold(ar, "bytes") {
		info.Resumable = true
		info.AcceptRanges = ar
	}
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		if name := fileNameFromDisposition(cd); name != "" {
			info.FileName = name
		}
	}
}

var filenameStarRe = regexp.MustCompile(`filename\*\s*=\s*([^']*)'([^']*)'([^;]+)`)

// fileNameFromDisposition 从 Content-Disposition 中解析文件名
func fileNameFromDisposition(cd string) string {
	if m := filenameStarRe.FindStringSubmatch(cd); len(m) == 4 {
		if decoded, err := url.PathUnescape(strings.TrimSpace(m[3])); err == nil {
			return sanitizeFileName(decoded)
		}
		return sanitizeFileName(strings.TrimSpace(m[3]))
	}
	idx := strings.Index(strings.ToLower(cd), "filename=")
	if idx < 0 {
		return ""
	}
	rest := strings.TrimSpace(cd[idx+len("filename="):])
	if strings.HasPrefix(rest, "\"") {
		end := strings.Index(rest[1:], "\"")
		if end < 0 {
			return ""
		}
		return sanitizeFileName(rest[1 : end+1])
	}
	if end := strings.Index(rest, ";"); end >= 0 {
		rest = rest[:end]
	}
	return sanitizeFileName(strings.TrimSpace(rest))
}

// guessFileName 从 URL 推断文件名
func guessFileName(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "download"
	}
	name := path.Base(u.Path)
	if name == "" || name == "." || name == "/" {
		return "download"
	}
	return sanitizeFileName(name)
}

// sanitizeFileName 去除文件名中的非法字符
func sanitizeFileName(name string) string {
	replacer := strings.NewReplacer(
		"\\", "_", "/", "_", ":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_",
		"\r", "", "\n", "",
	)
	out := strings.TrimSpace(replacer.Replace(name))
	if out == "" {
		return "download"
	}
	return out
}
