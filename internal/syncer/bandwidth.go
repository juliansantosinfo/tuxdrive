package syncer

import (
	"context"
	"io"
	"os"
	"sync"
	"time"
)

// BandwidthLimiter implements a thread-safe token bucket shared across transfers.
// A limit <= 0 means unlimited.
type BandwidthLimiter struct {
	mu         sync.Mutex
	limitKbps  int
	rateBytes  float64 // bytes per second
	burstBytes float64
	tokens     float64
	lastRefill time.Time
}

// NewBandwidthLimiter creates a limiter with the given limit in Kbps (0 = unlimited).
func NewBandwidthLimiter(limitKbps int) *BandwidthLimiter {
	b := &BandwidthLimiter{lastRefill: time.Now()}
	b.SetLimitKbps(limitKbps)
	return b
}

// SetLimitKbps updates the active limit in Kbps (0 = unlimited).
func (b *BandwidthLimiter) SetLimitKbps(kbps int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if kbps <= 0 {
		b.limitKbps = 0
		b.rateBytes = 0
		b.burstBytes = 0
		b.tokens = 0
		return
	}
	b.limitKbps = kbps
	b.rateBytes = float64(kbps) * 1000.0 / 8.0
	b.burstBytes = b.rateBytes
	if b.burstBytes < 32*1024 {
		b.burstBytes = 32 * 1024
	}
	if b.tokens > b.burstBytes || b.tokens == 0 {
		b.tokens = b.burstBytes
	}
	b.lastRefill = time.Now()
}

// LimitKbps returns the current configured limit in Kbps (0 = unlimited).
func (b *BandwidthLimiter) LimitKbps() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.limitKbps
}

// Wait blocks until n bytes can be transferred or ctx is canceled.
func (b *BandwidthLimiter) Wait(ctx context.Context, n int) error {
	if b == nil || n <= 0 {
		return nil
	}
	remaining := float64(n)
	for remaining > 0 {
		b.mu.Lock()
		if b.limitKbps <= 0 || b.rateBytes <= 0 {
			b.mu.Unlock()
			return nil
		}
		now := time.Now()
		elapsed := now.Sub(b.lastRefill).Seconds()
		if elapsed > 0 {
			b.tokens += elapsed * b.rateBytes
			if b.tokens > b.burstBytes {
				b.tokens = b.burstBytes
			}
			b.lastRefill = now
		}

		// Consume up to burstBytes per step so large chunks don't deadlock.
		take := remaining
		if take > b.burstBytes {
			take = b.burstBytes
		}
		if b.tokens >= take {
			b.tokens -= take
			remaining -= take
			b.mu.Unlock()
			continue
		}

		deficit := take - b.tokens
		waitDur := time.Duration(deficit / b.rateBytes * float64(time.Second))
		if waitDur < time.Millisecond {
			waitDur = time.Millisecond
		}
		b.mu.Unlock()

		t := time.NewTimer(waitDur)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		}
	}
	return nil
}

// MinPositiveKbps returns the smaller positive value between a and b, or 0 if neither is positive.
func MinPositiveKbps(a, b int) int {
	if a <= 0 && b <= 0 {
		return 0
	}
	if a <= 0 {
		return b
	}
	if b <= 0 {
		return a
	}
	if a < b {
		return a
	}
	return b
}

type limitedReader struct {
	ctx     context.Context
	r       io.Reader
	limiter *BandwidthLimiter
}

func (lr *limitedReader) Read(p []byte) (int, error) {
	if lr.limiter == nil || lr.limiter.LimitKbps() <= 0 {
		return lr.r.Read(p)
	}
	// Cap read size to keep throttling smooth.
	const maxSlice = 32 * 1024
	if len(p) > maxSlice {
		p = p[:maxSlice]
	}
	n, err := lr.r.Read(p)
	if n > 0 {
		if waitErr := lr.limiter.Wait(lr.ctx, n); waitErr != nil {
			return n, waitErr
		}
	}
	return n, err
}

type limitedReadSeeker struct {
	limitedReader
	rs io.ReadSeeker
}

func (lrs *limitedReadSeeker) Seek(offset int64, whence int) (int64, error) {
	return lrs.rs.Seek(offset, whence)
}

type limitedFileReader struct {
	limitedReadSeeker
	st interface{ Stat() (os.FileInfo, error) }
}

func (lfr *limitedFileReader) Stat() (os.FileInfo, error) {
	return lfr.st.Stat()
}

// NewLimitedReader wraps r with bandwidth throttling while preserving io.ReadSeeker and Stat().
func NewLimitedReader(ctx context.Context, r io.Reader, limiter *BandwidthLimiter) io.Reader {
	if limiter == nil {
		return r
	}
	lr := limitedReader{ctx: ctx, r: r, limiter: limiter}
	if rs, ok := r.(io.ReadSeeker); ok {
		lrs := limitedReadSeeker{limitedReader: lr, rs: rs}
		if st, ok := r.(interface{ Stat() (os.FileInfo, error) }); ok {
			return &limitedFileReader{limitedReadSeeker: lrs, st: st}
		}
		return &lrs
	}
	return &lr
}

type limitedWriter struct {
	ctx     context.Context
	w       io.Writer
	limiter *BandwidthLimiter
}

func (lw *limitedWriter) Write(p []byte) (int, error) {
	if lw.limiter != nil && lw.limiter.LimitKbps() > 0 && len(p) > 0 {
		if err := lw.limiter.Wait(lw.ctx, len(p)); err != nil {
			return 0, err
		}
	}
	return lw.w.Write(p)
}

// NewLimitedWriter wraps w with bandwidth throttling.
func NewLimitedWriter(ctx context.Context, w io.Writer, limiter *BandwidthLimiter) io.Writer {
	if limiter == nil {
		return w
	}
	return &limitedWriter{ctx: ctx, w: w, limiter: limiter}
}
