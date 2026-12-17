package youtube

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"GDM/hiddenexec"
)

// infoCacheTTL 解析结果复用时间。
//
// 用户从「解析」到「确认下载」可能间隔几分钟；GoogleVideo 直链有效期远长于
// 这个窗口，期间标题和清晰度也基本不会变，没必要重新跑 yt-dlp。
// 主动重新解析会覆盖缓存。
const infoCacheTTL = 30 * time.Minute

type cachedInfo struct {
	info *Info
	urls map[string]string
	at   time.Time
}

var infoCache = struct {
	mu sync.Mutex
	m  map[string]cachedInfo
}{m: map[string]cachedInfo{}}

// infoCacheKey 把页面地址、代理和 yt-dlp 额外参数一起作为缓存键。
// 换代理或换 Cookie 后，解析结果可能不同，不能复用旧缓存。
func infoCacheKey(pageURL string, d *Deps, extra []string) string {
	var b strings.Builder
	b.WriteString(pageURL)
	b.WriteByte(0)
	if d != nil {
		b.WriteString(d.Proxy)
		b.WriteByte(0)
		// ffmpeg 有没有会影响可用清晰度（VP9/AV1 与 Opus），
		// 装/卸 ffmpeg 后不能复用旧缓存
		if d.FfmpegReady {
			b.WriteString("ffmpeg")
		}
	}
	b.WriteByte(0)
	b.WriteString(strings.Join(extra, "\x00"))
	return b.String()
}

// CachedInfo 取近期解析过的元信息与对应格式的直链。
// 缓存未命中或已过期时返回 nil。
func CachedInfo(pageURL string, d *Deps, extra []string) (*Info, map[string]string) {
	key := infoCacheKey(pageURL, d, extra)

	infoCache.mu.Lock()
	defer infoCache.mu.Unlock()
	e, ok := infoCache.m[key]
	if !ok || time.Since(e.at) > infoCacheTTL {
		return nil, nil
	}
	return e.info, cloneFormatURLs(e.urls)
}

// cacheInfo 保存一次解析的结果。
func cacheInfo(key string, info *Info, urls map[string]string) {
	infoCache.mu.Lock()
	defer infoCache.mu.Unlock()

	now := time.Now()
	for k, e := range infoCache.m {
		if now.Sub(e.at) > infoCacheTTL {
			delete(infoCache.m, k)
		}
	}
	infoCache.m[key] = cachedInfo{info: info, urls: cloneFormatURLs(urls), at: now}
}

func cloneFormatURLs(src map[string]string) map[string]string {
	if src == nil {
		return nil
	}
	dst := make(map[string]string, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

// Info 是视频元信息
type Info struct {
	ID         string    `json:"id"`
	Title      string    `json:"title"`
	Duration   int       `json:"duration"`
	Uploader   string    `json:"uploader"`
	Thumbnail  string    `json:"thumbnail"`
	WebpageURL string    `json:"webpageUrl"`
	Qualities  []Quality `json:"qualities"`
	// AudioOnly 纯音频（m4a）选项
	AudioOnly *Quality `json:"audioOnly,omitempty"`
}

// Quality 是一个可选的清晰度
type Quality struct {
	// Label 显示名，如 "1080p60"
	Label string `json:"label"`
	// Height 垂直分辨率
	Height int `json:"height"`
	// FPS 帧率
	FPS int `json:"fps"`
	// VideoID 视频流 format_id
	VideoID string `json:"videoId"`
	// AudioID 音频流 format_id
	AudioID string `json:"audioId"`
	// Size 预估总大小
	Size int64 `json:"size"`
	// VCodec 视频编码
	VCodec string `json:"vCodec"`
	// ACodec 音频编码
	ACodec string `json:"aCodec"`
	// Ext 封装格式
	Ext string `json:"ext"`
	// AudioExt 音频流的封装格式（m4a / webm）
	AudioExt string `json:"audioExt,omitempty"`
	// Codec 视频编码族的显示名（AV1 / VP9 / H.264）
	Codec string `json:"codec,omitempty"`
	// NeedsFFmpeg 是否需要 ffmpeg 才能合成
	//
	// H.264 + MP4 + AAC 的组合可以由本地 remux 直接拼出 MP4；
	// 其余组合（VP9/AV1 的 WebM、Opus 音频）必须交给 ffmpeg 封装。
	NeedsFFmpeg bool `json:"needsFfmpeg,omitempty"`
}

// ytFormat 是 yt-dlp 输出里的单个格式
type ytFormat struct {
	FormatID string `json:"format_id"`
	Ext      string `json:"ext"`
	Height   int    `json:"height"`
	// FPS 帧率。
	//
	// yt-dlp 给的 fps 不一定是整数：可能是 23.976、59.94 这类小数帧率，
	// 也可能是 0.07331378299120235 这种异常值，所以这里必须用 float64 接收，
	// 用 int 接收会直接反序列化失败。
	FPS            float64 `json:"fps"`
	VCodec         string  `json:"vcodec"`
	ACodec         string  `json:"acodec"`
	Filesize       int64   `json:"filesize"`
	FilesizeApprox int64   `json:"filesize_approx"`
	TBR            float64 `json:"tbr"`
	// Protocol 传输协议。
	//
	// YouTube 除了一般的 https 直链，还会给出 HLS（m3u8_native）与
	// 故事板（mhtml）；那些不是可下载的媒体文件，必须排除。
	Protocol string `json:"protocol"`
	// URL 是 yt-dlp -J 里已解析好的直链。
	//
	// 确认下载时直接用它，省掉一次 --simulate 子进程；
	// 直链过期后仍由 Resolver 重新签发。
	URL string `json:"url"`
}

// fpsInt 把 yt-dlp 给出的帧率归一化成整数帧率。
//
// 小于 1 的值（null、0 或 0.0733… 这类异常值）按「帧率未知」处理，返回 0。
func (f ytFormat) fpsInt() int {
	if f.FPS < 1 {
		return 0
	}
	return int(math.Round(f.FPS))
}

// size 返回格式大小（优先用精确值）
func (f ytFormat) size() int64 {
	if f.Filesize > 0 {
		return f.Filesize
	}
	return f.FilesizeApprox
}

// ytInfoJSON 是 yt-dlp -J 的输出结构（只取需要的字段）
type ytInfoJSON struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Duration 时长，直播等场景可能是小数，所以用 float64 接收
	Duration   float64    `json:"duration"`
	Uploader   string     `json:"uploader"`
	Thumbnail  string     `json:"thumbnail"`
	WebpageURL string     `json:"webpage_url"`
	Formats    []ytFormat `json:"formats"`
}

// runYTDlp 执行 yt-dlp 并返回标准输出
func runYTDlp(ctx context.Context, d *Deps, extra []string, args ...string) ([]byte, error) {
	if d == nil || !d.YtDlpReady {
		return nil, fmt.Errorf("yt-dlp 不可用，请先安装解析内核")
	}
	base := []string{"--ignore-config", "--no-warnings", "--no-color"}
	base = append(base, runtimeArgs(d)...)
	base = append(base, extra...)
	base = append(base, args...)

	cmd := hiddenexec.CommandContext(ctx, d.YtDlpPath, base...)
	if d.Proxy != "" {
		// yt-dlp 读不到 Go 端的代理配置，这里用环境变量传给它
		cmd.Env = append(os.Environ(),
			"http_proxy="+d.Proxy,
			"https_proxy="+d.Proxy,
			"HTTP_PROXY="+d.Proxy,
			"HTTPS_PROXY="+d.Proxy,
		)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("yt-dlp 执行失败：%s", msg)
	}
	return stdout.Bytes(), nil
}

// FetchInfo 解析视频元信息与可选清晰度。
//
// 解析结果会短期缓存，并一并保存 yt-dlp -J 返回的格式直链，
// 供随后生成下载计划时复用。
func FetchInfo(ctx context.Context, d *Deps, pageURL string, extra []string) (*Info, error) {
	out, err := runYTDlp(ctx, d, extra, "-J", "--no-playlist", pageURL)
	if err != nil {
		return nil, err
	}
	var raw ytInfoJSON
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, fmt.Errorf("解析 yt-dlp 输出失败：%w", err)
	}

	urls := make(map[string]string, len(raw.Formats))
	for i := range raw.Formats {
		f := &raw.Formats[i]
		if f.FormatID != "" && f.URL != "" {
			urls[f.FormatID] = f.URL
		}
	}
	info := buildInfo(&raw, d != nil && d.FfmpegReady)
	cacheInfo(infoCacheKey(pageURL, d, extra), info, urls)
	return info, nil
}

// isAVC 判断是否为 H.264 视频编码
func isAVC(vcodec string) bool {
	v := strings.ToLower(vcodec)
	return strings.HasPrefix(v, "avc1") || strings.HasPrefix(v, "avc3")
}

// isAAC 判断是否为 AAC 音频编码
func isAAC(acodec string) bool {
	return strings.HasPrefix(strings.ToLower(acodec), "mp4a")
}

// isOpus 判断是否为 Opus 音频编码
func isOpus(acodec string) bool {
	return strings.HasPrefix(strings.ToLower(acodec), "opus")
}

// videoCodec 视频编码族
type videoCodec int

// 视频编码族
const (
	codecUnknown videoCodec = iota
	// codecAVC H.264
	codecAVC
	// codecVP9 VP9
	codecVP9
	// codecAV1 AV1
	codecAV1
)

// codecOf 判断视频编码族
func codecOf(vcodec string) videoCodec {
	v := strings.ToLower(strings.TrimSpace(vcodec))
	switch {
	case strings.HasPrefix(v, "avc1"), strings.HasPrefix(v, "avc3"):
		return codecAVC
	case strings.HasPrefix(v, "vp09"), strings.HasPrefix(v, "vp9"):
		return codecVP9
	case strings.HasPrefix(v, "av01"), strings.HasPrefix(v, "av1"):
		return codecAV1
	}
	return codecUnknown
}

// name 编码族的显示名
func (c videoCodec) name() string {
	switch c {
	case codecAVC:
		return "H.264"
	case codecVP9:
		return "VP9"
	case codecAV1:
		return "AV1"
	}
	return ""
}

// priority 同分辨率下的编码优先级：AV1 > VP9 > H.264。
//
// 同一档分辨率下，编码越先进画质越好、体积越小，
// 因此同一分组里优先选编码更新的那条流。
func (c videoCodec) priority() int {
	switch c {
	case codecAV1:
		return 3
	case codecVP9:
		return 2
	case codecAVC:
		return 1
	}
	return 0
}

// minFPS 返回一组帧率里的最小值；没有已知帧率时返回 0。
func minFPS(set map[int]bool) int {
	best := 0
	for fps := range set {
		if best == 0 || fps < best {
			best = fps
		}
	}
	return best
}

// buildInfo 从 yt-dlp 的原始输出整理出可用的清晰度列表
//
// 选流原则是「YouTube 原始给的是哪个就用哪个」，不额外转码：
//
//   - 1080p 及以下用 MP4（H.264 + AAC）：这是 YouTube 在这一档的原生供给，
//     本地 remux 就能拼出标准 MP4，系统自带播放器、剪辑软件都能直接打开；
//   - 2K/4K 用 WebM（VP9/AV1 + Opus）：这是 YouTube 在这些档位唯一的原生供给，
//     视频与音频同封装，交给 ffmpeg 无损封装即可，码流一个字节都不改。
//
// modern 表示是否可以用 ffmpeg：
//
//   - 有 ffmpeg：放开 VP9/AV1（WebM）与 Opus 高音质，2K/4K 也能下载；
//   - 没有 ffmpeg：只保留「MP4 封装 + H.264 视频 + AAC 音频」，
//     因为本地合并（remux）只处理 MP4 家族的文件。
func buildInfo(raw *ytInfoJSON, modern bool) *Info {
	info := &Info{
		ID:         raw.ID,
		Title:      raw.Title,
		Duration:   int(math.Round(raw.Duration)),
		Uploader:   raw.Uploader,
		Thumbnail:  raw.Thumbnail,
		WebpageURL: raw.WebpageURL,
	}

	// 音频按封装分开挑：MP4 视频配 AAC，WebM 视频配 Opus。
	// 这样 1080p 全程不需要 ffmpeg，2K/4K 的两条流又是同封装，合成时都能原样复制。
	aacAudio := bestAACFormat(raw.Formats)
	opusAudio := bestOpusFormat(raw.Formats)

	// 视频：按「分辨率 + 帧率」分组，同组先按封装挑
	//（1080p 及以下用 MP4，2K/4K 用 WebM），
	// 同封装再按编码（AV1 > VP9 > H.264）与码率择优。
	// 分辨率相同但帧率不同（如 1080p 与 1080p60）要分开列出，
	// 否则高帧率会把同分辨率的普通帧率版本盖掉。
	type vKey struct {
		height int
		fps    int
	}

	// 先筛出所有可用的视频格式
	var candidates []*ytFormat
	for i := range raw.Formats {
		f := &raw.Formats[i]
		codec := codecOf(f.VCodec)
		if codec == codecUnknown {
			continue
		}
		switch f.Ext {
		case "mp4":
			// MP4 容器里只有 H.264 能走本地 remux
			if codec != codecAVC {
				continue
			}
		case "webm":
			// WebM（VP9/AV1）必须交给 ffmpeg
			if !modern || codec == codecAVC {
				continue
			}
		default:
			continue
		}
		// 排除 HLS（m3u8_native）与故事板（mhtml）
		if f.Protocol != "" && f.Protocol != "https" && f.Protocol != "http" {
			continue
		}
		// 排除自带音频的合并格式（如 360p 的 format 18）：
		// 那种格式的 mdat 里混着音频样本，合并后 mdat 会多出一截无用数据
		if f.ACodec != "none" && f.ACodec != "" {
			continue
		}
		if f.Height <= 0 {
			continue
		}
		candidates = append(candidates, f)
	}

	// 记录每个分辨率下已知的帧率，
	// 用来给「帧率未知」（null 或异常小数）的格式找一个归属分组，
	// 否则同一分辨率会被拆成两组，界面上出现两个同名清晰度。
	knownFPS := map[int]map[int]bool{}
	for _, f := range candidates {
		fps := f.fpsInt()
		if fps <= 0 {
			continue
		}
		if knownFPS[f.Height] == nil {
			knownFPS[f.Height] = map[int]bool{}
		}
		knownFPS[f.Height][fps] = true
	}

	byKey := map[vKey]*ytFormat{}
	for _, f := range candidates {
		fps := f.fpsInt()
		if fps <= 0 {
			fps = minFPS(knownFPS[f.Height])
		}
		k := vKey{height: f.Height, fps: fps}
		cur, ok := byKey[k]
		if !ok {
			byKey[k] = f
			continue
		}
		if betterFormat(f, cur, k.height) {
			byKey[k] = f
		}
	}

	// 排序：分辨率降序，同分辨率按帧率降序
	keys := make([]vKey, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].height != keys[j].height {
			return keys[i].height > keys[j].height
		}
		return keys[i].fps > keys[j].fps
	})

	used := map[string]bool{}
	for _, k := range keys {
		f := byKey[k]
		q := Quality{
			Label:   fmt.Sprintf("%dp", k.height),
			Height:  k.height,
			FPS:     k.fps,
			VideoID: f.FormatID,
			VCodec:  f.VCodec,
			Ext:     f.Ext,
			Codec:   codecOf(f.VCodec).name(),
		}
		if k.fps > 30 {
			q.Label = fmt.Sprintf("%dp%d", k.height, k.fps)
		}
		if used[q.Label] && k.fps > 0 {
			// 同一分辨率下多个帧率分组撞了标签，补上帧率区分
			q.Label = fmt.Sprintf("%dp%d", k.height, k.fps)
		}
		for i := 2; used[q.Label]; i++ {
			q.Label = fmt.Sprintf("%dp%d-%d", k.height, k.fps, i)
		}
		used[q.Label] = true
		// 音频跟着视频的封装走：MP4 视频配 AAC，WebM 视频配 Opus。
		// 对应那一族缺失时才退而求其次用另一族（这时需要 ffmpeg 重新封装）。
		audio := aacAudio
		if f.Ext == "webm" {
			audio = opusAudio
		}
		if audio == nil {
			audio = opusAudio
			if audio == nil {
				audio = aacAudio
			}
		}
		if audio != nil {
			q.AudioID = audio.FormatID
			q.ACodec = audio.ACodec
			q.AudioExt = audio.Ext
			q.Size = f.size() + audio.size()
		} else {
			q.Size = f.size()
		}
		q.NeedsFFmpeg = needsFFmpeg(f, audio)
		info.Qualities = append(info.Qualities, q)
	}

	if bestAudio := bestAudioFormat(raw.Formats, modern); bestAudio != nil {
		audioExt := bestAudio.Ext
		if audioExt == "" {
			audioExt = "m4a"
		}
		audioLabel := "仅音频 (M4A)"
		if isOpus(bestAudio.ACodec) {
			audioLabel = "仅音频 (OPUS)"
		}
		info.AudioOnly = &Quality{
			Label:   audioLabel,
			AudioID: bestAudio.FormatID,
			ACodec:  bestAudio.ACodec,
			Size:    bestAudio.size(),
			Ext:     audioExt,
		}
	}
	return info
}

// mp4MaxHeight MP4 封装能覆盖的最大分辨率。
//
// YouTube 的原生供给本来就是分段的：1080p 及以下给 MP4（H.264 + AAC），
// 2K/4K 只给 WebM（VP9/AV1 + Opus）。
// 所以「原始给的是哪个就用哪个」在清晰度上就是这条分界线。
const mp4MaxHeight = 1080

// containerRank 给出封装在该分辨率下的优先级（数值小的优先）。
//
// 1080p 及以下优先 MP4（系统播放器、剪辑软件都能直接打开），
// 2K/4K 优先 WebM（YouTube 在这些档位只给这一种）。
func containerRank(f *ytFormat, height int) int {
	isWebM := f.Ext == "webm"
	if height > mp4MaxHeight {
		if isWebM {
			return 0
		}
		return 1
	}
	if isWebM {
		return 1
	}
	return 0
}

// betterFormat 判断候选流 a 是否比 b 更适合这个分辨率。
//
// 先比封装（1080p 用 MP4、2K/4K 用 WebM），
// 同封装再比编码（AV1 > VP9 > H.264），最后比码率。
func betterFormat(a, b *ytFormat, height int) bool {
	if ra, rb := containerRank(a, height), containerRank(b, height); ra != rb {
		return ra < rb
	}
	if pa, pb := codecOf(a.VCodec).priority(), codecOf(b.VCodec).priority(); pa != pb {
		return pa > pb
	}
	return a.TBR > b.TBR
}

// bestAACFormat 挑出最好的 AAC 音频流（MP4/M4A 家族）。
//
// MP4 视频配的就是它：YouTube 在 1080p 档的原生音轨，
// 本地 remux 就能拼出标准 MP4，不用 ffmpeg。
func bestAACFormat(formats []ytFormat) *ytFormat {
	var best *ytFormat
	for i := range formats {
		f := &formats[i]
		if f.VCodec != "none" && f.VCodec != "" {
			continue
		}
		if f.Protocol != "" && f.Protocol != "https" && f.Protocol != "http" {
			continue
		}
		if !isAAC(f.ACodec) {
			continue
		}
		if f.Ext != "m4a" && f.Ext != "mp4" {
			continue
		}
		if best == nil || f.TBR > best.TBR {
			best = f
		}
	}
	return best
}

// bestOpusFormat 挑出最好的 Opus 音频流（WebM 家族）。
//
// WebM 视频配的就是它：2K/4K 的原生音轨，和视频流同封装，
// 合成时两条码流都能原样复制，不需要转码。
func bestOpusFormat(formats []ytFormat) *ytFormat {
	var best *ytFormat
	for i := range formats {
		f := &formats[i]
		if f.VCodec != "none" && f.VCodec != "" {
			continue
		}
		if f.Protocol != "" && f.Protocol != "https" && f.Protocol != "http" {
			continue
		}
		if !isOpus(f.ACodec) {
			continue
		}
		if f.Ext != "webm" {
			continue
		}
		if best == nil || f.TBR > best.TBR {
			best = f
		}
	}
	return best
}

// bestAudioFormat 挑出纯音频下载用的音轨。
//
// 有 ffmpeg 时优先 Opus（YouTube 的高音质档，160kbps），
// 没有 ffmpeg 时只能用 AAC/m4a（Opus 只能原样下载成 webm）。
func bestAudioFormat(formats []ytFormat, modern bool) *ytFormat {
	if modern {
		if f := bestOpusFormat(formats); f != nil {
			return f
		}
	}
	return bestAACFormat(formats)
}

// needsFFmpeg 判断这个组合是否必须交给 ffmpeg。
//
// 只有「H.264 + MP4 + AAC(m4a)」能由本地 remux 直接拼出 MP4，
// 其余组合都要 ffmpeg 参与。
func needsFFmpeg(video, audio *ytFormat) bool {
	if video == nil {
		return false
	}
	if codecOf(video.VCodec) != codecAVC || video.Ext != "mp4" {
		return true
	}
	if audio == nil {
		return false
	}
	if !isAAC(audio.ACodec) {
		return true
	}
	if audio.Ext != "m4a" && audio.Ext != "mp4" {
		return true
	}
	return false
}
