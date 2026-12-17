package youtube

import (
	"context"
	"strings"
	"sync"
	"time"

	"GDM/hiddenexec"
)

// versionTimeout 执行版本查询命令的超时
const versionTimeout = 10 * time.Second

// versionCacheTTL 版本缓存有效期
const versionCacheTTL = time.Minute

// cachedVersion 缓存的版本信息
type cachedVersion struct {
	version string
	at      time.Time
}

// versionCache 缓存「可执行文件 → 版本号」。
//
// yt-dlp 是几十 MB 的打包程序，启动一次要几百毫秒；
// 每次打开设置都重新问一遍版本会明显卡顿，因此缓存一小段时间。
var versionCache = struct {
	mu sync.Mutex
	m  map[string]cachedVersion
}{m: map[string]cachedVersion{}}

// cachedVersionOf 读取缓存的版本号，缓存不存在或已过期返回空串
func cachedVersionOf(key string) string {
	versionCache.mu.Lock()
	defer versionCache.mu.Unlock()
	e, ok := versionCache.m[key]
	if !ok || time.Since(e.at) > versionCacheTTL {
		return ""
	}
	return e.version
}

// cacheVersion 写入版本缓存
func cacheVersion(key, version string) {
	versionCache.mu.Lock()
	defer versionCache.mu.Unlock()
	versionCache.m[key] = cachedVersion{version: version, at: time.Now()}
}

// InvalidateVersionCache 清空版本缓存。
//
// 安装或升级内核后调用，避免继续显示旧版本号。
func InvalidateVersionCache() {
	versionCache.mu.Lock()
	defer versionCache.mu.Unlock()
	versionCache.m = map[string]cachedVersion{}
}

// Deps 描述解析内核的安装状态
type Deps struct {
	// ToolsDir 内核目录
	ToolsDir string `json:"toolsDir"`
	// YtDlpPath yt-dlp 可执行文件路径
	YtDlpPath string `json:"ytDlpPath"`
	// YtDlpVersion yt-dlp 版本
	YtDlpVersion string `json:"ytDlpVersion"`
	// YtDlpReady yt-dlp 是否可用
	YtDlpReady bool `json:"ytDlpReady"`
	// RuntimePath JS 运行时可执行文件路径
	RuntimePath string `json:"runtimePath"`
	// RuntimeKind JS 运行时类型
	RuntimeKind string `json:"runtimeKind"`
	// RuntimeVersion JS 运行时版本
	RuntimeVersion string `json:"runtimeVersion"`
	// RuntimeReady JS 运行时是否可用
	RuntimeReady bool `json:"runtimeReady"`
	// RuntimeBundled 运行时是否来自随包分发（true 表示用户本机无需安装）
	RuntimeBundled bool `json:"runtimeBundled"`
	// FfmpegPath ffmpeg 可执行文件路径
	FfmpegPath string `json:"ffmpegPath"`
	// FfmpegVersion ffmpeg 版本
	FfmpegVersion string `json:"ffmpegVersion"`
	// FfmpegReady 是否检测到 ffmpeg
	//
	// ffmpeg 用于把 2K/4K（VP9/AV1 的 WebM）与 Opus 高音质合成为 MP4；
	// 没有它就只能下载 H.264 + AAC（最高 1080p）。
	FfmpegReady bool `json:"ffmpegReady"`
	// Proxy 代理地址（如 http://127.0.0.1:7897）；为空表示直连。
	// yt-dlp 是独立子进程，读不到 Go 端的代理配置，需要通过环境变量传入。
	Proxy string `json:"proxy"`
	// Ready 整体是否就绪
	Ready bool `json:"ready"`
	// Message 就绪状态说明
	Message string `json:"message"`
}

// Detect 检测解析内核状态。
//
// JS 运行时只认内核目录里的 QuickJS：系统里的 node/deno 解不开
// YouTube 的 n challenge，用它们会取不到任何音视频直链。
func Detect(toolsDir string) *Deps {
	return DetectEx(toolsDir, "")
}

// DetectEx 检测解析内核状态，customFfmpeg 是用户自己指定的 ffmpeg 路径。
//
// JS 运行时只认内核目录里的 QuickJS。
func DetectEx(toolsDir, customFfmpeg string) *Deps {
	if toolsDir == "" {
		toolsDir = DefaultToolsDir()
	}
	d := &Deps{ToolsDir: toolsDir}

	d.YtDlpPath = YtDlpPath(toolsDir)
	if v, err := runVersion(d.YtDlpPath, "--version"); err == nil {
		d.YtDlpVersion = v
		d.YtDlpReady = true
	}

	// JS 运行时：只用装在内核目录里的 QuickJS。
	//
	// 不再探测系统里的 node/deno：它们虽然能启动，却解不开 YouTube 的
	// n challenge，结果是 yt-dlp 拿不到任何音视频直链，
	// 报「Requested format is not available」，下载直接失败。
	if v, err := runVersion(QjsPath(toolsDir), "--version"); err == nil {
		d.RuntimePath = QjsPath(toolsDir)
		d.RuntimeKind = RuntimeQuickJS
		d.RuntimeVersion = v
		d.RuntimeReady = true
		d.RuntimeBundled = true
	}

	// ffmpeg：用户指定路径 → 内核目录 → 系统 PATH。
	// 有它才能下载 2K/4K（VP9/AV1 的 WebM）与 Opus 高音质。
	if p, ok := FindFfmpegEx(customFfmpeg, toolsDir); ok {
		d.FfmpegPath = p
		d.FfmpegReady = true
		if v, err := runVersion(p, "-version"); err == nil {
			d.FfmpegVersion = ffmpegVersionOf(v)
		}
	}

	d.Ready = d.YtDlpReady && d.RuntimeReady
	switch {
	case d.Ready:
		d.Message = "解析内核已就绪"
	case !d.YtDlpReady:
		d.Message = "缺少 yt-dlp，请先安装解析内核"
	default:
		d.Message = "缺少 JS 运行时（QuickJS），请先安装解析内核"
	}
	return d
}

// runtimeArgs 返回传给 yt-dlp 的 JS 运行时参数。
//
// yt-dlp 2025.11.12 起解 n 参数必须有外部 JS 运行时，
// 这里显式指定 QuickJS 路径，不依赖用户的 PATH。
func runtimeArgs(d *Deps) []string {
	if d == nil || !d.RuntimeReady {
		return nil
	}
	return []string{"--js-runtimes", d.RuntimeKind + ":" + d.RuntimePath}
}

// runVersion 执行命令并取回第一行输出（版本号）
func runVersion(name string, args ...string) (string, error) {
	key := name + " " + strings.Join(args, " ")
	if v := cachedVersionOf(key); v != "" {
		return v, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), versionTimeout)
	defer cancel()
	cmd := hiddenexec.CommandContext(ctx, name, args...)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	line := strings.TrimSpace(string(out))
	if i := strings.IndexAny(line, "\r\n"); i > 0 {
		line = line[:i]
	}
	cacheVersion(key, line)
	return line, nil
}
