package venue

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

const (
	clockProbeAttempts = 3
	clockProbeSpacing  = 250 * time.Millisecond
	clockProbeTimeout  = 1500 * time.Millisecond
	clockMaxRTT        = 1500 * time.Millisecond
	clockMaxOffset     = 10 * time.Second
	clockLowRTTWindow  = 250 * time.Millisecond
	clockSource        = "http_date"
)

// ClockEstimate describes the HTTP server's Date header, not a verified venue
// release clock. OffsetMs is server time minus local time, rounded to seconds.
type ClockEstimate struct {
	Status                 string    `json:"status"`
	OffsetMs               int64     `json:"offsetMs"`
	UncertaintyMs          int64     `json:"uncertaintyMs"`
	RTTMs                  int64     `json:"rttMs"`
	Samples                int       `json:"samples"`
	MeasuredAt             time.Time `json:"measuredAt"`
	Source                 string    `json:"source"`
	BusinessClockConfirmed bool      `json:"businessClockConfirmed"`
}

type clockSample struct {
	offset     time.Duration
	rtt        time.Duration
	measuredAt time.Time
}

// ProbeClockEstimate makes at most three spaced, bounded HEAD requests. Invalid
// attempts never contribute to Samples; Samples counts the low-RTT observations
// used in the estimate. Cancellation invalidates the unfinished measurement.
func (c *Client) ProbeClockEstimate(ctx context.Context) (ClockEstimate, error) {
	unavailable := ClockEstimate{Status: "unavailable", Source: clockSource}
	expected, err := url.Parse(c.baseURL + "/index.html")
	if err != nil || expected.Host == "" || (expected.Scheme != "http" && expected.Scheme != "https") {
		return unavailable, errors.New("clock probe URL is invalid")
	}

	// Copy the HTTP configuration so the shared session's redirects and timeout
	// remain unchanged. Do not follow a login redirect or sample another origin.
	sessionClient := c.mgr.Client()
	httpClient := *sessionClient.GetClient()
	httpClient.Timeout = clockProbeTimeout
	httpClient.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}

	samples := make([]clockSample, 0, clockProbeAttempts)
	failures := make([]error, 0, clockProbeAttempts)
	for attempt := 0; attempt < clockProbeAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return unavailable, err
		}
		if attempt > 0 {
			timer := time.NewTimer(clockProbeSpacing)
			select {
			case <-ctx.Done():
				timer.Stop()
				return unavailable, ctx.Err()
			case <-timer.C:
			}
		}
		probeCtx, cancel := context.WithTimeout(ctx, clockProbeTimeout)
		release, budgetErr := c.queryBudget.acquire(probeCtx)
		if budgetErr != nil {
			cancel()
			return unavailable, budgetErr
		}
		req, err := http.NewRequestWithContext(probeCtx, http.MethodHead, expected.String(), nil)
		if err != nil {
			release()
			cancel()
			return unavailable, err
		}
		req.Header = sessionClient.Header.Clone()
		req.Header.Set("Cache-Control", "no-cache, no-store")
		req.Header.Set("Pragma", "no-cache")
		started := time.Now()
		resp, requestErr := httpClient.Do(req)
		received := time.Now()
		if resp != nil && (resp.StatusCode == http.StatusTooManyRequests || (resp.StatusCode == http.StatusServiceUnavailable && resp.Header.Get("Retry-After") != "")) {
			rawDelay := retryAfterDuration(resp.Header.Get("Retry-After"), received)
			delay, streak := c.queryBudget.recordRateLimit(rawDelay)
			log.Printf("[venue][clock] rate-limited status=%d streak=%d cooldown=%s", resp.StatusCode, streak, delay.Round(time.Millisecond))
			if resp.Body != nil {
				resp.Body.Close()
			}
			release()
			cancel()
			return unavailable, &RateLimitError{RetryAfter: delay}
		}
		if requestErr == nil {
			var sample clockSample
			sample, requestErr = validateClockSample(resp, expected, started, received)
			if requestErr == nil {
				samples = append(samples, sample)
			}
		}
		if resp != nil && resp.Body != nil {
			resp.Body.Close()
		}
		cancel()
		release()
		if err := ctx.Err(); err != nil {
			return unavailable, err
		}
		if requestErr != nil {
			failures = append(failures, requestErr)
		}
	}
	if len(samples) == 0 {
		return unavailable, fmt.Errorf("HTTP clock estimate unavailable: %w", errors.Join(failures...))
	}
	return estimateClock(samples), nil
}

func validateClockSample(resp *http.Response, expected *url.URL, started, received time.Time) (clockSample, error) {
	if resp == nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return clockSample{}, errors.New("clock probe did not return HTTP 2xx")
	}
	if resp.Request == nil || resp.Request.URL == nil ||
		!strings.EqualFold(resp.Request.URL.Scheme, expected.Scheme) ||
		!strings.EqualFold(resp.Request.URL.Host, expected.Host) ||
		resp.Request.URL.EscapedPath() != expected.EscapedPath() {
		return clockSample{}, errors.New("clock probe response has an unexpected origin or path")
	}
	if _, hasAge := resp.Header["Age"]; hasAge || strings.Contains(strings.ToUpper(strings.Join(resp.Header.Values("X-Cache"), ",")), "HIT") {
		return clockSample{}, errors.New("clock probe response may be cached")
	}
	dateValues := resp.Header.Values("Date")
	if len(dateValues) != 1 || strings.TrimSpace(dateValues[0]) == "" {
		return clockSample{}, errors.New("clock probe response lacks a single Date header")
	}
	serverTime, err := http.ParseTime(dateValues[0])
	if err != nil {
		return clockSample{}, fmt.Errorf("clock probe Date is invalid: %w", err)
	}
	rtt := received.Sub(started)
	if rtt < 0 || rtt > clockMaxRTT {
		return clockSample{}, errors.New("clock probe RTT is outside the accepted range")
	}
	// Date has whole-second resolution, but its rounding/truncation behavior is
	// not established. Do not assume a half-second correction at this source.
	midpoint := started.Add(rtt / 2)
	offset := serverTime.Sub(midpoint)
	if offset < -clockMaxOffset || offset > clockMaxOffset {
		return clockSample{}, errors.New("clock probe offset exceeds 10 seconds")
	}
	return clockSample{offset: offset, rtt: rtt, measuredAt: received}, nil
}

func estimateClock(samples []clockSample) ClockEstimate {
	sort.Slice(samples, func(i, j int) bool { return samples[i].rtt < samples[j].rtt })
	lowRTTLimit := samples[0].rtt + clockLowRTTWindow
	used := samples[:0]
	for _, sample := range samples {
		if sample.rtt <= lowRTTLimit {
			used = append(used, sample)
		}
	}
	offsets := make([]time.Duration, 0, len(used))
	var maxRTT time.Duration
	var measuredAt time.Time
	for _, sample := range used {
		offsets = append(offsets, sample.offset)
		if sample.rtt > maxRTT {
			maxRTT = sample.rtt
		}
		if sample.measuredAt.After(measuredAt) {
			measuredAt = sample.measuredAt
		}
	}
	median := medianClockDuration(offsets)
	deviations := make([]time.Duration, 0, len(used))
	for _, sample := range used {
		deviation := sample.offset - median
		if deviation < 0 {
			deviation = -deviation
		}
		deviations = append(deviations, deviation)
	}
	// Retain a full second for unknown Date quantization plus half a second
	// for rounding the displayed estimate; this is not a business-clock bound.
	// RTT and observed disagreement can increase uncertainty, never reduce it.
	uncertainty := 1500*time.Millisecond + maxRTT/2 + medianClockDuration(deviations)
	return ClockEstimate{
		Status:        "valid",
		OffsetMs:      median.Round(time.Second).Milliseconds(),
		UncertaintyMs: (uncertainty + time.Millisecond - 1).Milliseconds(),
		RTTMs:         (maxRTT + time.Millisecond - 1).Milliseconds(),
		Samples:       len(used),
		MeasuredAt:    measuredAt,
		Source:        clockSource,
		// An HTTP response never establishes the venue's business release clock.
		BusinessClockConfirmed: false,
	}
}

func medianClockDuration(values []time.Duration) time.Duration {
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	middle := len(values) / 2
	if len(values)%2 == 0 {
		return values[middle-1] + (values[middle]-values[middle-1])/2
	}
	return values[middle]
}
