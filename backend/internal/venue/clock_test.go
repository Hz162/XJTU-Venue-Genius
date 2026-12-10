package venue

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"xjtu-venue-genius/internal/session"
)

func TestProbeClockOffsetRejectsUntrustedResponses(t *testing.T) {
	tests := []struct {
		name   string
		status int
		header http.Header
	}{
		{name: "missing Date", status: http.StatusOK, header: http.Header{"Date": nil}},
		{name: "invalid Date", status: http.StatusOK, header: http.Header{"Date": {"not a date"}}},
		{name: "multiple Date headers", status: http.StatusOK, header: http.Header{"Date": {time.Now().UTC().Format(http.TimeFormat), time.Now().UTC().Format(http.TimeFormat)}}},
		{name: "HTTP error", status: http.StatusInternalServerError},
		{name: "rate limited", status: http.StatusTooManyRequests},
		{name: "cached age", status: http.StatusOK, header: http.Header{"Age": {"12"}}},
		{name: "fresh cache entry", status: http.StatusOK, header: http.Header{"Age": {"0"}}},
		{name: "cache hit", status: http.StatusOK, header: http.Header{"X-Cache": {"Hit from proxy"}}},
		{name: "later cache hop hit", status: http.StatusOK, header: http.Header{"X-Cache": {"MISS", "HIT"}}},
		{name: "implausible positive offset", status: http.StatusOK, header: http.Header{"Date": {time.Now().Add(time.Minute).UTC().Format(http.TimeFormat)}}},
		{name: "implausible negative offset", status: http.StatusOK, header: http.Header{"Date": {time.Now().Add(-time.Minute).UTC().Format(http.TimeFormat)}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Date", time.Now().UTC().Format(http.TimeFormat))
				for name, values := range tt.header {
					w.Header()[name] = values
				}
				w.WriteHeader(tt.status)
			}))
			defer ts.Close()
			client := NewClient(session.NewManager(t.TempDir()), nil, ts.URL)
			if _, err := client.ProbeClockOffset(context.Background()); err == nil {
				t.Fatal("untrusted HTTP response must not produce a clock offset")
			}
		})
	}
}

func TestProbeClockEstimateReportsConservativeHTTPTime(t *testing.T) {
	for _, offset := range []time.Duration{3 * time.Second, -3 * time.Second} {
		t.Run(offset.String(), func(t *testing.T) {
			var mu sync.Mutex
			var arrivals []time.Time
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				arrivals = append(arrivals, time.Now())
				mu.Unlock()
				if r.Method != http.MethodHead || r.URL.Path != "/web/index.html" {
					t.Errorf("unexpected clock request: %s %s", r.Method, r.URL.Path)
				}
				if !strings.Contains(r.Header.Get("Cache-Control"), "no-cache") {
					t.Error("clock request must ask intermediaries to revalidate")
				}
				w.Header().Set("Date", time.Now().Add(offset).UTC().Format(http.TimeFormat))
				w.Header().Set("X-Cache", "MISS")
				w.WriteHeader(http.StatusOK)
			}))
			defer ts.Close()
			client := NewClient(session.NewManager(t.TempDir()), nil, ts.URL)
			before := time.Now()
			estimate, err := client.ProbeClockEstimate(context.Background())
			if err != nil {
				t.Fatalf("ProbeClockEstimate: %v", err)
			}
			if estimate.Status != "valid" || estimate.Source != "http_date" || estimate.BusinessClockConfirmed {
				t.Fatalf("HTTP Date must remain an unconfirmed HTTP estimate: %+v", estimate)
			}
			if estimate.OffsetMs < offset.Milliseconds()-1000 || estimate.OffsetMs > offset.Milliseconds()+1000 {
				t.Fatalf("offset = %d ms, want approximately %v", estimate.OffsetMs, offset)
			}
			if estimate.OffsetMs%1000 != 0 {
				t.Fatalf("whole-second Date cannot justify a millisecond offset: %+v", estimate)
			}
			if estimate.UncertaintyMs < 1000+(estimate.RTTMs+1)/2 {
				t.Fatalf("understated whole-second uncertainty: %+v", estimate)
			}
			if estimate.MeasuredAt.Before(before) || estimate.MeasuredAt.After(time.Now()) {
				t.Fatalf("invalid measurement timestamp: %+v", estimate)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(arrivals) != 3 || estimate.Samples != 3 {
				t.Fatalf("requests=%d, valid samples=%d, want 3 of each", len(arrivals), estimate.Samples)
			}
			for i := 1; i < len(arrivals); i++ {
				if arrivals[i].Sub(arrivals[i-1]) < 100*time.Millisecond {
					t.Fatal("clock requests must be spaced apart")
				}
			}
		})
	}
}

func TestProbeClockEstimateCountsOnlyValidSamples(t *testing.T) {
	var requests atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch requests.Add(1) {
		case 1:
			w.Header()["Date"] = nil
		case 2:
			w.Header().Set("Date", time.Now().Add(2*time.Second).UTC().Format(http.TimeFormat))
		case 3:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer ts.Close()
	client := NewClient(session.NewManager(t.TempDir()), nil, ts.URL)
	estimate, err := client.ProbeClockEstimate(context.Background())
	if err != nil || estimate.Status != "valid" || estimate.Samples != 1 {
		t.Fatalf("only the valid response may count: estimate=%+v error=%v", estimate, err)
	}
}

func TestClockSampleDoesNotAssumeDateTruncation(t *testing.T) {
	base := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	endpoint, _ := url.Parse("https://example.test/web/index.html")
	resp := &http.Response{StatusCode: 200, Header: http.Header{"Date": {base.Format(http.TimeFormat)}}, Request: &http.Request{URL: endpoint}}
	sample, err := validateClockSample(resp, endpoint, base, base.Add(100*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if sample.offset != -50*time.Millisecond {
		t.Fatalf("unexpected half-second correction: %v", sample.offset)
	}
	estimate := estimateClock([]clockSample{sample})
	if estimate.UncertaintyMs < 1550 {
		t.Fatal("Date quantization and reporting rounding uncertainty lost")
	}
}

func TestProbeClockEstimateRejectsRedirects(t *testing.T) {
	for _, external := range []bool{false, true} {
		name := "same-origin login"
		if external {
			name = "cross-origin"
		}
		t.Run(name, func(t *testing.T) {
			var redirectedRequests atomic.Int32
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				redirectedRequests.Add(1)
				w.WriteHeader(http.StatusOK)
			}))
			defer target.Close()
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/web/index.html" {
					redirectedRequests.Add(1)
					w.WriteHeader(http.StatusOK)
					return
				}
				location := "/web/login/pre.html"
				if external {
					location = target.URL + "/web/index.html"
				}
				http.Redirect(w, r, location, http.StatusFound)
			}))
			defer ts.Close()
			client := NewClient(session.NewManager(t.TempDir()), nil, ts.URL)
			estimate, err := client.ProbeClockEstimate(context.Background())
			if err == nil || estimate.Status != "unavailable" || estimate.Samples != 0 {
				t.Fatalf("redirect must not be a valid clock sample: %+v error=%v", estimate, err)
			}
			if redirectedRequests.Load() != 0 {
				t.Fatal("clock probe must not follow authentication or cross-origin redirects")
			}
		})
	}
}

func TestProbeClockEstimateRespectsCancellation(t *testing.T) {
	var requests atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		<-r.Context().Done()
	}))
	defer ts.Close()
	client := NewClient(session.NewManager(t.TempDir()), nil, ts.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	started := time.Now()
	estimate, err := client.ProbeClockEstimate(ctx)
	if !errors.Is(err, context.DeadlineExceeded) || estimate.Status != "unavailable" || estimate.Samples != 0 {
		t.Fatalf("cancelled measurement: estimate=%+v error=%v", estimate, err)
	}
	if requests.Load() != 1 || time.Since(started) > time.Second {
		t.Fatalf("cancellation did not stop promptly: requests=%d duration=%v", requests.Load(), time.Since(started))
	}
}

func TestProbeClockEstimateCancellationDuringSpacing(t *testing.T) {
	var requests atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()
	client := NewClient(session.NewManager(t.TempDir()), nil, ts.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	estimate, err := client.ProbeClockEstimate(ctx)
	if !errors.Is(err, context.DeadlineExceeded) || estimate.Status != "unavailable" || requests.Load() != 1 {
		t.Fatalf("cancelled during spacing: estimate=%+v error=%v requests=%d", estimate, err, requests.Load())
	}
}

func TestProbeClockEstimateBoundsEveryRequest(t *testing.T) {
	var requests atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		<-r.Context().Done()
	}))
	defer ts.Close()
	client := NewClient(session.NewManager(t.TempDir()), nil, ts.URL)
	started := time.Now()
	estimate, err := client.ProbeClockEstimate(context.Background())
	if err == nil || estimate.Status != "unavailable" || estimate.Samples != 0 {
		t.Fatalf("timed-out observations must not count: estimate=%+v error=%v", estimate, err)
	}
	if requests.Load() != 3 {
		t.Fatalf("requests=%d, want exactly three bounded attempts", requests.Load())
	}
	if elapsed := time.Since(started); elapsed > 6*time.Second {
		t.Fatalf("three short probes took too long: %v", elapsed)
	}
}

func TestClockEstimateUsesMedianOfLowRTTSamples(t *testing.T) {
	tests := []struct {
		name       string
		samples    []clockSample
		wantOffset int64
		wantCount  int
		wantRTT    int64
	}{
		{
			name: "median resists an offset outlier",
			samples: []clockSample{
				{offset: 2500 * time.Millisecond, rtt: 20 * time.Millisecond},
				{offset: 2700 * time.Millisecond, rtt: 30 * time.Millisecond},
				{offset: 9000 * time.Millisecond, rtt: 40 * time.Millisecond},
			},
			wantOffset: 3000, wantCount: 3, wantRTT: 40,
		},
		{
			name: "slow observation cannot move the estimate",
			samples: []clockSample{
				{offset: 8000 * time.Millisecond, rtt: 600 * time.Millisecond},
				{offset: 2100 * time.Millisecond, rtt: 10 * time.Millisecond},
				{offset: 2400 * time.Millisecond, rtt: 40 * time.Millisecond},
			},
			wantOffset: 2000, wantCount: 2, wantRTT: 40,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			estimate := estimateClock(tt.samples)
			if estimate.OffsetMs != tt.wantOffset || estimate.Samples != tt.wantCount || estimate.RTTMs != tt.wantRTT {
				t.Fatalf("estimate=%+v, want offset=%d samples=%d RTT=%d", estimate, tt.wantOffset, tt.wantCount, tt.wantRTT)
			}
			if estimate.UncertaintyMs < 1000+tt.wantRTT/2 {
				t.Fatalf("uncertainty must include Date resolution and RTT: %+v", estimate)
			}
		})
	}
}

func TestClockSampleRejectsExcessiveRTTAndUnexpectedURL(t *testing.T) {
	expected, _ := url.Parse("http://localhost/web/index.html")
	started := time.Date(2026, time.December, 10, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name  string
		url   string
		delay time.Duration
	}{
		{name: "slow response", url: expected.String(), delay: 1501 * time.Millisecond},
		{name: "negative RTT", url: expected.String(), delay: -time.Millisecond},
		{name: "different host", url: "http://other-host/web/index.html", delay: time.Millisecond},
		{name: "different path", url: "http://localhost/web/login/pre.html", delay: time.Millisecond},
		{name: "different scheme", url: "https://localhost/web/index.html", delay: time.Millisecond},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			finalURL, _ := url.Parse(tt.url)
			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Date": {started.Format(http.TimeFormat)}},
				Request:    &http.Request{URL: finalURL},
			}
			if _, err := validateClockSample(resp, expected, started, started.Add(tt.delay)); err == nil {
				t.Fatal("invalid observation must be rejected")
			}
		})
	}
}
