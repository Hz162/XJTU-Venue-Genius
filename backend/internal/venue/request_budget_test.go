package venue

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"xjtu-venue-genius/internal/session"
)

func TestQueryBudgetSpacesConcurrentVenuesAndCapsInFlight(t *testing.T) {
	var mu sync.Mutex
	var starts []time.Time
	var active, peak int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		starts = append(starts, time.Now())
		active++
		if active > peak {
			peak = active
		}
		mu.Unlock()
		time.Sleep(240 * time.Millisecond)
		mu.Lock()
		active--
		mu.Unlock()
		_, _ = w.Write([]byte(`[]`))
	}))
	defer server.Close()
	client := NewClient(session.NewManager(t.TempDir()), nil, server.URL)
	errorsCh := make(chan error, 6)
	for i := 0; i < 6; i++ {
		go func() {
			_, err := client.doAjaxGet(context.Background(), server.URL, server.URL)
			errorsCh <- err
		}()
	}
	for i := 0; i < 6; i++ {
		if err := <-errorsCh; err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if peak > 1 {
		t.Fatalf("concurrent requests = %d, want <= 1", peak)
	}
	sort.Slice(starts, func(i, j int) bool { return starts[i].Before(starts[j]) })
	for i := 1; i < len(starts); i++ {
		if gap := starts[i].Sub(starts[i-1]); gap < 220*time.Millisecond {
			t.Fatalf("query starts only %v apart", gap)
		}
	}
}

func TestQueryBudgetEarlyProbeIntervalAndCancellation(t *testing.T) {
	var budget queryBudget
	release, err := budget.acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	release()
	start := time.Now()
	release, err = budget.acquire(WithQueryInterval(context.Background(), 400*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	release()
	if elapsed := time.Since(start); elapsed < 380*time.Millisecond {
		t.Fatalf("early query waited only %v", elapsed)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := budget.acquire(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("waiting must be cancelable: %v", err)
	}
}

func TestRateLimitBlocksOtherVenueQueriesAndPreservesRetryAfter(t *testing.T) {
	var count atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		w.Header().Set("Retry-After", "8")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte("limit"))
	}))
	defer server.Close()
	client := NewClient(session.NewManager(t.TempDir()), nil, server.URL)
	_, err := client.FetchSlots(context.Background(), 1, "2099-01-01", false)
	var limited *RateLimitError
	if !errors.As(err, &limited) || limited.RetryAfter < 8*time.Second {
		t.Fatalf("expected Retry-After >= 8s, got %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err = client.FetchSlots(ctx, 2, "2099-01-01", false)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("blocked request must cancel: %v", err)
	}
	if count.Load() != 1 {
		t.Fatalf("rate limited query reached server again: %d", count.Load())
	}
}

func TestRetryAfterParsingAndHTMLRateLimit(t *testing.T) {
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		raw  string
		want time.Duration
	}{
		{"", 3 * time.Second}, {"1", 3 * time.Second}, {"20", 20 * time.Second},
		{now.Add(30 * time.Second).Format(http.TimeFormat), 30 * time.Second},
		{"invalid", 3 * time.Second}, {"-1", 3 * time.Second},
	} {
		if got := retryAfterDuration(tc.raw, now); got != tc.want {
			t.Fatalf("%q: got %v want %v", tc.raw, got, tc.want)
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><title>请求频繁，稍后重试</title></html>`))
	}))
	defer server.Close()
	client := NewClient(session.NewManager(t.TempDir()), nil, server.URL)
	_, err := client.FetchSlots(context.Background(), 1, "2099-01-01", false)
	var limited *RateLimitError
	if !errors.As(err, &limited) || limited.RetryAfter < 3*time.Second {
		t.Fatalf("HTML rate limit must cool down: %v", err)
	}
}

func TestBookingLimitCacheUsesReportedValuesAndPreservesUnknown(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"id":1,"name":"A","advancenum":3},{"id":2,"name":"B"}]`))
	}))
	defer server.Close()
	client := NewClient(session.NewManager(t.TempDir()), nil, server.URL)
	if client.BookingLimit(1) != 0 {
		t.Fatal("unknown limit must not be fabricated")
	}
	venues, err := client.FetchVenues(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if client.BookingLimit(1) != 3 || client.BookingLimit(2) != 0 || venues[1].AdvanceNum != 0 {
		t.Fatalf("wrong actual venue limits: %+v", venues)
	}
}

func TestPlainTextWhiteHorseRateLimitTriggersSharedEscalatingCooldown(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		// Exact WhiteHorse response: HTTP 200 plain text (no '<' prefix)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("请求频繁，稍后重试"))
	}))
	defer server.Close()

	client := NewClient(session.NewManager(t.TempDir()), nil, server.URL)
	_, err := client.FetchSlots(context.Background(), 301, "2099-01-01", false)
	var limited *RateLimitError
	if !errors.As(err, &limited) || limited.RetryAfter != 3*time.Second || limited.Message != "请求频繁，稍后重试" {
		t.Fatalf("expected 3s RateLimitError on plain-text WhiteHorse body, got err=%v", err)
	}

	// Shared cooldown must immediately block follow-up requests.
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err = client.FetchSlots(ctx, 42, "2099-01-01", false)
	if !errors.Is(err, context.DeadlineExceeded) || hits.Load() != 1 {
		t.Fatalf("expected follow-up request blocked by shared cooldown, hits=%d err=%v", hits.Load(), err)
	}

	// Second consecutive hit escalates cooldown 3s -> 6s.
	client.queryBudget.mu.Lock()
	client.queryBudget.cooldownUntil = time.Now().Add(-time.Second)
	client.queryBudget.mu.Unlock()
	_, err = client.FetchSlots(context.Background(), 301, "2099-01-01", false)
	var limited2 *RateLimitError
	if !errors.As(err, &limited2) || limited2.RetryAfter != 6*time.Second {
		t.Fatalf("expected escalated 6s cooldown on 2nd consecutive hit, got err=%v", err)
	}
}

func TestGenerateCaptchaSkipsRedundantPreProbeAfterRecentAuthAndSubmitDetectsRateLimit(t *testing.T) {
	var paths []string
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/web/yyuser/searchorder.html":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[]`))
		case "/gen":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"cap-fast","captcha":{"backgroundImage":"data:image/jpeg;base64,AAA","sliderImage":"data:image/png;base64,BBB","backgroundImageWidth":590,"backgroundImageHeight":360,"sliderImageWidth":110,"sliderImageHeight":360}}`))
		case "/web/order/tobook.html":
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = w.Write([]byte("请求频繁，稍后重试"))
		}
	}))
	defer server.Close()

	client := NewClient(session.NewManager(t.TempDir()), nil, server.URL)
	if err := client.ProbeBusinessSession(context.Background()); err != nil {
		t.Fatalf("ProbeBusinessSession: %v", err)
	}
	capData, err := client.GenerateCaptcha(context.Background(), 42)
	if err != nil || capData.ID != "cap-fast" {
		t.Fatalf("GenerateCaptcha: cap=%+v err=%v", capData, err)
	}
	mu.Lock()
	gotPaths := append([]string(nil), paths...)
	mu.Unlock()
	if len(gotPaths) != 2 || gotPaths[0] != "/web/yyuser/searchorder.html" || gotPaths[1] != "/gen" {
		t.Fatalf("expected GenerateCaptcha to skip redundant pre-probe after recent auth, got %v", gotPaths)
	}

	_, err = client.SubmitBooking(context.Background(), 42, []AreaSlot{{StockID: 1, AreaDetailID: 2, TimeSlot: "18:00-19:00", AreaName: "1号场", Date: "2099-01-01"}}, "cap-fast", SliderResult{})
	var limited *RateLimitError
	if !errors.As(err, &limited) || limited.RetryAfter < 3*time.Second {
		t.Fatalf("expected SubmitBooking to classify WhiteHorse plain text as RateLimitError, got %v", err)
	}
}
