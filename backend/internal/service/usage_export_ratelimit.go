package service

import (
	"context"
	"io"
	"time"
)

// rateLimitedReader 以令牌桶平滑限制流式下载速率，防止单次大文件下载占满主站出口带宽。
type rateLimitedReader struct {
	ctx         context.Context
	r           io.Reader
	bytesPerSec int64
	burst       int64
	tokens      float64
	lastRefill  time.Time
}

// NewRateLimitedReader 返回一个带速率上限的 io.Reader；bytesPerSec <= 0 时原样返回。
func NewRateLimitedReader(ctx context.Context, r io.Reader, bytesPerSec int64) io.Reader {
	if r == nil || bytesPerSec <= 0 {
		return r
	}
	burst := bytesPerSec / 4
	if burst < 64*1024 {
		burst = 64 * 1024
	}
	return &rateLimitedReader{
		ctx:         ctx,
		r:           r,
		bytesPerSec: bytesPerSec,
		burst:       burst,
		tokens:      float64(burst),
		lastRefill:  time.Now(),
	}
}

func (l *rateLimitedReader) Read(p []byte) (int, error) {
	if l.ctx != nil && l.ctx.Err() != nil {
		return 0, l.ctx.Err()
	}
	maxRead := len(p)
	if int64(maxRead) > l.burst {
		maxRead = int(l.burst)
	}
	n, err := l.r.Read(p[:maxRead])
	if n > 0 {
		now := time.Now()
		elapsed := now.Sub(l.lastRefill).Seconds()
		if elapsed > 0 {
			l.tokens += elapsed * float64(l.bytesPerSec)
			if l.tokens > float64(l.burst) {
				l.tokens = float64(l.burst)
			}
			l.lastRefill = now
		}
		l.tokens -= float64(n)
		if l.tokens < 0 {
			waitDur := time.Duration((-l.tokens / float64(l.bytesPerSec)) * float64(time.Second))
			if waitDur > 0 {
				timer := time.NewTimer(waitDur)
				if l.ctx != nil {
					select {
					case <-l.ctx.Done():
						timer.Stop()
						return n, l.ctx.Err()
					case <-timer.C:
					}
				} else {
					<-timer.C
				}
				l.tokens = 0
				l.lastRefill = time.Now()
			}
		}
	}
	return n, err
}
