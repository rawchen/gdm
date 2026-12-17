// 临时校验：真实跑一遍内核安装器（yt-dlp + QuickJS），装到临时目录
package main

import (
	"fmt"
	"net/http"
	"os"
	"time"

	"GDM/youtube"
)

func main() {
	dir, err := os.MkdirTemp("", "gdm-kernel-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)

	client := &http.Client{Timeout: 10 * time.Minute}
	err = youtube.InstallKernelWithTimeout(dir, client, func(p youtube.InstallProgress) {
		fmt.Printf("[%s] %-6s %s\n", p.Component, p.Stage, p.Message)
	})
	if err != nil {
		fmt.Println("安装失败:", err)
		os.Exit(1)
	}
	fmt.Println("安装完成，目录内容：")
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		info, _ := e.Info()
		fmt.Printf("  %-20s %10d\n", e.Name(), info.Size())
	}

	// 用装好的内核跑一次真实解析，确认 --js-runtimes 生效
	deps := youtube.Detect(dir)
	fmt.Printf("yt-dlp 就绪=%v 版本=%s\n", deps.YtDlpReady, deps.YtDlpVersion)
	fmt.Printf("运行时: kind=%s version=%s ready=%v bundled=%v path=%s\n",
		deps.RuntimeKind, deps.RuntimeVersion, deps.RuntimeReady, deps.RuntimeBundled, deps.RuntimePath)
	fmt.Printf("ffmpeg: ready=%v version=%s path=%s\n",
		deps.FfmpegReady, deps.FfmpegVersion, deps.FfmpegPath)
}
