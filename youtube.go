package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"GDM/downloader"
	"GDM/models"
	"GDM/mp4flat"
	"GDM/mp4frag"
	"GDM/youtube"
)

// ytCtx 取解析 YouTube 用的上下文。
//
// 解析要跑一次 yt-dlp 子进程、再分别探测两条流的远端布局，
// 比普通接口慢得多，因此留出比较宽裕的超时。
func (a *App) ytCtx() (context.Context, context.CancelFunc) {
	if a.ctx != nil {
		return context.WithTimeout(a.ctx, 180*time.Second)
	}
	return context.WithTimeout(context.Background(), 180*time.Second)
}

// ytPostCtx 后处理（取音频流 + ffmpeg 封装）用的上下文。
//
// 解析阶段（跑一次 yt-dlp、再探测两条流的远端布局）很快，180 秒够用；
// 但后处理要下载整条音频流，再把几百 MB 的视频流重新封装一遍，
// 慢网络下很容易超过三分钟，被连带取消掉。
// 所以这里单独给一个宽松的超时。
func (a *App) ytPostCtx() (context.Context, context.CancelFunc) {
	base := context.Background()
	if a.ctx != nil {
		base = a.ctx
	}
	return context.WithTimeout(base, 90*time.Minute)
}

// ytToolsDir 解析内核目录
//
// 新版界面不再让用户填写，内核目录由程序自己决定；
// 旧配置里手动指定过的目录仍然生效。
func (a *App) ytToolsDir() string {
	if a.cfg != nil {
		if dir := strings.TrimSpace(a.cfg.Youtube.ToolsDir); dir != "" {
			return dir
		}
	}
	return youtube.DefaultToolsDir()
}

// ytFfmpegPath 用户自定义的 ffmpeg 路径（设置里可填）
func (a *App) ytFfmpegPath() string {
	if a.cfg != nil {
		return strings.TrimSpace(a.cfg.Youtube.FfmpegPath)
	}
	return ""
}

// ytDeps 检测解析内核状态
func (a *App) ytDeps() *youtube.Deps {
	deps := youtube.DetectEx(a.ytToolsDir(), a.ytFfmpegPath())
	if a.cfg != nil {
		// yt-dlp 是独立子进程，读不到 Go 端的代理配置，
		// 这里把代理地址一并带出去，由 runYTDlp 用环境变量传给它。
		deps.Proxy = downloader.ProxyAddress(a.cfg)
	}
	return deps
}

// ytCookiesFile 配置里的 Cookie 文件路径
func (a *App) ytCookiesFile() string {
	if a.cfg == nil {
		return ""
	}
	return strings.TrimSpace(a.cfg.Youtube.CookiesFile)
}

// ytExtraArgs 传给 yt-dlp 的额外参数
//
// 除了用户在设置里填的原始参数，还会按需补上 --cookies。
func (a *App) ytExtraArgs() []string {
	if a.cfg == nil {
		return nil
	}
	var extra []string
	if raw := strings.TrimSpace(a.cfg.Youtube.ExtraArgs); raw != "" {
		extra = strings.Fields(raw)
	}
	return youtube.CookieArgs(extra, a.cfg.Youtube.CookiesFile)
}

// ytClient 解析用的 HTTP 客户端（带代理）
func (a *App) ytClient() (*http.Client, error) {
	return downloader.NewHTTPClient(a.cfg)
}

// YoutubeKernelStatus 返回解析内核的安装状态
func (a *App) YoutubeKernelStatus() *youtube.Deps {
	return a.ytDeps()
}

// YoutubeInstallKernel 一键安装解析内核（yt-dlp + QuickJS 运行时）
//
// 安装过程通过 "youtube:kernel" 事件汇报进度。
func (a *App) YoutubeInstallKernel() error {
	client, err := a.ytClient()
	if err != nil {
		return err
	}
	return youtube.InstallKernelWithTimeout(a.ytToolsDir(), client, func(p youtube.InstallProgress) {
		a.bus.Emit("youtube:kernel", p)
	})
}

// YoutubeCookieStatus 检查 Cookie 文件能不能用
//
// path 为空时检查配置里保存的那个；
// 传入路径则检查该路径，方便设置页在用户改完输入框后立刻看到结果。
func (a *App) YoutubeCookieStatus(path string) *youtube.CookieStatus {
	if strings.TrimSpace(path) == "" {
		path = a.ytCookiesFile()
	}
	return youtube.InspectCookies(path)
}

// YoutubeParse 解析 YouTube 视频，返回标题与可用清晰度
func (a *App) YoutubeParse(rawURL string) (*youtube.Info, error) {
	ctx, cancel := a.ytCtx()
	defer cancel()

	deps := a.ytDeps()
	if !deps.Ready {
		return nil, fmt.Errorf("%s", deps.Message)
	}
	return youtube.FetchInfo(ctx, deps, youtube.PageURL(rawURL), a.ytExtraArgs())
}

// YoutubeBuildPlan 生成下载信息，可直接用于新建任务
func (a *App) YoutubeBuildPlan(rawURL string, quality string) (*models.FileInfo, error) {
	ctx, cancel := a.ytCtx()
	defer cancel()

	deps := a.ytDeps()
	if !deps.Ready {
		return nil, fmt.Errorf("%s", deps.Message)
	}
	client, err := a.ytClient()
	if err != nil {
		return nil, err
	}
	pageURL := youtube.PageURL(rawURL)
	extra := a.ytExtraArgs()

	// 优先复用「解析」阶段的 yt-dlp 结果（含已解析好的格式直链），
	// 避免确认下载时再跑一次 -J 和一次 --simulate。
	info, urls := youtube.CachedInfo(pageURL, deps, extra)
	if info == nil {
		info, err = youtube.FetchInfo(ctx, deps, pageURL, extra)
		if err != nil {
			return nil, err
		}
		info, urls = youtube.CachedInfo(pageURL, deps, extra)
	}
	q := youtube.FindQuality(info, quality)
	if q == nil {
		return nil, fmt.Errorf("没有可用的清晰度")
	}
	plan, err := youtube.BuildPlan(ctx, deps, client, pageURL, info, urls, *q, youtube.UA, extra)
	if err != nil {
		return nil, err
	}
	return plan.ToFileInfo(), nil
}

// registerYoutubeResolver 注册 YouTube 下载地址重签发器与本地修复器。
//
// GoogleVideo 的直链带时效签名，续传时可能已经过期，
// 过期后按任务里保存的参数重新签发，保证能接上进度。
//
// 渐进式 MP4 不需要后处理器：合并后的 moov 在下载开始前就已在本地生成好。
// 分片 MP4 需要两步后处理：先修正分片里的轨道号与分片序号，
// 再摊平成渐进式 MP4，让 Windows 自带播放器等通用软件也能直接打开。
func (a *App) registerYoutubeResolver() {
	if a.manager == nil {
		return
	}
	a.manager.SetResolver(youtube.ResolverName, func(data string) ([]models.FilePart, error) {
		ctx, cancel := a.ytCtx()
		defer cancel()

		deps := a.ytDeps()
		if !deps.Ready {
			return nil, fmt.Errorf("%s", deps.Message)
		}
		client, err := a.ytClient()
		if err != nil {
			return nil, err
		}
		return youtube.ResolveParts(ctx, deps, client, data, youtube.UA, a.ytExtraArgs())
	})
	a.manager.SetPostProcessor(youtube.ResolverName, func(data string, path string, parts []models.FilePart, report func(string)) (string, error) {
		var spec youtube.ResolverSpec
		if err := json.Unmarshal([]byte(data), &spec); err != nil {
			return "", fmt.Errorf("解析 YouTube 下载参数失败: %w", err)
		}

		// 2K/4K（VP9/AV1 的 WebM）与 Opus 高音质：本地合并器只认 MP4，
		// 这类文件要走 ffmpeg —— 视频流下载完成后取回音频流，
		// 原样封装成 WebM（码流不重新编码）。
		if spec.FFmpeg {
			// 后处理比解析慢得多（下载音频流 + 封装几百 MB），
			// 用单独的宽松超时，别被解析阶段的 180 秒连带取消。
			ctx, cancel := a.ytPostCtx()
			defer cancel()

			deps := a.ytDeps()
			ffmpegPath, ok := youtube.FindFfmpegEx(a.ytFfmpegPath(), a.ytToolsDir())
			if !ok {
				return "", fmt.Errorf("未找到 ffmpeg，无法合成文件，请重新安装解析内核")
			}
			client, err := a.ytClient()
			if err != nil {
				return "", err
			}
			out, err := youtube.MergeFFmpeg(ctx, deps, client, ffmpegPath, path, spec, spec.URL, a.ytExtraArgs(), report)
			if err != nil {
				return "", err
			}
			return out, nil
		}

		if spec.FragmentFix == nil {
			return "", nil
		}
		fix := *spec.FragmentFix
		if err := mp4frag.ApplyFix(path, parts, fix); err != nil {
			return "", err
		}
		// 分片 MP4 只有 FFmpeg/PotPlayer 一类解析器能读，Windows 自带播放器
		// 走 Media Foundation，读不出分片里的音频样本。摊平成标准 MP4 后
		// 所有常见播放器都能直接打开，且不需要重新编码或额外安装解码器。
		vp, ap := parts[fix.VideoPartIndex], parts[fix.AudioPartIndex]
		return "", mp4flat.Convert(path,
			mp4flat.Region{Start: vp.FileStart, Size: vp.Size},
			mp4flat.Region{Start: ap.FileStart, Size: ap.Size},
		)
	})
}
