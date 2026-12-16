package downloader

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// Limiter 基于令牌桶的限速器，rate 为字节/秒，<=0 表示不限速
type Limiter struct {
	mu     sync.Mutex
	rate   int64 // 以原子方式读取，保证未限速时零开销
	burst  float64
	tokens float64
	last   time.Time
}

// NewLimiter 创建限速器
func NewLimiter(rate int64) *Limiter {
	l := &Limiter{}
	l.SetRate(rate)
	return l
}

// SetRate 调整限速速率
func (l *Limiter) SetRate(rate int64) {
	if rate < 0 {
		rate = 0
	}
	l.mu.Lock()
	if rate > 0 {
		l.burst = float64(rate)
		l.tokens = float64(rate)
	} else {
		l.burst = 0
		l.tokens = 0
	}
	l.last = time.Now()
	l.mu.Unlock()
	atomic.StoreInt64(&l.rate, rate)
}

// Rate 返回当前限速速率
func (l *Limiter) Rate() int64 {
	return atomic.LoadInt64(&l.rate)
}

// Wait 消耗 n 字节的令牌，不足时阻塞等待
func (l *Limiter) Wait(ctx context.Context, n int64) error {
	if n <= 0 {
		return nil
	}
	// 未限速时直接返回，避免在下载热路径上加锁
	if atomic.LoadInt64(&l.rate) <= 0 {
		return nil
	}
	for n > 0 {
		l.mu.Lock()
		rate := atomic.LoadInt64(&l.rate)
		if rate <= 0 {
			l.mu.Unlock()
			return nil
		}
		now := time.Now()
		if elapsed := now.Sub(l.last).Seconds(); elapsed > 0 {
			l.last = now
			l.tokens += elapsed * float64(rate)
			if l.tokens > l.burst {
				l.tokens = l.burst
			}
		}

		// 单次请求量超过桶容量时按桶容量拆分，避免永远无法满足
		chunk := n
		if l.burst > 0 && float64(chunk) > l.burst {
			chunk = int64(l.burst)
		}

		if l.tokens >= float64(chunk) {
			l.tokens -= float64(chunk)
			l.mu.Unlock()
			n -= chunk
			continue
		}

		missing := float64(chunk) - l.tokens
		wait := time.Duration(missing / float64(rate) * float64(time.Second))
		if wait < 10*time.Millisecond {
			wait = 10 * time.Millisecond
		}
		if wait > time.Second {
			wait = time.Second
		}
		l.mu.Unlock()

		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return nil
}
