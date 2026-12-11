package venue

import (
	"context"
	"fmt"
	"log"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-resty/resty/v2"
)

const (
	minimumQueryInterval   = 250 * time.Millisecond
	minimumRateCooldown    = 3 * time.Second
	maxRateCooldown        = 30 * time.Second
	rateLimitStreakWindow  = 60 * time.Second
	maximumQueriesInFlight = 1
)

type queryIntervalContextKey struct{}

// WithQueryInterval raises the shared account query spacing for early probes.
// A shorter interval never bypasses the minimum shared request budget.
func WithQueryInterval(ctx context.Context, interval time.Duration) context.Context {
	return context.WithValue(ctx, queryIntervalContextKey{}, interval)
}

type RateLimitError struct {
	RetryAfter time.Duration
	Message    string
}

func (e *RateLimitError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("场馆请求触发频控，需等待约 %.0f 秒", e.RetryAfter.Seconds())
}

// queryBudget belongs to one Client (and its account/session). Pending callers
// do not pre-reserve starts: a newly observed cooldown also applies to them.
type queryBudget struct {
	mu                sync.Mutex
	active            int
	lastStart         time.Time
	lastInterval      time.Duration
	cooldownUntil     time.Time
	consecutiveLimits int
	lastLimitAt       time.Time
	changed           chan struct{}
}

func (b *queryBudget) signalLocked() {
	if b.changed != nil {
		close(b.changed)
	}
	b.changed = make(chan struct{})
}

func (b *queryBudget) acquire(ctx context.Context) (func(), error) {
	interval, _ := ctx.Value(queryIntervalContextKey{}).(time.Duration)
	if interval < minimumQueryInterval {
		interval = minimumQueryInterval
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		b.mu.Lock()
		if b.changed == nil {
			b.changed = make(chan struct{})
		}
		now := time.Now()
		spacing := max(interval, b.lastInterval)
		earliest := b.lastStart.Add(spacing)
		if b.cooldownUntil.After(earliest) {
			earliest = b.cooldownUntil
		}
		if b.active < maximumQueriesInFlight && !now.Before(earliest) {
			b.active++
			b.lastStart, b.lastInterval = now, interval
			b.mu.Unlock()
			var once sync.Once
			return func() {
				once.Do(func() {
					b.mu.Lock()
					b.active--
					b.signalLocked()
					b.mu.Unlock()
				})
			}, nil
		}
		changed := b.changed
		wait := earliest.Sub(now)
		capacityBlocked := b.active >= maximumQueriesInFlight
		b.mu.Unlock()
		if capacityBlocked || wait <= 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-changed:
			}
			continue
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-changed:
			timer.Stop()
		case <-timer.C:
		}
	}
}

func (b *queryBudget) coolDown(delay time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	until := time.Now().Add(delay)
	if until.After(b.cooldownUntil) {
		b.cooldownUntil = until
		b.signalLocked()
	}
}

// recordRateLimit applies exponential backoff across consecutive WhiteHorse/HTTP
// rate limits (3s -> 6s -> 12s -> 24s -> 30s) while still honoring any longer
// server-provided Retry-After header.
func (b *queryBudget) recordRateLimit(retryAfter time.Duration) (time.Duration, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	if !b.lastLimitAt.IsZero() && now.Sub(b.lastLimitAt) > rateLimitStreakWindow {
		b.consecutiveLimits = 0
	}
	b.consecutiveLimits++
	b.lastLimitAt = now
	streak := b.consecutiveLimits

	escalated := minimumRateCooldown << min(streak-1, 3)
	if escalated > maxRateCooldown {
		escalated = maxRateCooldown
	}
	delay := max(retryAfter, escalated)
	until := now.Add(delay)
	if until.After(b.cooldownUntil) {
		b.cooldownUntil = until
		b.signalLocked()
	}
	return delay, streak
}

func (b *queryBudget) recordSuccess() {
	b.mu.Lock()
	b.consecutiveLimits = 0
	b.mu.Unlock()
}

func retryAfterDuration(raw string, now time.Time) time.Duration {
	raw = strings.TrimSpace(raw)
	if seconds, err := strconv.ParseInt(raw, 10, 64); err == nil && seconds > 0 {
		// Saturate only at Duration's representable range, never shorten a valid
		// Retry-After to a locally chosen cooldown ceiling.
		if seconds > math.MaxInt64/int64(time.Second) {
			return time.Duration(math.MaxInt64)
		}
		return max(minimumRateCooldown, time.Duration(seconds)*time.Second)
	}
	if until, err := http.ParseTime(raw); err == nil {
		return max(minimumRateCooldown, until.Sub(now))
	}
	return minimumRateCooldown
}

// isRateLimitBody detects both HTML and plain-text WhiteHorse gateway throttle
// responses (e.g. HTTP 200 27-byte plain text "请求频繁，稍后重试").
func isRateLimitBody(body string) bool {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" || len(trimmed) > 4096 {
		return false
	}
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		return false
	}
	low := strings.ToLower(trimmed)
	return strings.Contains(trimmed, "请求频繁") ||
		strings.Contains(trimmed, "操作频繁") ||
		strings.Contains(trimmed, "访问频繁") ||
		strings.Contains(trimmed, "频繁") ||
		strings.Contains(low, "too many requests")
}

func redactURLForLog(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

// observeRateLimitResponse must run before releasing an in-flight query so a
// queued request cannot slip through before the shared cooldown is recorded.
func (c *Client) observeRateLimitResponse(resp *resty.Response) *RateLimitError {
	if resp == nil {
		return nil
	}
	status := resp.StatusCode()
	message := ""
	limited := status == http.StatusTooManyRequests ||
		(status == http.StatusServiceUnavailable && resp.Header().Get("Retry-After") != "")
	if !limited {
		body := strings.TrimSpace(decodeBody(resp.Body()))
		if isRateLimitBody(body) {
			limited = true
			if strings.HasPrefix(body, "<") {
				message = extractNotice(body)
			} else {
				message = body
			}
		}
	}
	if !limited {
		if status >= 200 && status < 300 {
			c.queryBudget.recordSuccess()
		}
		return nil
	}
	rawDelay := retryAfterDuration(resp.Header().Get("Retry-After"), time.Now())
	delay, streak := c.queryBudget.recordRateLimit(rawDelay)
	log.Printf("[venue][rate-limit] status=%d streak=%d cooldown=%s url=%s msg=%q",
		status, streak, delay.Round(time.Millisecond), redactURLForLog(responseFinalURL(resp)), message)
	return &RateLimitError{RetryAfter: delay, Message: message}
}
