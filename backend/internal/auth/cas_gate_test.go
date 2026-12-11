package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"xjtu-venue-genius/internal/session"
)

func TestCASGate_PacingSameFlowAndExponentialBackoff(t *testing.T) {
	now := time.Date(2026, 12, 12, 8, 0, 0, 0, time.UTC)
	var slept []time.Duration
	g := newCASGate()
	g.nowFn = func() time.Time { return now }
	g.sleepFn = func(_ context.Context, d time.Duration) error {
		slept = append(slept, d)
		now = now.Add(d)
		return nil
	}

	// 1) First POST runs immediately; sameFlow=true follow-up does not sleep.
	rel, err := g.Acquire(context.Background(), false)
	if err != nil {
		t.Fatalf("acquire 1: %v", err)
	}
	rel()
	rel, err = g.Acquire(context.Background(), true)
	if err != nil {
		t.Fatalf("acquire sameFlow: %v", err)
	}
	rel()
	if len(slept) != 0 {
		t.Fatalf("expected 0 sleeps within sameFlow, got %v", slept)
	}

	// 2) Next independent flow paces to 1s.
	now = now.Add(200 * time.Millisecond)
	rel, err = g.Acquire(context.Background(), false)
	if err != nil {
		t.Fatalf("acquire 2: %v", err)
	}
	rel()
	if len(slept) != 1 || slept[0] != 800*time.Millisecond {
		t.Fatalf("expected 800ms pacing, got %v", slept)
	}

	// 3) 3 consecutive failures trigger 30s backoff; 4th triggers 60s.
	g.RecordFailure()
	g.RecordFailure()
	g.RecordFailure()
	if _, err := g.Acquire(context.Background(), false); !errors.Is(err, ErrCASThrottled) {
		t.Fatalf("expected ErrCASThrottled after 3 failures, got %v", err)
	} else {
		var te *CASThrottledError
		if !errors.As(err, &te) || te.RetryAfter != 30*time.Second {
			t.Fatalf("expected 30s backoff, got %v", err)
		}
	}

	// Advancing past 30s allows retry, and RecordSuccess clears backoff & streak.
	now = now.Add(31 * time.Second)
	rel, err = g.Acquire(context.Background(), false)
	if err != nil {
		t.Fatalf("acquire after backoff: %v", err)
	}
	rel()
	g.RecordSuccess()
	g.RecordFailure()
	if _, err := g.Acquire(context.Background(), false); err != nil {
		t.Fatalf("single failure after reset must not immediately trigger 30s backoff: %v", err)
	}
}

func TestLoadOrCreateFingerprint_PersistsAcrossCalls(t *testing.T) {
	dir := t.TempDir()
	id1 := LoadOrCreateFingerprint(dir)
	if !isValidVisitorID(id1) {
		t.Fatalf("expected 32-hex visitor ID, got %q", id1)
	}
	raw, err := os.ReadFile(filepath.Join(dir, deviceIDFileName))
	if err != nil {
		t.Fatalf("expected persisted device_id file: %v", err)
	}
	if got := LoadOrCreateFingerprint(dir); got != id1 {
		t.Fatalf("fingerprint drifted: %q vs %q", got, id1)
	}
	// Custom persisted ID must be honored verbatim.
	custom := "0123456789abcdef0123456789abcdef"
	if err := os.WriteFile(filepath.Join(dir, deviceIDFileName), []byte(custom+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if got := LoadOrCreateFingerprint(dir); got != custom || string(raw) == "" {
		t.Fatalf("expected persisted custom ID %q, got %q", custom, got)
	}
}

func TestSilentRelogin_SkipsCASWhenVenueGatewayRateLimited(t *testing.T) {
	var casHits atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/web/index.html", "/web/yyuser/searchorder.html":
			// Real WhiteHorse plain-text HTTP 200 throttle response
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("请求频繁，稍后重试"))
		default:
			casHits.Add(1)
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer ts.Close()

	mgr := session.NewManager(t.TempDir())
	mgr.SetCredentials("2213000001", "secret")
	svc := NewService(mgr, ts.URL)
	svc.casBaseURL = ts.URL
	svc.oauthURL = ts.URL + "/oauth"

	err := svc.SilentRelogin(context.Background())
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("expected ErrRateLimited, got %v", err)
	}
	if casHits.Load() != 0 {
		t.Fatalf("WhiteHorse rate-limit must NEVER cascade into CAS login, got %d CAS hits", casHits.Load())
	}
}

func TestLogin_PreservesCookiesWhenOAuthLandingRateLimited(t *testing.T) {
	var oauthHits atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		oauthHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("请求频繁，稍后重试"))
	}))
	defer ts.Close()

	mgr := session.NewManager(t.TempDir())
	casU, _ := url.Parse(ts.URL + "/cas/login")
	mgr.Client().GetClient().Jar.SetCookies(casU, []*http.Cookie{{Name: "TGC", Value: "valid-tgc", Path: "/cas/"}})

	svc := NewService(mgr, ts.URL)
	svc.casBaseURL = ts.URL
	svc.oauthURL = ts.URL + "/oauth"

	err := svc.Login(context.Background(), "2213000001", "secret", "")
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("expected ErrRateLimited, got %v", err)
	}
	if oauthHits.Load() != 1 {
		t.Fatalf("expected single OAuth attempt without retry storm, got %d", oauthHits.Load())
	}
	if got := mgr.Client().GetClient().Jar.Cookies(casU); len(got) != 1 || got[0].Name != "TGC" {
		t.Fatalf("rate-limited OAuth landing must not wipe valid CAS TGC cookie, got %+v", got)
	}
}
