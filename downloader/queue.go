package downloader

import (
	"context"
	"sync"
	"time"
)

// queuePollInterval 队列空转时的兜底轮询间隔。
//
// 正常路径完全依赖 notify 信号唤醒，此处的定时器只是防止极端情况下
// 信号丢失导致工作协程永久阻塞。
const queuePollInterval = 200 * time.Millisecond

// chunkQueue 分块任务队列。
//
// 工作协程从队列领取分块；下载失败的分块在退避后重新入队（放到队尾），
// 因此慢块不会阻塞其它块，队列在整个下载过程中都能保持满载，
// 有效并发数不会随进度推进而塌陷。
type chunkQueue struct {
	mu      sync.Mutex
	pending []chunk
	closed  bool
	notify  chan struct{}
}

// newChunkQueue 创建队列
func newChunkQueue() *chunkQueue {
	return &chunkQueue{notify: make(chan struct{}, 1)}
}

// push 将分块放入队尾
func (q *chunkQueue) push(c chunk) {
	q.mu.Lock()
	q.pending = append(q.pending, c)
	q.mu.Unlock()
	q.signal()
}

// signal 唤醒一个等待者（信号可合并，队列非空时会补发）
func (q *chunkQueue) signal() {
	select {
	case q.notify <- struct{}{}:
	default:
	}
}

// pop 领取一个分块。
//
// 返回 false 表示队列已关闭且为空，或上下文已取消。
func (q *chunkQueue) pop(ctx context.Context) (chunk, bool) {
	for {
		q.mu.Lock()
		if len(q.pending) > 0 {
			c := q.pending[0]
			q.pending = q.pending[1:]
			more := len(q.pending) > 0
			q.mu.Unlock()
			if more {
				// 队列里还有剩余时补发信号，避免其它工作协程空等
				q.signal()
			}
			return c, true
		}
		closed := q.closed
		q.mu.Unlock()
		if closed {
			return chunk{}, false
		}
		select {
		case <-ctx.Done():
			return chunk{}, false
		case <-q.notify:
		case <-time.After(queuePollInterval):
		}
	}
}

// close 关闭队列并唤醒所有等待者
func (q *chunkQueue) close() {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return
	}
	q.closed = true
	q.mu.Unlock()
	q.signal()
}
