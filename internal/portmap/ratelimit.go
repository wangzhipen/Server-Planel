package portmap

import (
	"context"
	"io"
	"sync"
	"time"
)

// tokenBucket implements a lightweight per-rule byte rate limiter.
type tokenBucket struct {
	mu         sync.Mutex
	rateBps    float64
	capacity   float64
	tokens     float64
	lastRefill time.Time
}

func newTokenBucket(kbps int) *tokenBucket {
	if kbps <= 0 {
		return nil
	}
	bps := float64(kbps) * 1024.0
	capBytes := bps
	if capBytes < 32*1024 {
		capBytes = 32 * 1024
	}
	return &tokenBucket{
		rateBps:    bps,
		capacity:   capBytes,
		tokens:     capBytes,
		lastRefill: time.Now(),
	}
}

func (b *tokenBucket) wait(ctx context.Context, n int) error {
	if b == nil || n <= 0 {
		return nil
	}
	need := float64(n)
	for {
		b.mu.Lock()
		now := time.Now()
		elapsed := now.Sub(b.lastRefill).Seconds()
		if elapsed > 0 {
			b.tokens += elapsed * b.rateBps
			if b.tokens > b.capacity {
				b.tokens = b.capacity
			}
			b.lastRefill = now
		}
		if b.tokens >= need {
			b.tokens -= need
			b.mu.Unlock()
			return nil
		}
		deficit := need - b.tokens
		b.tokens = 0
		waitDur := time.Duration(deficit/b.rateBps*float64(time.Second)) + time.Millisecond
		b.mu.Unlock()

		timer := time.NewTimer(waitDur)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
			return nil
		}
	}
}

type rateLimitedReader struct {
	ctx    context.Context
	reader io.Reader
	bucket *tokenBucket
}

func (r *rateLimitedReader) Read(p []byte) (int, error) {
	if r.bucket == nil {
		return r.reader.Read(p)
	}
	// Cap each read chunk so throttling stays smooth even at low Kbps.
	maxChunk := int(r.bucket.capacity / 2)
	if maxChunk < 1024 {
		maxChunk = 1024
	}
	if len(p) > maxChunk {
		p = p[:maxChunk]
	}
	n, err := r.reader.Read(p)
	if n > 0 {
		if werr := r.bucket.wait(r.ctx, n); werr != nil {
			return n, werr
		}
	}
	return n, err
}
