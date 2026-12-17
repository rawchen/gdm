package youtube

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"GDM/hiddenexec"
)

// ffmpeg 可执行文件名（不同平台扩展名不同）
func ffmpegName() string {
	if runtime.GOOS == "windows" {
		return "ffmpeg.exe"
	}
	return "ffmpeg"
}

// FfmpegPath 返回解析内核目录下的 ffmpeg 路径。
func FfmpegPath(toolsDir string) string {
	if strings.TrimSpace(toolsDir) == "" {
		return ""
	}
	return filepath.Join(toolsDir, ffmpegName())
}

// FindFfmpeg 查找可用的 ffmpeg。
//
// 先看内核目录（由「安装解析内核」装进去，和 yt-dlp 放在一起），
// 再看系统 PATH（用户自己装的）。
func FindFfmpeg(toolsDir string) (string, bool) {
	return FindFfmpegEx("", toolsDir)
}

// FindFfmpegEx 查找可用的 ffmpeg。
//
// custom 是用户自己指定的路径（设置里可以填），优先使用；
// 其次是内核目录，最后是系统 PATH。
func FindFfmpegEx(custom, toolsDir string) (string, bool) {
	if p := strings.TrimSpace(custom); p != "" {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p, true
		}
	}
	if p := FfmpegPath(toolsDir); p != "" {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p, true
		}
	}
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		return p, true
	}
	return "", false
}

// runFfmpeg 执行 ffmpeg，返回标准输出与标准错误。
func runFfmpeg(ctx context.Context, path string, args ...string) (string, string, error) {
	cmd := hiddenexec.CommandContext(ctx, path, args...)
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

// runFfmpegProgress 执行 ffmpeg，并把标准输出逐行回调。
//
// ffmpeg 的 -progress pipe:1 会输出 key=value 的进度行，
// 这里边跑边解析，界面才能显示封装进度，而不是一条静止的提示。
func runFfmpegProgress(ctx context.Context, path string, onLine func(string), args ...string) (string, error) {
	cmd := hiddenexec.CommandContext(ctx, path, args...)
	var stderr strings.Builder

	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		pw.Close()
		pr.Close()
		return "", err
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		sc := bufio.NewScanner(pr)
		for sc.Scan() {
			if onLine != nil {
				onLine(sc.Text())
			}
		}
	}()

	err := cmd.Wait()
	// Wait 返回时，os/exec 已经把子进程的输出拷贝完毕，
	// 此时关闭管道让读取协程收到 EOF，不会丢最后几行。
	pw.Close()
	<-done
	pr.Close()
	return stderr.String(), err
}

// FfmpegVersion 返回 ffmpeg 的版本号（如 7.1.1）。
func FfmpegVersion(ctx context.Context, path string) string {
	out, _, err := runFfmpeg(ctx, path, "-version")
	if err != nil {
		return ""
	}
	return ffmpegVersionOf(strings.TrimSpace(strings.SplitN(out, "\n", 2)[0]))
}

// ffmpegVersionOf 从 "ffmpeg version 7.1.1-..." 这样的首行里取出版本号。
func ffmpegVersionOf(line string) string {
	fields := strings.Fields(line)
	for i, f := range fields {
		if f == "version" && i+1 < len(fields) {
			return fields[i+1]
		}
	}
	return line
}

// MuxTo 用 ffmpeg 把视频流与音频流封装成目标文件。
//
// 目标封装由 outPath 的扩展名决定：
//
//   - .webm：WebM 视频 + Opus 音频，两条码流都原样复制（-c copy），
//     全程不重新编码 —— 这正是 YouTube 在 2K/4K 上的原生形态。
//   - .mp4：视频码流原样复制；音频若不是 AAC（YouTube 的高音质档是 Opus），
//     转成 AAC 192k —— MP4 容器里的 Opus 很多播放器不认，
//     只转音频不影响视频画质。
//
// audioPath 为空表示没有音频流（例如纯视频流），此时只封装视频。
//
// totalSize 是最终文件的预期大小（视频 + 音频），用来把 ffmpeg 的
// 输出字节数换算成百分比报给界面；为 0 时只报文案不报进度。
//
// 封装几百 MB 的文件要跑上一会儿，这里按文件大小给一个宽松的超时，
// 免得 ffmpeg 异常挂起时任务永远停在「正在封装」。
func MuxTo(ctx context.Context, ffmpegPath, videoPath, audioPath, outPath, audioCodec string, totalSize int64, report func(string)) error {
	if strings.TrimSpace(ffmpegPath) == "" {
		return errors.New("未找到 ffmpeg，请先安装解析内核")
	}
	videoInfo, err := os.Stat(videoPath)
	if err != nil {
		return fmt.Errorf("找不到视频流文件：%w", err)
	}

	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(outPath), "."))

	args := []string{"-hide_banner", "-nostdin", "-loglevel", "error", "-y", "-i", videoPath}
	hasAudio := strings.TrimSpace(audioPath) != ""
	if hasAudio {
		args = append(args, "-i", audioPath)
	}
	args = append(args, "-map", "0:v:0")
	if hasAudio {
		args = append(args, "-map", "1:a:0")
	}
	args = append(args, "-c:v", "copy")
	if hasAudio {
		switch {
		case ext == "webm" && isOpus(audioCodec):
			// WebM + Opus：同封装，两条码流都原样复制
			args = append(args, "-c:a", "copy")
		case ext == "webm":
			return errors.New("WebM 封装只接受 Opus 音频，请改用 MP4 输出")
		case isAAC(audioCodec):
			args = append(args, "-c:a", "copy")
		default:
			args = append(args, "-c:a", "aac", "-b:a", "192k")
		}
	}
	if ext == "mp4" {
		args = append(args, "-movflags", "+faststart")
	}
	// -progress pipe:1 让 ffmpeg 把进度写到标准输出，
	// 界面才能显示「正在封装… 42%」而不是一条静止的提示。
	args = append(args, "-progress", "pipe:1", "-nostats", outPath)

	label := "正在用 ffmpeg 合成 MP4…"
	if ext == "webm" {
		label = "正在用 ffmpeg 封装 WebM…"
	}

	// 超时按文件大小给：即使按 16MB/s 的保守拷贝速度估算也留足余量
	// （实测 342MB 的封装只要 0.3 秒），异常挂起时也不会永远占着任务。
	timeout := 10*time.Minute + time.Duration(videoInfo.Size()/(16*1024*1024))*time.Second
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var lastPct int
	onLine := func(line string) {
		if report == nil || totalSize <= 0 {
			return
		}
		if !strings.HasPrefix(line, "total_size=") {
			return
		}
		size := strings.TrimPrefix(line, "total_size=")
		n, err := strconv.ParseInt(strings.TrimSpace(size), 10, 64)
		if err != nil || n <= 0 {
			return
		}
		pct := int(n * 100 / totalSize)
		if pct > 99 {
			pct = 99
		}
		if pct <= lastPct {
			return
		}
		lastPct = pct
		report(fmt.Sprintf("%s %d%%", label, pct))
	}

	if report != nil {
		report(label)
	}
	stderr, err := runFfmpegProgress(ctx, ffmpegPath, onLine, args...)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("ffmpeg 封装超时（超过 %s）：%s", timeout.Round(time.Second), ffmpegErrMsg(stderr, err))
		}
		return fmt.Errorf("ffmpeg 合成失败：%s", ffmpegErrMsg(stderr, err))
	}
	if report != nil {
		report(label + " 完成")
	}
	return nil
}

// MuxToMP4 把视频流与音频流封装成一个 MP4 文件。
//
// 保留这个入口是为了兼容旧的调用点，实际封装逻辑在 MuxTo。
func MuxToMP4(ctx context.Context, ffmpegPath, videoPath, audioPath, outPath, audioCodec string, totalSize int64, report func(string)) error {
	return MuxTo(ctx, ffmpegPath, videoPath, audioPath, outPath, audioCodec, totalSize, report)
}

// ffmpegErrMsg 从 ffmpeg 的输出里挑出可读的错误信息。
func ffmpegErrMsg(stderr string, err error) string {
	var lines []string
	for _, l := range strings.Split(stderr, "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		lines = append(lines, l)
	}
	if len(lines) == 0 {
		if err == nil {
			return "未知错误"
		}
		return err.Error()
	}
	if len(lines) > 3 {
		lines = lines[len(lines)-3:]
	}
	return strings.Join(lines, "；")
}
