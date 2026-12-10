package venue

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"xjtu-venue-genius/internal/session"
)

func TestMetadataPersistsAndRefreshesWithoutErasingValidValues(t *testing.T) {
	var mode atomic.Int32
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch mode.Load() {
		case 1:
			fmt.Fprint(w, `<html><title>未到可预订时间</title></html>`)
		case 2:
			fmt.Fprint(w, `[{"id":101,"name":"创新港一号巨构羽毛球场","advancenum":0}]`)
		case 3:
			fmt.Fprint(w, `[{"id":101,"name":"创新港一号巨构羽毛球场","advancenum":4}]`)
		default:
			fmt.Fprint(w, `[{"id":101,"name":"创新港一号巨构羽毛球场","advancenum":3}]`)
		}
	}))
	defer server.Close()
	dir := t.TempDir()
	makeClient := func() *Client {
		c := NewClient(session.NewManager(t.TempDir()), nil, server.URL)
		if err := c.EnableMetadataCache(dir); err != nil {
			t.Fatal(err)
		}
		return c
	}
	first := makeClient()
	if _, err := first.FetchVenues(context.Background()); err != nil {
		t.Fatal(err)
	}
	info, err := first.FetchBookingLimitForVenue(context.Background(), 101, "创新港一号巨构羽毛球场")
	if err != nil || info.Limit != 3 || info.Source != "live" || info.UpdatedAt.IsZero() {
		t.Fatalf("live %+v %v", info, err)
	}
	mode.Store(1)
	second := makeClient()
	got, err := second.FetchBookingLimitForVenue(context.Background(), 101, "创新港一号巨构羽毛球场")
	if err != nil || got.Limit != 3 || got.Source != "cached_live" || !got.UpdatedAt.Equal(info.UpdatedAt) {
		t.Fatalf("restart cache %+v %v", got, err)
	}
	if _, err := second.FetchVenues(context.Background()); err == nil {
		t.Fatal("notice swallowed")
	}
	if second.BookingLimit(101) != 3 {
		t.Fatal("failure erased cache")
	}
	mode.Store(2)
	venues, err := second.FetchVenues(context.Background())
	if err != nil || venues[0].AdvanceNum != 3 || venues[0].AdvanceNumSource != "cached_live" {
		t.Fatalf("zero erased cache: %+v %v", venues, err)
	}
	mode.Store(3)
	if _, err := second.FetchVenues(context.Background()); err != nil {
		t.Fatal(err)
	}
	third := makeClient()
	if third.BookingLimit(101) != 4 {
		t.Fatal("new successful value did not persist")
	}
	before := calls.Load()
	if err := third.RefreshMetadataIfDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != before {
		t.Fatal("fresh cache generated extra traffic")
	}
}

func TestMetadataIdentityDoesNotEquateGiantAndAirDome(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `<title>未到可预订时间</title>`) }))
	defer server.Close()
	c := NewClient(session.NewManager(t.TempDir()), nil, server.URL)
	got, err := c.FetchBookingLimitForVenue(context.Background(), 101, "创新港一号巨构羽毛球场")
	if err != nil || got.Limit != 0 || got.Source != "unknown" || got.HistoricalVenueName == "" {
		t.Fatalf("wrong historic identity %+v %v", got, err)
	}
	got, err = c.FetchBookingLimitForVenue(context.Background(), 101, "创新港气膜馆羽毛球场")
	if err != nil || got.Limit != 2 || got.Source != "v1_manual" {
		t.Fatalf("known historic identity %+v %v", got, err)
	}
	if n, err := c.EnsureBookingLimitForVenue(context.Background(), 101, "创新港一号巨构羽毛球场"); err != nil || n != 1 {
		t.Fatalf("unknown operational cap=%d %v", n, err)
	}
}

func TestMetadataRetainsBlockingErrorsAndProtection(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Retry-After", "8")
		w.WriteHeader(429)
	}))
	defer server.Close()
	c := NewClient(session.NewManager(t.TempDir()), nil, server.URL)
	c.SetMetadataRefreshAllowed(func() bool { return false })
	if err := c.RefreshMetadataIfDue(context.Background()); err != nil || calls.Load() != 0 {
		t.Fatal("protected refresh sent request")
	}
	c.SetMetadataRefreshAllowed(func() bool { return true })
	_, err := c.FetchBookingLimit(context.Background(), 101)
	var limited *RateLimitError
	if !errors.As(err, &limited) {
		t.Fatalf("lost rate error %v", err)
	}
	_, err = c.FetchBookingLimit(context.Background(), 101)
	if !errors.As(err, &limited) || calls.Load() != 1 {
		t.Fatalf("lost cooldown %v %d", err, calls.Load())
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = c.FetchBookingLimit(ctx, 101); !errors.Is(err, context.Canceled) {
		t.Fatal("lost cancellation")
	}
}

func TestMetadataRejectsCorruptOrWrongOriginCache(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "venue-metadata.json"), []byte(`{"version":1,"origin":"http://wrong.invalid","entries":[{"venueId":101,"venueName":"A","limit":999,"updatedAt":"2026-12-10T00:00:00Z"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	c := NewClient(session.NewManager(t.TempDir()), nil, "http://expected.invalid")
	if err := c.EnableMetadataCache(dir); err == nil {
		t.Fatal("accepted wrong origin")
	}
	if c.BookingLimit(101) == 999 {
		t.Fatal("wrong origin polluted cache")
	}
}

func TestMetadataCanceledRequestDoesNotPoisonNextCaller(t *testing.T) {
	for _, canceled := range []bool{true, false} {
		name := "deadline"
		if canceled {
			name = "canceled"
		}
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, `[{"id":101,"name":"创新港一号巨构羽毛球场","advancenum":3}]`)
			}))
			defer server.Close()
			c := NewClient(session.NewManager(t.TempDir()), nil, server.URL)
			if _, err := c.FetchVenues(context.Background()); err != nil {
				t.Fatal(err)
			}
			previousRefresh := c.metadataNextRefresh
			ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
			want := context.DeadlineExceeded
			if canceled {
				cancel()
				ctx, cancel = context.WithCancel(context.Background())
				cancel()
				want = context.Canceled
			}
			defer cancel()
			if _, err := c.FetchVenues(ctx); !errors.Is(err, want) {
				t.Fatalf("originating error = %v, want %v", err, want)
			}
			limit, err := c.EnsureBookingLimitForVenue(context.Background(), 101, "创新港一号巨构羽毛球场")
			if err != nil || limit != 3 {
				t.Fatalf("active caller inherited old request failure: cap=%d err=%v", limit, err)
			}
			if !c.metadataNextRefresh.Equal(previousRefresh) {
				t.Fatal("caller cancellation changed shared freshness deadline")
			}
		})
	}
}

func TestMetadataOldLoginFlightDoesNotPoisonNewSession(t *testing.T) {
	started, finish := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(started)
			<-finish
		}
		fmt.Fprint(w, `[{"id":101,"name":"创新港一号巨构羽毛球场","advancenum":3}]`)
	}))
	defer server.Close()
	mgr := session.NewManager(t.TempDir())
	c := NewClient(mgr, nil, server.URL)
	result := make(chan error, 1)
	go func() { _, err := c.FetchVenues(context.Background()); result <- err }()
	<-started
	mgr.BumpEpoch()
	close(finish)
	if err := <-result; !errors.Is(err, ErrAuthExpired) {
		t.Fatalf("old session response accepted: %v", err)
	}
	limit, err := c.EnsureBookingLimitForVenue(context.Background(), 101, "创新港一号巨构羽毛球场")
	if err != nil || limit != 3 || calls.Load() != 2 {
		t.Fatalf("replacement session was poisoned: cap=%d err=%v requests=%d", limit, err, calls.Load())
	}
}

func TestMetadataObservedIdentityPersistsWithoutPositiveLimit(t *testing.T) {
	var changed atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if changed.Load() {
			fmt.Fprint(w, `[{"id":101,"name":"创新港一号巨构羽毛球场","advancenum":0}]`)
			return
		}
		fmt.Fprint(w, `[{"id":101,"name":"创新港气膜馆羽毛球场","advancenum":3}]`)
	}))
	defer server.Close()
	dir := t.TempDir()
	makeClient := func() *Client {
		c := NewClient(session.NewManager(t.TempDir()), nil, server.URL)
		if err := c.EnableMetadataCache(dir); err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := makeClient()
	if _, err := c.FetchVenues(context.Background()); err != nil {
		t.Fatal(err)
	}
	changed.Store(true)
	if _, err := c.FetchVenues(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, client := range []*Client{c, makeClient()} {
		info, err := client.FetchBookingLimitForVenue(context.Background(), 101, "创新港气膜馆羽毛球场")
		if err != nil || !info.IdentityConflict || info.Limit != 0 {
			t.Fatalf("new API identity lost; old cap revived: %+v %v", info, err)
		}
		current, err := client.FetchBookingLimitForVenue(context.Background(), 101, "创新港一号巨构羽毛球场")
		if err != nil || current.IdentityConflict || current.Limit != 0 || current.Source != "unknown" {
			t.Fatalf("current API identity must ignore the incompatible cached cap: %+v %v", current, err)
		}
		limit, err := client.EnsureBookingLimitForVenue(context.Background(), 101, "创新港一号巨构羽毛球场")
		if err != nil || limit != 1 {
			t.Fatalf("reselected current venue did not receive conservative cap: %d %v", limit, err)
		}
	}
}

func TestMetadataRateErrorExpiresBeforeDirectoryRetry(t *testing.T) {
	var limited atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if limited.Load() {
			w.Header().Set("Retry-After", "3")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		fmt.Fprint(w, `[{"id":101,"name":"创新港一号巨构羽毛球场","advancenum":3}]`)
	}))
	defer server.Close()
	c := NewClient(session.NewManager(t.TempDir()), nil, server.URL)
	if _, err := c.FetchVenues(context.Background()); err != nil {
		t.Fatal(err)
	}
	limited.Store(true)
	if _, err := c.FetchVenues(context.Background()); err == nil {
		t.Fatal("missing original frequency error")
	}
	// Simulate expiry of the shared cooldown and short booking-limit retry;
	// background catalogue maintenance remains deferred for five minutes.
	c.queryBudget.mu.Lock()
	c.queryBudget.cooldownUntil = time.Now().Add(-time.Second)
	c.queryBudget.mu.Unlock()
	c.bookingLimitsRetryAt = time.Now().Add(-time.Second)
	limited.Store(false)
	c.SetMetadataRefreshAllowed(func() bool { return false })
	limit, err := c.EnsureBookingLimitForVenue(context.Background(), 101, "创新港一号巨构羽毛球场")
	if err != nil || limit != 3 {
		t.Fatalf("old frequency error blocked cached cap after cooldown: cap=%d err=%v", limit, err)
	}
}

func TestMetadataNewLoginCallerDoesNotJoinOldEpochFlight(t *testing.T) {
	started, finish := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(started)
			<-finish
		}
		fmt.Fprint(w, `[{"id":101,"name":"创新港一号巨构羽毛球场","advancenum":3}]`)
	}))
	defer server.Close()
	mgr := session.NewManager(t.TempDir())
	c := NewClient(mgr, nil, server.URL)
	oldResult, newResult := make(chan error, 1), make(chan error, 1)
	go func() { _, err := c.FetchVenues(context.Background()); oldResult <- err }()
	<-started
	epoch := mgr.BumpEpoch()
	go func() { _, err := c.FetchVenues(context.Background()); newResult <- err }()
	deadline := time.Now().Add(time.Second)
	for {
		c.bookingLimitsMu.Lock()
		entered := c.bookingLimitsEpoch == epoch
		c.bookingLimitsMu.Unlock()
		if entered {
			break
		}
		if time.Now().After(deadline) {
			close(finish)
			t.Fatal("new caller did not enter")
		}
		time.Sleep(time.Millisecond)
	}
	close(finish)
	if err := <-oldResult; !errors.Is(err, ErrAuthExpired) {
		t.Fatalf("unexpected old flight: %v", err)
	}
	if err := <-newResult; err != nil {
		t.Fatalf("new logged-in caller inherited previous login invalidation: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("new session did not receive its own request: %d", calls.Load())
	}
}
