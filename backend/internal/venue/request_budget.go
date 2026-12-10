package venue

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-resty/resty/v2"
)

const (
	minimumQueryInterval   = 100 * time.Millisecond
	minimumRateCooldown    = 3 * time.Second
	maximumQueriesInFlight = 2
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
	mu            sync.Mutex
	active        int
	lastStart     time.Time
	lastInterval  time.Duration
	cooldownUntil time.Time
	changed       chan struct{}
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
		if strings.HasPrefix(body, "<") && strings.Contains(body, "频繁") {
			limited, message = true, extractNotice(body)
		}
	}
	if !limited {
		return nil
	}
	delay := retryAfterDuration(resp.Header().Get("Retry-After"), time.Now())
	c.queryBudget.coolDown(delay)
	return &RateLimitError{RetryAfter: delay, Message: message}
}

// BookingLimit returns the last successfully fetched limit; zero means unknown.
func (c *Client) BookingLimit(venueID int) int {
	c.bookingLimitsMu.RLock()
	defer c.bookingLimitsMu.RUnlock()
	return c.bookingLimits[venueID]
}

// EnsureBookingLimit also serves headless engine callers that never opened the
// venue list. A supplied zero remains unknown rather than an invented limit.
func (c *Client) EnsureBookingLimit(ctx context.Context, venueID int) (int, error) {
	c.bookingLimitsMu.RLock()
	limit, known := c.bookingLimits[venueID]
	c.bookingLimitsMu.RUnlock()
	if known {
		return limit, nil
	}
	if _, err := c.FetchVenues(ctx); err != nil {
		return 0, err
	}
	return c.BookingLimit(venueID), nil
}
