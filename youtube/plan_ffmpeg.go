package youtube

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"GDM/models"
)

// buildFFmpegPlan 生成「下载视频流 + 合成最终文件」的计划。
//
// VP9/AV1（WebM）与 Opus 音频没法用本地 remux 直接拼：
// WebM 是 EBML 结构，本地合并器只认 MP4 家族的文件。
// 因此这里只下载视频流（整文件），音频流在下载完成后单独取回，
// 交给 ffmpeg 无损封装（视频码流原样复制）。
func buildFFmpegPlan(ctx context.Context, d *Deps, client *http.Client, pageURL string, q Quality, title string, urls map[string]string, extra []string, ua string) (*Plan, error) {
	if d == nil || !d.FfmpegReady {
		return nil, fmt.Errorf("该清晰度需要 ffmpeg 才能合成，请先安装解析内核")
	}
	if client == nil {
		client = http.DefaultClient
	}

	ids := []string{q.VideoID}
	if q.AudioID != "" {
		ids = append(ids, q.AudioID)
	}
	if !hasAllFormats(urls, ids) {
		resolved, err := resolveURLs(ctx, d, pageURL, ids, extra)
		if err != nil {
			return nil, err
		}
		urls = resolved
	}
	videoURL := urls[q.VideoID]
	if videoURL == "" {
		return nil, fmt.Errorf("取不到视频流地址")
	}
	audioURL := urls[q.AudioID]
	if q.AudioID != "" && audioURL == "" {
		return nil, fmt.Errorf("取不到音频流地址")
	}

	videoSize, err := remoteSize(ctx, client, videoURL, ua)
	if err != nil {
		return nil, fmt.Errorf("获取视频流大小失败：%w", err)
	}
	var audioSize int64
	if audioURL != "" {
		audioSize, err = remoteSize(ctx, client, audioURL, ua)
		if err != nil {
			return nil, fmt.Errorf("获取音频流大小失败：%w", err)
		}
	}

	videoExt := q.Ext
	if videoExt == "" {
		videoExt = "webm"
	}
	parts := []models.FilePart{{
		URL:         videoURL,
		RemoteStart: 0,
		RemoteEnd:   videoSize - 1,
		FileStart:   0,
		Size:        videoSize,
	}}
	spec := ResolverSpec{
		URL:           pageURL,
		VideoFormatID: q.VideoID,
		AudioFormatID: q.AudioID,
		VideoStart:    0,
		VideoSize:     videoSize,
		AudioStart:    0,
		AudioSize:     audioSize,
		FileStart:     0,
		FFmpeg:        true,
		AudioCodec:    q.ACodec,
		AudioExt:      q.AudioExt,
		VideoExt:      videoExt,
	}
	data, _ := json.Marshal(spec)

	return &Plan{
		// 中间文件就是视频流本身（webm/mp4），
		// 合成后会被替换成同名的最终文件（WebM 原样输出或 MP4）
		FileName:     buildFileName(title, q.Label, videoExt),
		Title:        title,
		TotalSize:    videoSize,
		Parts:        parts,
		DataOffset:   0,
		Quality:      q.Label,
		Ext:          videoExt,
		ResolverData: string(data),
	}, nil
}

// MergeFFmpeg 把已下载的视频流与音频流合成为最终文件。
//
// 视频流已经在本地（下载任务的目标文件），这里再取回音频流，
// 用 ffmpeg 无损封装（视频码流原样复制）：
//
//   - WebM 视频 + Opus 音频 → 原样输出 WebM，两条码流都不重新编码；
//   - 其它组合 → 输出 MP4，视频原样复制，Opus 音频转成 AAC 192k。
//
// 返回合成后的文件路径；合成成功后中间的视频流文件会被删除。
func MergeFFmpeg(ctx context.Context, d *Deps, client *http.Client, ffmpegPath, videoPath string, spec ResolverSpec, pageURL string, extra []string, report func(string)) (string, error) {
	if d == nil || !d.FfmpegReady {
		return "", fmt.Errorf("未安装 ffmpeg，无法合成文件")
	}
	if client == nil {
		client = http.DefaultClient
	}

	videoExt := spec.VideoExt
	if videoExt == "" {
		videoExt = strings.TrimPrefix(strings.ToLower(filepath.Ext(videoPath)), ".")
	}
	outExt := targetExt(videoExt, spec.AudioCodec)
	base := strings.TrimSuffix(videoPath, filepath.Ext(videoPath))
	outPath := base + "." + outExt

	// 与中间文件同名时（WebM 原样输出），先写临时文件再替换，
	// 否则 ffmpeg 会一边读一边写同一个文件。
	muxPath := outPath
	if muxPath == videoPath {
		muxPath = base + ".mux." + outExt
	}

	// 音频流单独取回：Opus 160kbps 也就每小时几十 MB，很快。
	//
	// 这是整条链路里唯一脆弱的一环：直链带时效签名，CDN 连接也可能半开不动。
	// 所以失败时重新取一次直链再试，而不是让整个任务卡在这里。
	audioPath := ""
	if spec.AudioFormatID != "" {
		ext := spec.AudioExt
		if ext == "" {
			ext = "m4a"
		}
		audioPath = videoPath + ".audio." + ext
		if report != nil {
			if spec.AudioSize > 0 {
				report(fmt.Sprintf("正在下载音频流（%.1f MB）…", float64(spec.AudioSize)/(1024*1024)))
			} else {
				report("正在下载音频流…")
			}
		}

		var lastErr error
		for attempt := 0; attempt < 2; attempt++ {
			urls, err := resolveURLs(ctx, d, pageURL, []string{spec.AudioFormatID}, extra)
			if err != nil {
				lastErr = err
				continue
			}
			audioURL := urls[spec.AudioFormatID]
			if audioURL == "" {
				lastErr = fmt.Errorf("取不到音频流地址")
				continue
			}
			// 音频流只有几 MB，但 CDN 连接可能半开不动。
			// 给一个明确超时，避免任务永远停在「正在下载音频流」。
			dlCtx, cancel := context.WithTimeout(ctx, audioDownloadTimeout)
			// 分段并行下载：整文件 GET 会被 CDN 限速到几十 KB/s，
			// 而带 Range 的分段请求能到 MB/s（详见 downloadAudioStream）。
			err = downloadAudioStream(dlCtx, client, audioURL, audioPath, UA, spec.AudioSize, func(done, total int64) {
				if report == nil || total <= 0 {
					return
				}
				report(fmt.Sprintf("正在下载音频流（%.1f MB）… %.0f%%",
					float64(total)/(1024*1024), float64(done)*100/float64(total)))
			})
			cancel()
			if err == nil {
				lastErr = nil
				break
			}
			lastErr = err
			os.Remove(audioPath)
			if report != nil {
				report(fmt.Sprintf("音频流下载失败，正在重试…（%v）", err))
			}
		}
		if lastErr != nil {
			os.Remove(audioPath)
			return "", fmt.Errorf("下载音频流失败：%w", lastErr)
		}
		defer os.Remove(audioPath)
	}

	totalSize := spec.VideoSize + spec.AudioSize
	if err := MuxTo(ctx, ffmpegPath, videoPath, audioPath, muxPath, spec.AudioCodec, totalSize, report); err != nil {
		os.Remove(muxPath)
		return "", err
	}
	if muxPath != outPath {
		if err := os.Rename(muxPath, outPath); err != nil {
			return "", fmt.Errorf("替换合成结果失败：%w", err)
		}
	}

	// 合成成功后删掉中间文件（视频流原始文件）；
	// WebM 原样输出时它就是最终文件本身，不能删。
	if videoPath != outPath {
		os.Remove(videoPath)
	}
	return outPath, nil
}

// targetExt 决定合成后的封装。
//
// WebM 视频 + Opus 音频 → 保持 WebM：两条码流同封装，都能原样复制，
// 这正是 YouTube 在 2K/4K 上的原生形态，一个字节都不用改。
// 其它组合 → MP4：WebM 容器只收 Opus/Vorbis 音频，
// 而 MP4 里的 Opus 又很多播放器不认，所以都收敛到 MP4。
func targetExt(videoExt, audioCodec string) string {
	if videoExt == "webm" && isOpus(audioCodec) {
		return "webm"
	}
	return "mp4"
}

// audioDownloadTimeout 音频流下载的超时。
//
// 音频流只有几 MB，正常几秒就下完；给 5 分钟足够覆盖慢速网络，
// 又能保证 CDN 连接半开不动时不会把任务永久挂住。
const audioDownloadTimeout = 5 * time.Minute

// downloadToFile 下载整个文件到本地路径
func downloadToFile(ctx context.Context, client *http.Client, url, dst, ua string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	if ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	req.Header.Set("Referer", Referer)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	// 服务端声明了长度就必须下满：
	// 少一截的音频流照样能封装成功，出来的文件却只有声音没有画面。
	want := resp.ContentLength
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	written, err := io.Copy(f, resp.Body)
	if err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if want > 0 && written != want {
		return fmt.Errorf("文件不完整：只收到 %d/%d 字节", written, want)
	}
	return nil
}
