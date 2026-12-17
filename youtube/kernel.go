package youtube

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// GitHub 代理前缀。
//
// 国内直连 GitHub 的 Release API 与下载站经常超时/连不上，
// 这里统一在原始链接前面拼上代理前缀（形如
// https://v4.gh-proxy.org/https://api.github.com/...）。
// 代理不通时会自动退回直连 GitHub 再试一次。
const ghProxyPrefix = "https://v4.gh-proxy.org/"

// 内核下载源
const (
	ytDlpReleaseAPI = ghProxyPrefix + "https://api.github.com/repos/yt-dlp/yt-dlp/releases/latest"
	ytDlpDirectURL  = ghProxyPrefix + "https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp.exe"
	quickjsRelAPI   = ghProxyPrefix + "https://api.github.com/repos/quickjs-ng/quickjs/releases/latest"
)

// proxyURL 给 GitHub 链接加上代理前缀。
//
// 已经带前缀的不重复加，空串原样返回。
func proxyURL(raw string) string {
	u := strings.TrimSpace(raw)
	if u == "" || isProxied(u) {
		return u
	}
	return ghProxyPrefix + u
}

// isProxied 判断链接是否已经走了代理
func isProxied(u string) bool {
	return strings.HasPrefix(strings.TrimSpace(u), ghProxyPrefix)
}

// stripProxy 去掉链接的代理前缀，返回直连地址与是否去掉过
func stripProxy(u string) (string, bool) {
	u = strings.TrimSpace(u)
	if !isProxied(u) {
		return u, false
	}
	return strings.TrimPrefix(u, ghProxyPrefix), true
}

// InstallStage 安装阶段
type InstallStage string

// 安装阶段
const (
	StageDownload InstallStage = "下载中"
	StageVerify   InstallStage = "校验中"
	StageInstall  InstallStage = "安装中"
	StageDone     InstallStage = "完成"
)

// InstallProgress 安装进度
type InstallProgress struct {
	// Component 组件名："yt-dlp"、"quickjs" 或 "ffmpeg"
	Component string `json:"component"`
	// Name 组件显示名
	Name string `json:"name"`
	// Stage 当前阶段
	Stage InstallStage `json:"stage"`
	// Percent 进度百分比 0~100
	Percent float64 `json:"percent"`
	// Message 提示文案
	Message string `json:"message"`
	// Skipped 该组件是否因为已经装好而跳过下载
	Skipped bool `json:"skipped"`
}

// releaseAsset GitHub Release 的一个附件
type releaseAsset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"`
}

// releaseInfo GitHub Release 的一个版本
type releaseInfo struct {
	TagName string         `json:"tag_name"`
	Assets  []releaseAsset `json:"assets"`
}

// fetchRelease 读取 GitHub Release 信息
//
// 代理不通时自动退回直连 GitHub 再试一次。
func fetchRelease(ctx context.Context, apiURL string, client *http.Client) (*releaseInfo, error) {
	info, err := fetchReleaseOnce(ctx, apiURL, client)
	if err == nil {
		return info, nil
	}
	if plain, ok := stripProxy(apiURL); ok {
		if direct, err2 := fetchReleaseOnce(ctx, plain, client); err2 == nil {
			return direct, nil
		}
	}
	return nil, err
}

// fetchReleaseOnce 请求一次 GitHub Release API
func fetchReleaseOnce(ctx context.Context, apiURL string, client *http.Client) (*releaseInfo, error) {
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "GDM")
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("获取版本信息失败：HTTP %d", resp.StatusCode)
	}
	var info releaseInfo
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return nil, err
	}
	return &info, nil
}

// pickAsset 按关键词挑选附件
func pickAsset(assets []releaseAsset, keywords []string, exclude []string) (releaseAsset, bool) {
	for _, a := range assets {
		lower := strings.ToLower(a.Name)
		hit := true
		for _, k := range keywords {
			if !strings.Contains(lower, strings.ToLower(k)) {
				hit = false
				break
			}
		}
		if !hit {
			continue
		}
		skip := false
		for _, e := range exclude {
			if strings.Contains(lower, strings.ToLower(e)) {
				skip = true
				break
			}
		}
		if skip {
			continue
		}
		return a, true
	}
	return releaseAsset{}, false
}

// digestOf 解析 GitHub 给出的 sha256 摘要
func digestOf(asset releaseAsset) string {
	d := strings.TrimSpace(asset.Digest)
	if d == "" {
		return ""
	}
	if i := strings.Index(d, ":"); i >= 0 {
		d = d[i+1:]
	}
	return strings.ToLower(strings.TrimSpace(d))
}

// downloadAsset 下载附件到临时文件，返回文件路径与 sha256
//
// 走代理下载；代理不通时自动退回直连 GitHub 再试一次。
func downloadAsset(ctx context.Context, asset releaseAsset, dst string, client *http.Client, progress func(downloaded, total int64)) (string, error) {
	sum, err := downloadAssetWithRetry(ctx, asset, dst, client, progress)
	if err == nil {
		return sum, nil
	}
	// 代理挂了（超时、被墙、限流）就改走直连
	if plain, ok := stripProxy(asset.URL); ok {
		direct := asset
		direct.URL = plain
		if sum2, err2 := downloadAssetWithRetry(ctx, direct, dst, client, progress); err2 == nil {
			return sum2, nil
		}
	}
	return "", err
}

// downloadAssetWithRetry 带重试与断点续传的下载
//
// 大文件（ffmpeg 的 Windows 构建包约 170MB）在弱网下很容易中断，
// 因此这里带「重试 + Range 断点续传」：
//   - 中断后带上已下载的字节重新请求，服务端返回 206 就接着写；
//   - 服务端忽略 Range（返回 200）就清空临时文件从头重下；
//   - HTTP 4xx 这类重试也没用的错误直接失败。
func downloadAssetWithRetry(ctx context.Context, asset releaseAsset, dst string, client *http.Client, progress func(downloaded, total int64)) (string, error) {
	if client == nil {
		client = http.DefaultClient
	}

	const maxAttempts = 4
	var lastErr error

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if attempt > 1 {
			// 退避一下再重试，给网络一点恢复时间
			select {
			case <-ctx.Done():
				return "", ctx.Err()
			case <-time.After(time.Duration(attempt-1) * time.Second):
			}
		}

		_, err := downloadOnce(ctx, asset, dst, client, progress)
		if err == nil {
			sum, err := fileSHA256(dst)
			if err != nil {
				return "", err
			}
			return sum, nil
		}

		lastErr = err
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		// 重试也救不回来的错误（HTTP 4xx 之类）直接返回
		var fatal fatalDownloadError
		if errors.As(err, &fatal) {
			return "", err
		}
		// 续传位置对不上时，把临时文件清掉，下一轮从头开始
		if errors.Is(err, errResumeMismatch) {
			_ = os.Remove(dst)
		}
	}

	return "", lastErr
}

// fatalDownloadError 表示重试也无法恢复的错误
type fatalDownloadError struct {
	err error
}

func (e fatalDownloadError) Error() string { return e.err.Error() }
func (e fatalDownloadError) Unwrap() error { return e.err }

// errResumeMismatch 表示服务端的续传起点与本地已有字节对不上
var errResumeMismatch = errors.New("续传起点与服务端不一致")

// downloadOnce 下载一次（支持续传），返回已落盘的字节数
func downloadOnce(ctx context.Context, asset releaseAsset, dst string, client *http.Client, progress func(downloaded, total int64)) (int64, error) {
	have := int64(0)
	if fi, err := os.Stat(dst); err == nil && fi.Size() > 0 {
		have = fi.Size()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, asset.URL, nil)
	if err != nil {
		return have, fatalDownloadError{err}
	}
	req.Header.Set("User-Agent", "GDM")
	if have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}

	resp, err := client.Do(req)
	if err != nil {
		return have, err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK, http.StatusPartialContent:
	default:
		return have, fatalDownloadError{fmt.Errorf("下载 %s 失败：HTTP %d", asset.Name, resp.StatusCode)}
	}

	// 服务端返回 206 才是真正的续传；返回 200 说明它忽略了 Range，只能从头重下
	appendMode := resp.StatusCode == http.StatusPartialContent
	if appendMode {
		if start, ok := contentRangeStart(resp.Header.Get("Content-Range")); ok && start != have {
			return have, fmt.Errorf("%w（服务端 %d，本地 %d）", errResumeMismatch, start, have)
		}
	} else {
		have = 0
	}

	flags := os.O_CREATE | os.O_WRONLY
	if appendMode {
		flags |= os.O_APPEND
	} else {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(dst, flags, 0o644)
	if err != nil {
		return have, err
	}
	defer f.Close()

	buf := make([]byte, 256*1024)
	downloaded := have
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				return downloaded, werr
			}
			downloaded += int64(n)
			if progress != nil {
				progress(downloaded, asset.Size)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return downloaded, rerr
		}
	}
	return downloaded, nil
}

// contentRangeStart 解析 Content-Range 头里的起始字节
//
// 形如 "bytes 1024-2047/4096"，取其中的 1024。
func contentRangeStart(v string) (int64, bool) {
	v = strings.TrimSpace(v)
	if !strings.HasPrefix(v, "bytes ") {
		return 0, false
	}
	v = strings.TrimPrefix(v, "bytes ")
	if i := strings.Index(v, "-"); i > 0 {
		v = v[:i]
	}
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

// fileSHA256 计算文件的 sha256 摘要
func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// containsAny 判断字符串是否包含其中任意一个子串
func containsAny(s string, list []string) bool {
	for _, item := range list {
		if strings.Contains(s, item) {
			return true
		}
	}
	return false
}

// pickQuickJSAsset 挑选适合当前平台的 QuickJS 附件
//
// quickjs-ng 的发布里同时有解释器（qjs-*）和编译器（qjsc-*），
// 两者文件名只差一个字母，挑错了装上去 yt-dlp 也跑不起来；
// 所以优先按平台拼出确切的文件名精确匹配，匹配不到再退回打分挑。
func pickQuickJSAsset(assets []releaseAsset) (releaseAsset, bool) {
	want, ok := quickJSAssetName(runtime.GOOS, runtime.GOARCH)
	if ok {
		for _, a := range assets {
			if strings.EqualFold(a.Name, want) {
				return a, true
			}
		}
	}
	return pickQuickJSAssetLoose(assets)
}

// quickJSAssetName 按平台拼出 quickjs-ng 发布里的附件名
//
// 发布里的命名是固定的 qjs-<os>-<arch>[.exe]。
// 架构名各平台不统一：Linux 用 aarch64，macOS 用 arm64，所以要分开写。
func quickJSAssetName(goos, goarch string) (string, bool) {
	switch goos {
	case "windows":
		switch goarch {
		case "amd64":
			return "qjs-windows-x86_64.exe", true
		case "386":
			return "qjs-windows-x86.exe", true
		}
	case "linux":
		switch goarch {
		case "amd64":
			return "qjs-linux-x86_64", true
		case "arm64":
			return "qjs-linux-aarch64", true
		}
	case "darwin":
		switch goarch {
		case "amd64":
			return "qjs-darwin-x86_64", true
		case "arm64":
			return "qjs-darwin-arm64", true
		}
	}
	return "", false
}

// pickQuickJSAssetLoose 精确匹配不到时的兜底挑选
func pickQuickJSAssetLoose(assets []releaseAsset) (releaseAsset, bool) {
	var osKeys []string
	switch runtime.GOOS {
	case "windows":
		osKeys = []string{"windows"}
	case "linux":
		osKeys = []string{"linux"}
	case "darwin":
		osKeys = []string{"darwin"}
	default:
		return releaseAsset{}, false
	}
	exclude := []string{
		"android", "macos", "wasm", "wasi", "i386", "i686",
		"mips", "ppc", "riscv", "s390", "loong", "freestanding", "source", "tar", "zip",
		"cosmo",
	}
	best := releaseAsset{}
	bestScore := -1
	for _, a := range assets {
		lower := strings.ToLower(a.Name)
		// 必须是解释器：qjsc 是编译器，文件名只差一个字母
		if !strings.HasPrefix(lower, "qjs") || strings.HasPrefix(lower, "qjsc") {
			continue
		}
		if containsAny(lower, exclude) {
			continue
		}
		if !containsAny(lower, osKeys) {
			continue
		}
		score := 0
		if strings.Contains(lower, "64") {
			score += 2
		}
		if strings.HasSuffix(lower, ".exe") {
			score += 2
		}
		if score > bestScore {
			best, bestScore = a, score
		}
	}
	if bestScore < 0 {
		return releaseAsset{}, false
	}
	return best, true
}

// installFile 把下载好的文件安装到目标路径（先校验摘要，再原子替换）
func installFile(tmpPath, dstPath, wantDigest string) error {
	if wantDigest != "" {
		// 逐块算摘要，不把整个文件读进内存（ffmpeg 的包有 170MB）
		got, err := fileSHA256(tmpPath)
		if err != nil {
			return err
		}
		if !strings.EqualFold(got, wantDigest) {
			return fmt.Errorf("文件校验失败（期望 %s，实际 %s）", wantDigest, got)
		}
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(tmpPath, 0o755); err != nil {
			return err
		}
	}
	// Windows 下 Rename 不能覆盖已存在的文件，先移除旧文件再改名
	if err := os.Remove(dstPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.Rename(tmpPath, dstPath)
}

// InstallKernel 下载并安装解析内核：yt-dlp + JS 运行时（系统 node 优先，没有则装 QuickJS）+ ffmpeg（可选）。
//
// 只补齐「缺的那几个」：已经装好且能正常运行的组件一律跳过，不再重复下载。
//   - yt-dlp：内核目录里已有能用的 yt-dlp 就跳过；
//   - JS 运行时：系统里有 node/deno 就直接用，内核目录里已有 QuickJS 也跳过；
//   - ffmpeg：内核目录或系统 PATH 里已有就跳过。
//
// 因此「只缺 JS 运行时」时只会去下载 QuickJS，不会把 yt-dlp、ffmpeg 重下一遍。
//
// 安装完成后用户无需再手动安装任何东西。
//
// client 用于下载，可以是带代理的客户端。
func InstallKernel(ctx context.Context, toolsDir string, client *http.Client, progress func(InstallProgress)) error {
	if toolsDir == "" {
		toolsDir = DefaultToolsDir()
	}
	if err := os.MkdirAll(toolsDir, 0o755); err != nil {
		return err
	}
	// 先探测现状，只装缺的那几个
	deps := DetectEx(toolsDir, "")
	needYTDlp, needQuickJS, needFfmpeg := missingComponents(deps)

	// yt-dlp：已经有能用的就跳过，避免重复下载几十 MB
	if needYTDlp {
		if err := installYtDlp(ctx, toolsDir, client, progress); err != nil {
			return err
		}
	} else {
		reportSkipped(progress, "yt-dlp", "yt-dlp",
			"yt-dlp 已安装"+versionText(deps.YtDlpVersion)+"，跳过下载")
	}

	// JS 运行时：只用内核目录里的 QuickJS。
	// 系统里的 node/deno 解不开 n challenge，不再作为可用运行时。
	if needQuickJS {
		if err := installQuickJS(ctx, toolsDir, client, progress); err != nil {
			return err
		}
	} else {
		reportSkipped(progress, "quickjs", "JS 运行时 (QuickJS)",
			"QuickJS 已安装"+versionText(deps.RuntimeVersion)+"，跳过下载")
	}

	// ffmpeg 是可选组件：2K/4K（VP9/AV1）与 Opus 高音质要靠它合成 MP4，
	// 但装不上也不影响基础的 H.264 下载，所以这里只提示不中断安装。
	if needFfmpeg {
		if err := installFfmpeg(ctx, toolsDir, client, progress); err != nil {
			if progress != nil {
				progress(InstallProgress{
					Component: "ffmpeg",
					Name:      "ffmpeg",
					Stage:     StageDone,
					Percent:   100,
					Message:   "ffmpeg 安装失败（不影响基础下载）：" + err.Error(),
				})
			}
		}
	} else {
		reportSkipped(progress, "ffmpeg", "ffmpeg",
			"ffmpeg 已安装"+versionText(deps.FfmpegVersion)+"，跳过下载")
	}
	// 版本号变了，缓存要作废，否则界面还显示旧版本
	InvalidateVersionCache()
	return nil
}

// missingComponents 根据探测结果算出这次还需要安装哪些组件。
//
// 已经装好且能正常运行的组件一律跳过，只补缺的那几个：
//   - yt-dlp 已就绪 → 不用再下；
//   - JS 运行时：内核目录里的 QuickJS 可用 → 不用再下；
//   - ffmpeg：内核目录或系统 PATH 里已有 → 不用再下。
func missingComponents(deps *Deps) (needYTDlp, needQuickJS, needFfmpeg bool) {
	if deps == nil {
		return true, true, true
	}
	return !deps.YtDlpReady, !deps.RuntimeReady, !deps.FfmpegReady
}

// reportSkipped 汇报一个因为「已经装好」而跳过下载的组件
func reportSkipped(progress func(InstallProgress), component, name, msg string) {
	if progress == nil {
		return
	}
	progress(InstallProgress{
		Component: component,
		Name:      name,
		Stage:     StageDone,
		Percent:   100,
		Message:   msg,
		Skipped:   true,
	})
}

// versionText 把版本号拼成「（版本号）」的样子，版本未知时返回空串
func versionText(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	return "（" + v + "）"
}

// installYtDlp 下载并安装 yt-dlp
func installYtDlp(ctx context.Context, toolsDir string, client *http.Client, progress func(InstallProgress)) error {
	report := func(stage InstallStage, pct float64, msg string) {
		if progress != nil {
			progress(InstallProgress{
				Component: "yt-dlp",
				Name:      "yt-dlp",
				Stage:     stage,
				Percent:   pct,
				Message:   msg,
			})
		}
	}
	report(StageDownload, 0, "正在获取 yt-dlp 版本信息…")

	asset := releaseAsset{Name: ytDlpName, URL: ytDlpDirectURL}
	if info, err := fetchRelease(ctx, ytDlpReleaseAPI, client); err == nil {
		if a, ok := pickAsset(info.Assets, []string{"yt-dlp.exe"}, nil); ok {
			asset = a
		}
	}
	// API 返回的是 github.com 直链，同样要走代理
	asset.URL = proxyURL(asset.URL)

	dst := YtDlpPath(toolsDir)
	tmp := filepath.Join(toolsDir, ytDlpName+".download")
	_, err := downloadAsset(ctx, asset, tmp, client, func(done, total int64) {
		pct := 0.0
		if total > 0 {
			pct = float64(done) / float64(total) * 100
		}
		report(StageDownload, pct, fmt.Sprintf("正在下载 yt-dlp… %.0f%%", pct))
	})
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	report(StageVerify, 0, "正在校验 yt-dlp…")
	if err := installFile(tmp, dst, digestOf(asset)); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	report(StageDone, 100, "yt-dlp 安装完成")
	return nil
}

// installQuickJS 下载并安装 QuickJS（作为 yt-dlp 的 JS 运行时）
func installQuickJS(ctx context.Context, toolsDir string, client *http.Client, progress func(InstallProgress)) error {
	report := func(stage InstallStage, pct float64, msg string) {
		if progress != nil {
			progress(InstallProgress{
				Component: "quickjs",
				Name:      "JS 运行时 (QuickJS)",
				Stage:     stage,
				Percent:   pct,
				Message:   msg,
			})
		}
	}
	report(StageDownload, 0, "正在获取 QuickJS 版本信息…")

	info, err := fetchRelease(ctx, quickjsRelAPI, client)
	if err != nil {
		return fmt.Errorf("获取 QuickJS 版本信息失败：%w", err)
	}
	asset, ok := pickQuickJSAsset(info.Assets)
	if !ok {
		return errors.New("没有找到适用于当前平台的 QuickJS 文件")
	}
	// API 返回的是 github.com 直链，同样要走代理
	asset.URL = proxyURL(asset.URL)

	dst := QjsPath(toolsDir)
	tmp := filepath.Join(toolsDir, qjsName+".download")
	_, err = downloadAsset(ctx, asset, tmp, client, func(done, total int64) {
		pct := 0.0
		if total > 0 {
			pct = float64(done) / float64(total) * 100
		}
		report(StageDownload, pct, fmt.Sprintf("正在下载 QuickJS… %.0f%%", pct))
	})
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	report(StageVerify, 0, "正在校验 QuickJS…")
	if err := installFile(tmp, dst, digestOf(asset)); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	report(StageDone, 100, "JS 运行时安装完成")
	return nil
}

// kernelTimeout 内核安装的整体超时
//
// ffmpeg 的 Windows 构建包约 170MB，慢速网络下单个文件就可能要几分钟，
// 因此这里给到 20 分钟。
const kernelTimeout = 20 * time.Minute

// InstallKernelWithTimeout 带超时的内核安装
func InstallKernelWithTimeout(toolsDir string, client *http.Client, progress func(InstallProgress)) error {
	ctx, cancel := context.WithTimeout(context.Background(), kernelTimeout)
	defer cancel()
	return InstallKernel(ctx, toolsDir, client, progress)
}
