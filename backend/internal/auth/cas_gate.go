package auth

import (
	"context"
	"errors"
	"fmt"
	stdlog "log"
	"sync"
	"time"
)

var ErrCASThrottled = errors.New("CAS 登录尝试过于频繁，已暂停以保护账号")

type CASThrottledError struct {
	RetryAfter time.Duration
}

func (e *CASThrottledError) Error() string {
	secs := int64((e.RetryAfter + time.Second - 1) / time.Second)
	if secs < 1 {
		secs = 1
	}
	return fmt.Sprintf("登录尝试过于频繁，已暂停 %d 秒以保护账号", secs)
}

func (e *CASThrottledError) Unwrap() error {
	return ErrCASThrottled
}

// casGate serializes and paces password-bearing CAS requests (/cas/mfa/detect
// and /cas/login POST) so transient errors or retries never hammer login.xjtu.edu.cn
// and trigger university CAS risk-control blocks.
type casGate struct {
	postMu sync.Mutex

	mu                  sync.Mutex
	lastPostAt          time.Time
	consecutiveFailures int
	backoffUntil        time.Time

	minIntervalOK    time.Duration
	minIntervalFail  time.Duration
	backoffBase      time.Duration
	backoffMax       time.Duration
	failureThreshold int
	nowFn            func() time.Time
	sleepFn          func(ctx context.Context, d time.Duration) error
}

func newCASGate() *casGate {
	return &casGate{
		minIntervalOK:    1000 * time.Millisecond,
		minIntervalFail:  4000 * time.Millisecond,
		backoffBase:      30 * time.Second,
		backoffMax:       10 * time.Minute,
		failureThreshold: 3,
		nowFn:            time.Now,
		sleepFn:          sleepWithContext,
	}
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (g *casGate) checkAllowedLocked(now time.Time) error {
	if !g.backoffUntil.IsZero() && now.Before(g.backoffUntil) {
		return &CASThrottledError{RetryAfter: g.backoffUntil.Sub(now)}
	}
	return nil
}

// Acquire enforces serialization, backoff checks, and adaptive pacing before a
// password-bearing CAS POST. Set sameFlow=true when a /cas/login POST directly
// follows /cas/mfa/detect inside the same Login flow.
func (g *casGate) Acquire(ctx context.Context, sameFlow bool) (func(), error) {
	if g == nil {
		return func() {}, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	g.mu.Lock()
	if err := g.checkAllowedLocked(g.nowFn()); err != nil {
		g.mu.Unlock()
		return nil, err
	}
	g.mu.Unlock()

	g.postMu.Lock()
	g.mu.Lock()
	now := g.nowFn()
	if err := g.checkAllowedLocked(now); err != nil {
		g.mu.Unlock()
		g.postMu.Unlock()
		return nil, err
	}
	wait := time.Duration(0)
	if !sameFlow && !g.lastPostAt.IsZero() {
		spacing := g.minIntervalOK
		if g.consecutiveFailures > 0 {
			spacing = g.minIntervalFail
		}
		if elapsed := now.Sub(g.lastPostAt); elapsed >= 0 && elapsed < spacing {
			wait = spacing - elapsed
		}
	}
	g.mu.Unlock()

	if wait > 0 {
		stdlog.Printf("[auth][cas-gate] spacing credential POST by %s", wait.Round(time.Millisecond))
		if err := g.sleepFn(ctx, wait); err != nil {
			g.postMu.Unlock()
			return nil, err
		}
	}

	g.mu.Lock()
	g.lastPostAt = g.nowFn()
	g.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			g.postMu.Unlock()
		})
	}, nil
}

func (g *casGate) RecordSuccess() {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.consecutiveFailures = 0
	g.backoffUntil = time.Time{}
	g.mu.Unlock()
}

func (g *casGate) RecordFailure() {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.consecutiveFailures++
	if g.consecutiveFailures >= g.failureThreshold {
		shift := g.consecutiveFailures - g.failureThreshold
		if shift > 5 {
			shift = 5
		}
		delay := g.backoffBase << shift
		if delay > g.backoffMax {
			delay = g.backoffMax
		}
		g.backoffUntil = g.nowFn().Add(delay)
		stdlog.Printf("[auth][cas-gate] consecutive failures=%d, backing off %s", g.consecutiveFailures, delay)
	}
}
