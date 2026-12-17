package youtube

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"GDM/models"
	"GDM/mp4frag"
	"GDM/remux"
)

// Plan 是一次下载的完整计划
type Plan struct {
	// FileName 目标文件名
	FileName string `json:"fileName"`
	// TotalSize 目标文件总大小
	TotalSize int64 `json:"totalSize"`
	// Prefix 本地生成的文件头（ftyp + 合并后的 moov）
	Prefix []byte `json:"-"`
	// Parts 远端片段列表
	Parts []models.FilePart `json:"parts"`
	// DataOffset 远端数据在目标文件中的起始偏移
	DataOffset int64 `json:"dataOffset"`
	// Quality 清晰度描述
	Quality string `json:"quality"`
	// Ext 文件扩展名
	Ext string `json:"ext"`
	// Title 视频标题
	Title string `json:"title"`
	// ResolverData 重新签发地址所需的参数
	ResolverData string `json:"resolverData"`
}

// ResolverSpec 是重新签发下载地址所需的参数
type ResolverSpec struct {
	// URL 视频页面地址
	URL string `json:"url"`
	// VideoFormatID 视频流 format_id
	VideoFormatID string `json:"videoFormatId,omitempty"`
	// AudioFormatID 音频流 format_id
	AudioFormatID string `json:"audioFormatId,omitempty"`
	// VideoStart 视频流在远端文件中的起始偏移（渐进式为 mdat 盒起点，分片式为第一个 moof 的偏移）
	VideoStart int64 `json:"videoStart,omitempty"`
	// VideoSize 视频流需要下载的数据长度
	VideoSize int64 `json:"videoSize,omitempty"`
	// AudioStart 音频流在远端文件中的起始偏移
	AudioStart int64 `json:"audioStart,omitempty"`
	// AudioSize 音频流需要下载的数据长度
	AudioSize int64 `json:"audioSize,omitempty"`
	// FileStart 第一段远端数据写入目标文件的位置
	FileStart int64 `json:"fileStart,omitempty"`
	// Single 是否为单文件下载（纯音频）
	Single bool `json:"single,omitempty"`
	// FragmentFix 分片 MP4 下载完成后需要的本地修正
	FragmentFix *mp4frag.Fix `json:"fragmentFix,omitempty"`
	// FFmpeg 是否走 ffmpeg 合成路径
	//
	// VP9/AV1（WebM）与 Opus 音频没法用本地 remux 拼出 MP4，
	// 只能把视频流整流下载后交给 ffmpeg 封装。
	FFmpeg bool `json:"ffmpeg,omitempty"`
	// AudioCodec 音频编码（合成时决定是否需要转码）
	AudioCodec string `json:"audioCodec,omitempty"`
	// AudioExt 音频流的封装格式
	AudioExt string `json:"audioExt,omitempty"`
	// VideoExt 视频流的封装格式
	VideoExt string `json:"videoExt,omitempty"`
}

// resolveURLs 让 yt-dlp 给出指定格式的直链
//
// 直链带时效签名，过期后要重新签发；格式与布局不会变，
// 所以重新签发时只需要换掉 URL，分片偏移保持原样。
func resolveURLs(ctx context.Context, d *Deps, pageURL string, formatIDs []string, extra []string) (map[string]string, error) {
	if len(formatIDs) == 0 {
		return nil, fmt.Errorf("未指定格式")
	}
	// 先一次取齐所有格式。
	// 实测当前 yt-dlp 的逗号分隔选择器（-f "137,140"）会把两个格式都列出来，
	// 这里再核对一遍取到的格式号是否齐全，防止旧版本语义不同导致漏掉。
	result, err := resolveURLsOnce(ctx, d, pageURL, strings.Join(formatIDs, ","), extra)
	if err == nil && hasAllFormats(result, formatIDs) {
		return result, nil
	}
	// 一次取不齐就逐个取，代价只是多跑一次子进程。
	out := map[string]string{}
	for _, id := range formatIDs {
		one, err := resolveURLsOnce(ctx, d, pageURL, id, extra)
		if err != nil {
			return nil, err
		}
		for k, v := range one {
			out[k] = v
		}
	}
	return out, nil
}

// resolveURLsOnce 按给定的格式选择器取一次直链
func resolveURLsOnce(ctx context.Context, d *Deps, pageURL, selector string, extra []string) (map[string]string, error) {
	// --simulate 保证只取地址不下载
	out, err := runYTDlp(ctx, d, extra,
		"--no-playlist",
		"--simulate",
		"--print", "%(format_id)s\t%(url)s",
		"-f", selector,
		pageURL)
	if err != nil {
		return nil, err
	}
	result := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 {
			continue
		}
		result[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
	}
	if len(result) == 0 {
		return nil, fmt.Errorf("未能取到下载地址")
	}
	return result, nil
}

// hasAllFormats 检查结果里是否包含了全部需要的格式
func hasAllFormats(result map[string]string, formatIDs []string) bool {
	for _, id := range formatIDs {
		if result[id] == "" {
			return false
		}
	}
	return true
}

// BuildPlan 生成下载计划。
//
// 视频 + 音频两条流会在本地合并成一个新的 moov，
// 远端只需要下载两条流的样本数据部分，因此全程不需要 ffmpeg。
//
// YouTube 的 CDN 有两种返回方式，两种都支持：
//
//   - 渐进式 MP4：ftyp | moov | mdat，下载 mdat 的内容；
//   - 分片 MP4（fMP4）：ftyp | moov(含 mvex) | moof+mdat…，
//     下载第一个 moof 之后的内容。
//
// info 提供视频标题与时长（时长用于分片 MP4 合并时补齐轨道时长）。
// urls 是解析阶段顺带保存的格式直链；缺失时才回退到 resolveURLs。
func BuildPlan(ctx context.Context, d *Deps, client *http.Client, pageURL string, info *Info, urls map[string]string, q Quality, ua string, extra []string) (*Plan, error) {
	title := ""
	if info != nil {
		title = info.Title
	}
	if client == nil {
		client = http.DefaultClient
	}

	// 纯音频：单文件下载，不需要合并
	if q.VideoID == "" {
		rawURL := urls[q.AudioID]
		if rawURL == "" {
			resolved, err := resolveURLs(ctx, d, pageURL, []string{q.AudioID}, extra)
			if err != nil {
				return nil, err
			}
			rawURL = resolved[q.AudioID]
		}
		if rawURL == "" {
			return nil, fmt.Errorf("取不到音频流地址")
		}
		size, err := remoteSize(ctx, client, rawURL, ua)
		if err != nil {
			return nil, err
		}
		audioExt := q.Ext
		if audioExt == "" {
			audioExt = "m4a"
		}
		audioLabel := "M4A"
		if audioExt == "webm" {
			audioLabel = "OPUS"
		}
		spec := ResolverSpec{URL: pageURL, AudioFormatID: q.AudioID, Single: true}
		data, _ := json.Marshal(spec)
		return &Plan{
			FileName:     buildFileName(title, audioLabel, audioExt),
			Title:        title,
			TotalSize:    size,
			Parts:        []models.FilePart{{URL: rawURL, RemoteStart: 0, RemoteEnd: size - 1, FileStart: 0, Size: size}},
			DataOffset:   0,
			Quality:      QualityAudio,
			Ext:          audioExt,
			ResolverData: string(data),
		}, nil
	}

	// VP9/AV1（WebM）与 Opus 音频：整流下载后交给 ffmpeg 无损封装
	if q.NeedsFFmpeg {
		return buildFFmpegPlan(ctx, d, client, pageURL, q, title, urls, extra, ua)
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
	audioURL := urls[q.AudioID]
	if videoURL == "" {
		return nil, fmt.Errorf("取不到视频流地址")
	}
	if audioURL == "" {
		return nil, fmt.Errorf("取不到音频流地址")
	}

	// 两条流的布局探测互不依赖，并行发起，避免串行等待两份 Range 请求。
	type probeResult struct {
		video bool
		l     *layout
		err   error
	}
	ch := make(chan probeResult, 2)
	go func() {
		l, err := probeLayout(ctx, client, videoURL, ua)
		ch <- probeResult{video: true, l: l, err: err}
	}()
	go func() {
		l, err := probeLayout(ctx, client, audioURL, ua)
		ch <- probeResult{l: l, err: err}
	}()

	var videoLayout, audioLayout *layout
	for i := 0; i < 2; i++ {
		r := <-ch
		if r.err != nil {
			if r.video {
				return nil, fmt.Errorf("探测视频流失败：%w", r.err)
			}
			return nil, fmt.Errorf("探测音频流失败：%w", r.err)
		}
		if r.video {
			videoLayout = r.l
		} else {
			audioLayout = r.l
		}
	}
	if videoLayout.fragmented != audioLayout.fragmented {
		return nil, fmt.Errorf("视频流是%s，音频流是%s，封装格式不一致，无法合并",
			containerName(videoLayout.fragmented), containerName(audioLayout.fragmented))
	}

	// 分片 MP4：两条流的样本数据由各自的分片描述，
	// 合并方式是把分片首尾相接，并在本地生成一个同时描述两条轨道的 moov。
	if videoLayout.fragmented {
		duration := 0.0
		if info != nil {
			duration = float64(info.Duration)
		}
		return buildFragPlan(pageURL, q, title, duration, videoLayout, audioLayout, videoURL, audioURL)
	}

	merged, err := remux.MergeAuto(videoLayout.progressive(), audioLayout.progressive())
	if err != nil {
		return nil, fmt.Errorf("本地合并失败：%w", err)
	}
	prefix := merged.Prefix()

	parts := []models.FilePart{
		{
			URL:         videoURL,
			RemoteStart: videoLayout.mdatOffset,
			RemoteEnd:   videoLayout.mdatOffset + videoLayout.mdatSize - 1,
			FileStart:   int64(len(prefix)),
			Size:        videoLayout.mdatSize,
		},
		{
			URL:         audioURL,
			RemoteStart: audioLayout.mdatOffset,
			RemoteEnd:   audioLayout.mdatOffset + audioLayout.mdatSize - 1,
			FileStart:   int64(len(prefix)) + videoLayout.mdatSize,
			Size:        audioLayout.mdatSize,
		},
	}
	spec := ResolverSpec{
		URL:           pageURL,
		VideoFormatID: q.VideoID,
		AudioFormatID: q.AudioID,
		VideoStart:    videoLayout.mdatOffset,
		VideoSize:     videoLayout.mdatSize,
		AudioStart:    audioLayout.mdatOffset,
		AudioSize:     audioLayout.mdatSize,
		FileStart:     int64(len(prefix)),
	}
	data, _ := json.Marshal(spec)

	return &Plan{
		FileName:     buildFileName(title, q.Label, "mp4"),
		Title:        title,
		TotalSize:    int64(len(prefix)) + videoLayout.mdatSize + audioLayout.mdatSize,
		Prefix:       prefix,
		Parts:        parts,
		DataOffset:   int64(len(prefix)),
		Quality:      q.Label,
		Ext:          "mp4",
		ResolverData: string(data),
	}, nil
}

// buildFragPlan 生成分片 MP4 的下载计划。
//
// 远端只需要下载两条流的分片数据（第一个 moof 之后的部分），
// 本地生成的文件头是「ftyp + 合并后的 moov」。
//
// 分片里的轨道号与分片序号来自远端，合并后必须与新的 moov 对齐，
// 因此下载完成后还要在本地修正一次（见 mp4frag.ApplyFix）。
func buildFragPlan(pageURL string, q Quality, title string, durationSec float64, video, audio *layout, videoURL, audioURL string) (*Plan, error) {
	merged, err := mp4frag.Merge(video.fragmentedLayout(), audio.fragmentedLayout(), durationSec)
	if err != nil {
		return nil, fmt.Errorf("本地合并失败：%w", err)
	}
	prefix := merged.Prefix()

	videoSize := video.total - video.fragStart
	audioSize := audio.total - audio.fragStart
	if videoSize <= 0 || audioSize <= 0 {
		return nil, fmt.Errorf("分片数据异常")
	}

	parts := []models.FilePart{
		{
			URL:         videoURL,
			RemoteStart: video.fragStart,
			RemoteEnd:   video.total - 1,
			FileStart:   int64(len(prefix)),
			Size:        videoSize,
		},
		{
			URL:         audioURL,
			RemoteStart: audio.fragStart,
			RemoteEnd:   audio.total - 1,
			FileStart:   int64(len(prefix)) + videoSize,
			Size:        audioSize,
		},
	}
	spec := ResolverSpec{
		URL:           pageURL,
		VideoFormatID: q.VideoID,
		AudioFormatID: q.AudioID,
		VideoStart:    video.fragStart,
		VideoSize:     videoSize,
		AudioStart:    audio.fragStart,
		AudioSize:     audioSize,
		FileStart:     int64(len(prefix)),
		FragmentFix: &mp4frag.Fix{
			VideoPartIndex: 0,
			AudioPartIndex: 1,
			VideoTrackID:   merged.VideoTrackID,
			AudioTrackID:   merged.AudioTrackID,
		},
	}
	data, _ := json.Marshal(spec)

	return &Plan{
		FileName:     buildFileName(title, q.Label, "mp4"),
		Title:        title,
		TotalSize:    int64(len(prefix)) + videoSize + audioSize,
		Prefix:       prefix,
		Parts:        parts,
		DataOffset:   int64(len(prefix)),
		Quality:      q.Label,
		Ext:          "mp4",
		ResolverData: string(data),
	}, nil
}

// ResolveParts 重新签发下载地址（直链过期时由下载引擎调用）。
//
// 只换 URL，分片布局保持不变，否则续传会写错位置。
func ResolveParts(ctx context.Context, d *Deps, client *http.Client, data string, ua string, extra []string) ([]models.FilePart, error) {
	var spec ResolverSpec
	if err := json.Unmarshal([]byte(data), &spec); err != nil {
		return nil, err
	}
	if spec.Single {
		urls, err := resolveURLs(ctx, d, spec.URL, []string{spec.AudioFormatID}, extra)
		if err != nil {
			return nil, err
		}
		rawURL, ok := urls[spec.AudioFormatID]
		if !ok {
			return nil, fmt.Errorf("取不到音频流地址")
		}
		size, err := remoteSize(ctx, client, rawURL, ua)
		if err != nil {
			return nil, err
		}
		return []models.FilePart{{URL: rawURL, RemoteStart: 0, RemoteEnd: size - 1, FileStart: 0, Size: size}}, nil
	}

	// ffmpeg 路径：只下载视频流，音频流在合成阶段单独取回
	if spec.FFmpeg {
		urls, err := resolveURLs(ctx, d, spec.URL, []string{spec.VideoFormatID}, extra)
		if err != nil {
			return nil, err
		}
		videoURL, ok := urls[spec.VideoFormatID]
		if !ok || videoURL == "" {
			return nil, fmt.Errorf("取不到视频流地址")
		}
		return []models.FilePart{{
			URL:         videoURL,
			RemoteStart: spec.VideoStart,
			RemoteEnd:   spec.VideoStart + spec.VideoSize - 1,
			FileStart:   spec.FileStart,
			Size:        spec.VideoSize,
		}}, nil
	}

	urls, err := resolveURLs(ctx, d, spec.URL, []string{spec.VideoFormatID, spec.AudioFormatID}, extra)
	if err != nil {
		return nil, err
	}
	videoURL, ok := urls[spec.VideoFormatID]
	if !ok {
		return nil, fmt.Errorf("取不到视频流地址")
	}
	audioURL, ok := urls[spec.AudioFormatID]
	if !ok {
		return nil, fmt.Errorf("取不到音频流地址")
	}
	return []models.FilePart{
		{
			URL:         videoURL,
			RemoteStart: spec.VideoStart,
			RemoteEnd:   spec.VideoStart + spec.VideoSize - 1,
			FileStart:   spec.FileStart,
			Size:        spec.VideoSize,
		},
		{
			URL:         audioURL,
			RemoteStart: spec.AudioStart,
			RemoteEnd:   spec.AudioStart + spec.AudioSize - 1,
			FileStart:   spec.FileStart + spec.VideoSize,
			Size:        spec.AudioSize,
		},
	}, nil
}

// remoteSize 取远端文件总大小
func remoteSize(ctx context.Context, client *http.Client, url, ua string) (int64, error) {
	_, total, err := httpGetRange(ctx, client, url, ua, 0, 0)
	if err != nil {
		return 0, err
	}
	if total <= 0 {
		return 0, fmt.Errorf("无法获取文件大小")
	}
	return total, nil
}

// sanitize 清洗文件名里的非法字符
func sanitize(name string) string {
	replacer := strings.NewReplacer(
		"\\", "_", "/", "_", ":", "_", "*", "_", "?", "_",
		"\"", "_", "<", "_", ">", "_", "|", "_", "\r", " ", "\n", " ")
	name = replacer.Replace(name)
	name = strings.TrimSpace(name)
	// 按字符截断，不能按字节切，否则会把多字节字符切成乱码
	if r := []rune(name); len(r) > 120 {
		name = string(r[:120])
	}
	return name
}
