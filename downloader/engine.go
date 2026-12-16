package downloader

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"GDM/models"
)

const (
	// copyBufSize 单次读写的缓冲大小。
	//
	// 512KB 是权衡后的结果：过小会让 syscall 次数暴涨，
	// 过大则会让限速的响应变迟钝（一次读就要等 512KB 才让出 CPU）。
	copyBufSize = 512 * 1024

	// retryBaseDelay 重试的基础退避时间
	retryBaseDelay = 500 * time.Millisecond

	// retryMaxDelay 重试的最大退避时间
	retryMaxDelay = 8 * time.Second

	// uaEvidenceThreshold 触发全局 UA 降级所需的证据数量。
	//
	// 只有当「多条连接都被 UA 拒绝」且「回退到无 UA 后确实拿到了数据」时，
	// 才认为该站点确实不接受浏览器 UA。
	uaEvidenceThreshold = 3

	// urlRefreshInterval 重新解析下载地址的最小间隔。
	//
	// 签名过期通常会让所有线程同时失败，不节流会瞬间并发发起几十次探测。
	urlRefreshInterval = 5 * time.Second
)

// bufPool 复用读写缓冲区，避免每个分块反复申请 512KB 内存
var bufPool = sync.Pool{
	New: func() interface{} {
		b := make([]byte, copyBufSize)
		return &b
	},
}

// statusError 表示服务端返回了非预期的 HTTP 状态码
type statusError struct {
	code int
	url  string
}

func (e *statusError) Error() string {
	return fmt.Sprintf("HTTP %d (%s)", e.code, e.url)
}

// uaRelated 判断该状态码是否可能由 User-Agent 策略导致
func (e *statusError) uaRelated() bool {
	return shouldRetryWithoutUA(e.code)
}

// refreshURLIfExpired 判断错误是否可能由「下载地址签名过期」引起，
// 并在可以时重新获取真实地址。
//
// 401/403 既可能来自 UA 策略，也可能来自时效签名过期：
// downloadChunk 已经先试过所有 UA 变体，仍然失败才走到这里。
func (t *Task) refreshURLIfExpired(err error) bool {
	var se *statusError
	if !errors.As(err, &se) {
		return false
	}
	if se.code != http.StatusUnauthorized && se.code != http.StatusForbidden {
		return false
	}
	if t.hasParts() {
		// 多段下载：远端地址带时效签名，过期后重新签发
		return t.refreshParts()
	}
	return t.refreshURL()
}

// worker 工作协程：从队列领取分块并下载，直到队列排空或任务被取消。
//
// 每个工作协程独占一条连接与一个写句柄：
//   - 独占连接：分块之间互不干扰，一条连接卡死不会拖累其它连接；
//   - 独占句柄：Windows 上共享句柄的 WriteAt 会在句柄内部加写锁，
//     多线程写同一个句柄会被完全串行化，等于单线程写盘。
func (t *Task) worker(ctx context.Context, q *chunkQueue, s *segment) {
	f := t.openWorkerFile(s)
	if f != nil {
		defer t.closeWorkerFile(s)
	}

	for {
		c, ok := q.pop(ctx)
		if !ok {
			return
		}
		t.runChunk(ctx, q, s, c, f)
	}
}

// openWorkerFile 为工作协程打开独占的写句柄（测速模式不落盘，返回 nil）
func (t *Task) openWorkerFile(s *segment) *os.File {
	if t.discard {
		return nil
	}
	t.mu.RLock()
	path := filepath.Join(t.model.SavePath, t.model.FileName)
	t.mu.RUnlock()

	f, err := os.OpenFile(path, os.O_WRONLY, 0o644)
	if err != nil {
		return nil
	}
	s.mu.Lock()
	s.file = f
	s.mu.Unlock()
	return f
}

// runChunk 下载一个分块，失败时按指数退避重试。
//
// 重试在当前连接上进行（而不是把块放回队列），
// 这样可以避免「同一个坏块在队列里反复被不同连接领取」而拖慢整体进度；
// 同时失败块不会阻塞队列中其它块的下载。
func (t *Task) runChunk(ctx context.Context, q *chunkQueue, s *segment, c chunk, f *os.File) {
	maxAttempts := t.cfg.Connection.RetryTimes + 1
	if maxAttempts < 1 {
		maxAttempts = 1
	}

	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if ctx.Err() != nil {
			return
		}
		s.setRange(c.start, c.end)
		s.setStatus(models.ThreadReceiving, fmt.Sprintf("分块 %d/%d", c.index+1, t.chunkCount))

		err := t.downloadChunk(ctx, s, c, f)
		if err == nil {
			t.chunks.setDone(c.index)
			s.setStatus(models.ThreadDone, fmt.Sprintf("分块 %d/%d 完成", c.index+1, t.chunkCount))
			t.chunkFinished(q)
			return
		}
		lastErr = err
		if ctx.Err() != nil {
			return
		}
		// 下载地址带时效签名时（如 OSS 的 x-oss-expires），
		// 超过有效期后会返回 403：回到原始地址重新签发一次再重试。
		if t.refreshURLIfExpired(err) {
			// 重置重试预算：拿到新地址后重新给满次数
			attempt = 0
			s.setStatus(models.ThreadDisconnected, "下载地址已过期，正在重新获取")
			continue
		}
		if attempt >= maxAttempts {
			break
		}
		delay := retryDelay(attempt)
		s.setStatus(models.ThreadDisconnected, fmt.Sprintf("分块 %d 失败，%.1fs 后重试", c.index+1, delay.Seconds()))
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}

	t.markChunkFailed(s, c, lastErr)
	t.chunkFinished(q)
}

// chunkFinished 标记一个分块已结束（成功或失败）。
// 全部结束后关闭队列，让其余工作协程退出。
func (t *Task) chunkFinished(q *chunkQueue) {
	if atomic.AddInt64(&t.outstanding, -1) <= 0 {
		q.close()
	}
}

// downloadChunk 下载一个分块，并在必要时做「连接级」的 UA 回退。
//
// 不同 CDN 对 User-Agent 的策略完全相反：有的对浏览器 UA 限速，
// 有的对浏览器 UA 直接返回 404/403。因此这里不使用「全局永久降级」，
// 而是只让当前这条连接换一个 UA 变体重试，其它连接不受影响，
// 避免整个任务因为个别节点的策略而被降速。
func (t *Task) downloadChunk(ctx context.Context, s *segment, c chunk, f *os.File) error {
	variants := t.currentOptions().variants()
	var lastErr error
	for i, v := range variants {
		err := t.fetchChunk(ctx, s, c, f, v)
		if err == nil {
			if i > 0 {
				// 无 UA 变体拿到了数据：这是一次「UA 被拒 + 回退成功」的证据
				atomic.AddInt64(&t.uaFailOK, 1)
				t.maybeDegradeUA()
			}
			return nil
		}
		lastErr = err

		var se *statusError
		if errors.As(err, &se) && se.uaRelated() && i < len(variants)-1 {
			if i == 0 {
				atomic.AddInt64(&t.uaFail, 1)
			}
			// 换用下一个 UA 变体，仅影响当前连接
			continue
		}
		break
	}
	return lastErr
}

// maybeDegradeUA 在证据充分时才把 UA 全局降级。
//
// 只有当多条连接都被带 UA 的请求拒绝、且回退到无 UA 后确实拿到了数据时，
// 才认为该站点确实不接受浏览器 UA；否则保持原样，避免误判导致整任务被限速。
func (t *Task) maybeDegradeUA() {
	if atomic.LoadInt64(&t.uaFail) < uaEvidenceThreshold ||
		atomic.LoadInt64(&t.uaFailOK) < uaEvidenceThreshold {
		return
	}
	if t.currentOptions().UserAgent == "" {
		return
	}
	empty := ""
	t.activeUA.Store(&empty)
}

// resolveChunk 返回分块对应的远端地址与远端区间。
//
// 单 URL 模式下远端区间与文件内偏移一致；
// 多段下载时二者不同：分块在文件内的位置是 c.start，
// 而远端区间需要按所属片段的起点换算。
func (t *Task) resolveChunk(c chunk) (string, int64, int64) {
	t.mu.RLock()
	parts := t.parts
	t.mu.RUnlock()

	if len(parts) == 0 || c.part < 0 || c.part >= len(parts) {
		return t.downloadURL(), c.start, c.end
	}
	p := parts[c.part]
	start := p.RemoteStart + (c.start - p.FileStart)
	if c.end < c.start {
		return p.URL, start, -1
	}
	return p.URL, start, start + (c.end - c.start)
}

// fetchChunk 发起一次 Range 请求并把数据写入文件。
func (t *Task) fetchChunk(ctx context.Context, s *segment, c chunk, f *os.File, opts RequestOptions) error {
	// 用真实地址下载（存在二次跳转时）。
	// 直连真实地址可稳定拿到 206：分享链接跳转到的 OSS 走「回调跳转」模式，
	// 不保证透传 Range 头，分块请求会随机地返回 200 而导致下载失败。
	url, rStart, rEnd := t.resolveChunk(c)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	opts.Apply(req)
	if rEnd >= rStart {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", rStart, rEnd))
	}

	resp, err := t.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusPartialContent:
		// 正常的分段响应，校验区间起点
		if err := checkContentRange(resp.Header.Get("Content-Range"), rStart); err != nil {
			return err
		}
	case http.StatusOK:
		// 服务端忽略了 Range：只有请求起点为 0 时才能使用这份数据
		if rStart > 0 {
			return &statusError{code: resp.StatusCode, url: url}
		}
	default:
		return &statusError{code: resp.StatusCode, url: url}
	}

	length := c.size()
	if c.end < c.start {
		// 文件大小未知：读取到流结束
		length = -1
	}
	written, err := t.consume(ctx, s, resp.Body, c.start, length, f)
	if err != nil {
		return err
	}
	if length >= 0 && written < length {
		return fmt.Errorf("分块 %d 数据不完整: 期望 %d 字节，实际 %d 字节", c.index+1, length, written)
	}
	return nil
}

// consume 读取响应体并写入文件，同时完成限速与字节统计。
//
// limit < 0 表示读取到流结束（文件大小未知的情况）。
func (t *Task) consume(ctx context.Context, s *segment, body io.Reader, start int64, limit int64, f *os.File) (written int64, err error) {
	bufp := bufPool.Get().(*[]byte)
	defer bufPool.Put(bufp)
	buf := *bufp

	defer func() {
		if err == nil || written <= 0 {
			return
		}
		if ctx.Err() != nil {
			// 任务被暂停/取消：数据确实是收到过的，
			// 不回滚（下次启动时 recvBytes 会重新归零并按已完成块重新计算）。
			return
		}
		// 本次尝试失败：这部分数据会被重试重新下载，
		// 必须从统计中回滚，否则进度会虚高（甚至超过文件总大小）。
		atomic.AddInt64(&t.recvBytes, -written)
		s.add(-written)
	}()

	for {
		if limit >= 0 {
			remaining := limit - written
			if remaining <= 0 {
				return written, nil
			}
		}
		n, rerr := body.Read(buf)
		if n > 0 {
			if limit >= 0 && int64(n) > limit-written {
				n = int(limit - written)
			}
			if e := t.waitLimit(ctx, int64(n)); e != nil {
				return written, e
			}
			if f != nil {
				if _, werr := f.WriteAt(buf[:n], start+written); werr != nil {
					return written, werr
				}
			}
			written += int64(n)
			atomic.AddInt64(&t.recvBytes, int64(n))
			s.add(int64(n))
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				return written, nil
			}
			return written, rerr
		}
	}
}

// waitLimit 应用单任务限速与全局限速
func (t *Task) waitLimit(ctx context.Context, n int64) error {
	if err := t.limit.Wait(ctx, n); err != nil {
		return err
	}
	if t.global != nil {
		if err := t.global.Wait(ctx, n); err != nil {
			return err
		}
	}
	return nil
}

// retryDelay 指数退避（带上限）
func retryDelay(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	d := retryBaseDelay << uint(attempt-1)
	if d > retryMaxDelay {
		d = retryMaxDelay
	}
	return d
}

// checkContentRange 校验分段响应的起始偏移与请求是否一致。
//
// 部分 CDN 会「无视请求区间，直接从 0 开始返回」，
// 若不校验就会把错误的数据写到错误的偏移上，导致文件损坏。
func checkContentRange(header string, wantStart int64) error {
	if header == "" || !strings.HasPrefix(header, "bytes ") {
		return nil
	}
	rest := strings.TrimSpace(strings.TrimPrefix(header, "bytes "))
	dash := strings.Index(rest, "-")
	if dash < 0 {
		return nil
	}
	start, perr := strconv.ParseInt(strings.TrimSpace(rest[:dash]), 10, 64)
	if perr != nil {
		return nil
	}
	if start != wantStart {
		return fmt.Errorf("服务端返回的区间起点不符: 期望 %d，实际 %d", wantStart, start)
	}
	return nil
}
