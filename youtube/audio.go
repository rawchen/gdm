package youtube

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// audioChunkSize 音频流分段下载的目标大小（1MB）。
	//
	// 音频流通常只有几 MB，切得太细会让「建连 + TLS 握手」的开销占比过高；
	// 1MB 是个平衡点：3.9MB 的音频切成 4 段并行取，几秒就能下完。
	audioChunkSize = 1 << 20

	// audioMaxWorkers 音频流下载的并发连接数。
	//
	// 不宜过多：每一段都要重新建连（还要过一遍代理），
	// 段数太多反而互相抢带宽。
	audioMaxWorkers = 4

	// audioProgressInterval 音频流下载进度的汇报间隔
	audioProgressInterval = 200 * time.Millisecond
)

// errRangeUnsupported 表示服务端忽略了 Range 请求（返回 200 而不是 206）。
//
// 这类服务端只能整文件取回，退回单流下载即可。
var errRangeUnsupported = errors.New("服务端不支持分段下载")

// audioRange 是音频流里的一个字节区间（含首尾）
type audioRange struct {
	start int64
	end   int64
}

// size 返回区间的字节数
func (r audioRange) size() int64 {
	return r.end - r.start + 1
}

// downloadAudioStream 下载音频流到 dst。
//
// 为什么不能一次整文件取回：YouTube 的 CDN 对「不带 Range 的请求」会限速。
// 实测同一条直链（同一时刻、同一个代理出口）：
//
//	整文件 GET（无 Range）：2.5MB 用了 205 秒，约 12KB/s
//	分段 GET（带 Range）  ：2.5MB 用了 2.3 秒，约 1.1MB/s
//
// 差了近 90 倍。视频流走的是下载引擎的分块 Range 请求，所以很快；
// 音频流原先是后处理阶段用一次整文件 GET 取回的，正好落在限速路径上，
// 3.9MB 的音频要等上几分钟，界面看着像卡死。
//
// 这里把音频流切成若干段，用多条连接并行取回，行为与视频流保持一致。
//
// size 是计划阶段记下的音频流大小；为 0 或与实际不符时以服务端返回的大小为准。
// progress 用于汇报进度（已下载字节数 / 总字节数）。
func downloadAudioStream(ctx context.Context, client *http.Client, url, dst, ua string, size int64, progress func(done, total int64)) error {
	if client == nil {
		client = http.DefaultClient
	}

	// 以服务端给出的实际大小为准：计划里记的大小可能已经过时。
	total := size
	if probed, err := probeRemoteSize(ctx, client, url, ua); err == nil && probed > 0 {
		total = probed
	}
	if total <= 0 {
		// 拿不到大小就只能整文件取回
		return downloadToFile(ctx, client, url, dst, ua)
	}

	ranges := splitAudioRanges(total)

	// 先把文件建好并预分配大小，各连接随后按偏移写入。
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	if err := f.Truncate(total); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}

	var downloaded int64
	stop := make(chan struct{})
	if progress != nil {
		go func() {
			ticker := time.NewTicker(audioProgressInterval)
			defer ticker.Stop()
			for {
				select {
				case <-stop:
					return
				case <-ticker.C:
					progress(atomic.LoadInt64(&downloaded), total)
				}
			}
		}()
	}

	err = runAudioWorkers(ctx, client, url, dst, ua, ranges, &downloaded)
	close(stop)

	if errors.Is(err, errRangeUnsupported) {
		// 服务端只认整文件请求：删掉半成品改用单流下载。
		_ = os.Remove(dst)
		return downloadToFile(ctx, client, url, dst, ua)
	}
	if err != nil {
		return err
	}
	if got := atomic.LoadInt64(&downloaded); got != total {
		return fmt.Errorf("音频流不完整：期望 %d 字节，实际 %d 字节", total, got)
	}
	if progress != nil {
		progress(total, total)
	}
	return nil
}

// splitAudioRanges 把音频流按 audioChunkSize 切成若干段
func splitAudioRanges(total int64) []audioRange {
	if total <= 0 {
		return nil
	}
	size := int64(audioChunkSize)
	if size > total {
		size = total
	}
	list := make([]audioRange, 0, (total+size-1)/size)
	for off := int64(0); off < total; off += size {
		end := off + size - 1
		if end > total-1 {
			end = total - 1
		}
		list = append(list, audioRange{start: off, end: end})
	}
	return list
}

// runAudioWorkers 并行下载各段，返回第一个错误
func runAudioWorkers(ctx context.Context, client *http.Client, url, dst, ua string, ranges []audioRange, downloaded *int64) error {
	if len(ranges) == 0 {
		return nil
	}
	queue := make(chan audioRange, len(ranges))
	for _, r := range ranges {
		queue <- r
	}
	close(queue)

	workers := audioMaxWorkers
	if workers > len(ranges) {
		workers = len(ranges)
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	var firstErr error
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for r := range queue {
				if ctx.Err() != nil {
					return
				}
				if err := fetchAudioRange(ctx, client, url, dst, ua, r, downloaded); err != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					mu.Unlock()
					// 一段失败就整体放弃：继续下会留下缺口
					return
				}
			}
		}()
	}
	wg.Wait()
	return firstErr
}

// fetchAudioRange 下载音频流的一个区间并写入文件的对应偏移
func fetchAudioRange(ctx context.Context, client *http.Client, url, dst, ua string, r audioRange, downloaded *int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	if ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	req.Header.Set("Referer", Referer)
	// Range 是关键：没有它就会命中 CDN 的限速路径
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", r.start, r.end))

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusOK {
		// 服务端忽略了 Range，返回的是整个文件：这一段没法用
		return errRangeUnsupported
	}
	if resp.StatusCode != http.StatusPartialContent {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	// 校验服务端确实返回了要的那一段：万一偏移对不上，
	// 拼出来的文件会是乱的（大小检查不一定能发现）。
	if cr := resp.Header.Get("Content-Range"); cr != "" {
		if start, ok := parseRangeStart(cr); ok && start != r.start {
			return fmt.Errorf("服务端返回的区间起点 %d 与请求的 %d 不一致", start, r.start)
		}
	}

	// 每条连接单独打开写句柄：Windows 上共享句柄的 WriteAt 会被句柄内部
	// 的写锁完全串行化，多条连接写同一个句柄等于单线程写盘。
	f, err := os.OpenFile(dst, os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()

	buf := make([]byte, 256*1024)
	var got int64
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.WriteAt(buf[:n], r.start+got); werr != nil {
				return werr
			}
			got += int64(n)
			atomic.AddInt64(downloaded, int64(n))
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			return rerr
		}
	}
	if got != r.size() {
		return fmt.Errorf("分段数据不完整：期望 %d 字节，实际 %d 字节", r.size(), got)
	}
	return nil
}

// parseRangeStart 解析 "Content-Range: bytes 100-199/1000" 里的起点
func parseRangeStart(cr string) (int64, bool) {
	v := strings.TrimSpace(cr)
	if i := strings.Index(v, " "); i >= 0 {
		v = v[i+1:]
	}
	i := strings.Index(v, "-")
	if i <= 0 {
		return 0, false
	}
	start, err := strconv.ParseInt(strings.TrimSpace(v[:i]), 10, 64)
	if err != nil {
		return 0, false
	}
	return start, true
}

// probeRemoteSize 用一个 1 字节的 Range 请求探出远端文件大小
func probeRemoteSize(ctx context.Context, client *http.Client, url, ua string) (int64, error) {
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	if ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	req.Header.Set("Referer", Referer)
	req.Header.Set("Range", "bytes=0-0")

	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	// 只读一个字节就收手，不能把整条流拉下来
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1))

	// 形如 "bytes 0-0/2554088"，取分母
	if cr := resp.Header.Get("Content-Range"); cr != "" {
		if i := strings.LastIndex(cr, "/"); i >= 0 {
			if v, err := strconv.ParseInt(strings.TrimSpace(cr[i+1:]), 10, 64); err == nil {
				return v, nil
			}
		}
	}
	if resp.ContentLength > 0 {
		return resp.ContentLength, nil
	}
	return 0, fmt.Errorf("无法获取文件大小")
}
