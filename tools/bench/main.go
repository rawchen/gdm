// 简易测速工具：用于对比不同线程数下的真实下载速度
//
//	go run ./tools/bench -url "https://example.com/file.zip" -threads 16 -seconds 15
//	go run ./tools/bench -url "..." -threads 8 -discard   # 只下载不落盘，区分网络/磁盘瓶颈
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"GDM/config"
	"GDM/downloader"
	"GDM/models"
)

func main() {
	url := flag.String("url", "", "下载地址")
	threads := flag.Int("threads", 8, "线程数")
	seconds := flag.Int("seconds", 15, "测试时长（秒）")
	dir := flag.String("dir", "", "保存目录，默认使用系统临时目录")
	keep := flag.Bool("keep", false, "测试结束后保留文件")
	discard := flag.Bool("discard", false, "只下载不落盘（区分网络瓶颈与磁盘瓶颈）")
	name := flag.String("name", "", "覆盖保存文件名（用于对比不同扩展名的写入性能）")
	flag.Parse()

	if *url == "" {
		fmt.Println("必须指定 -url")
		os.Exit(1)
	}
	if *dir == "" {
		*dir = filepath.Join(os.TempDir(), "gdm-bench")
	}
	if err := os.MkdirAll(*dir, 0o755); err != nil {
		fmt.Println("创建目录失败:", err)
		os.Exit(1)
	}

	cfg := config.Default()
	cfg.Connection.DefaultThreads = *threads

	fmt.Printf("探测文件信息: %s\n", *url)
	info, err := downloader.Probe(*url, downloader.RequestOptions{UserAgent: cfg.Download.UserAgent}, cfg)
	if err != nil {
		fmt.Println("探测失败:", err)
		os.Exit(1)
	}
	fmt.Printf("文件名: %s  大小: %s  支持续传: %v  落盘: %v\n\n",
		info.FileName, humanSize(info.TotalSize), info.Resumable, !*discard)

	if *name != "" {
		info.FileName = *name
	}

	model := &models.Task{
		ID:          "bench",
		URL:         info.URL,
		FileName:    info.FileName,
		SavePath:    *dir,
		TotalSize:   info.TotalSize,
		Status:      models.StatusWaiting,
		Resumable:   info.Resumable,
		CreatedAt:   time.Now(),
		ContentType: info.ContentType,
	}

	task, err := downloader.NewTask(model, cfg, downloader.Options{
		Threads:        *threads,
		Discard:        *discard,
		RequestOptions: downloader.RequestOptions{UserAgent: cfg.Download.UserAgent},
	}, downloader.NewLimiter(0))
	if err != nil {
		fmt.Println("创建任务失败:", err)
		os.Exit(1)
	}
	if err := task.Start(); err != nil {
		fmt.Println("启动失败:", err)
		os.Exit(1)
	}

	deadline := time.Now().Add(time.Duration(*seconds) * time.Second)
	var lastDownloaded int64
	for time.Now().Before(deadline) {
		time.Sleep(500 * time.Millisecond)
		snap := task.Snapshot()
		fmt.Printf("\r已下载 %s / %s  速度 %s/s   ", humanSize(snap.Downloaded), humanSize(snap.TotalSize), humanSize(snap.Speed))
		lastDownloaded = snap.Downloaded
	}

	task.Cancel()
	elapsed := time.Duration(*seconds) * time.Second
	avg := float64(lastDownloaded) / elapsed.Seconds()
	fmt.Printf("\n\n平均速度: %s/s (%.2f MB/s), 线程数 %d\n", humanSize(int64(avg)), avg/(1024*1024), *threads)

	fmt.Println("\n线程明细:")
	for _, th := range task.Snapshot().Threads {
		fmt.Printf("  #%d %-12s %-24s %s\n", th.Index, humanSize(th.Downloaded), th.Status, th.Message)
	}

	if !*keep {
		_ = os.Remove(filepath.Join(*dir, info.FileName))
	}
}

func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}
