package engine

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"xjtu-venue-genius/internal/auth"
	"xjtu-venue-genius/internal/config"
	"xjtu-venue-genius/internal/vault"
	"xjtu-venue-genius/internal/venue"
)

type readinessAPI struct {
	*fakeVenueAPI
	probe func(context.Context) error
}

func (a *readinessAPI) ProbeBusinessSession(ctx context.Context) error { return a.probe(ctx) }

type readinessTransport func(*http.Request) (*http.Response, error)

func (f readinessTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestLateReadinessHasOwnDeadlineWhileEarlyProbeIsRunning(t *testing.T) {
	e, _, _, _ := newTestEngine(t, newFakeAPI(), time.Now)
	started := make(chan struct{})
	release := make(chan struct{})
	var probes atomic.Int32
	e.api = &readinessAPI{fakeVenueAPI: newFakeAPI(), probe: func(ctx context.Context) error {
		if probes.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
	earlyDone := make(chan struct{})
	defer func() { close(release); <-earlyDone }()
	go func() {
		defer close(earlyDone)
		e.checkSessionReady(context.Background(), config.WatchRule{ID: "r"}, "early")
	}()
	<-started
	lateCtx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); e.checkSessionReady(lateCtx, config.WatchRule{ID: "r"}, "late") }()
	select {
	case <-done:
	case <-time.After(250 * time.Millisecond):
		t.Fatal("late check blocked behind early flight past caller deadline")
	}
	e.mu.Lock()
	state := e.warmupStatus["r"]
	e.mu.Unlock()
	if state.State == "ready" {
		t.Fatal("early flight must not be relabelled late-ready")
	}
}

func TestLateReadinessReprobesAfterJoiningEarlyFlight(t *testing.T) {
	e, _, _, _ := newTestEngine(t, newFakeAPI(), time.Now)
	started := make(chan struct{})
	release := make(chan struct{})
	var probes atomic.Int32
	e.api = &readinessAPI{fakeVenueAPI: newFakeAPI(), probe: func(ctx context.Context) error {
		if probes.Add(1) == 1 {
			close(started)
			<-release
		}
		return nil
	}}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); e.checkSessionReady(context.Background(), config.WatchRule{ID: "r"}, "early") }()
	<-started
	go func() { defer wg.Done(); e.checkSessionReady(context.Background(), config.WatchRule{ID: "r"}, "late") }()
	close(release)
	wg.Wait()
	if probes.Load() != 2 {
		t.Fatalf("late stage needs its own business check, got %d probes", probes.Load())
	}
	if state := e.warmupStatus["r"]; state.State != "ready" || state.Stage != "late" {
		t.Fatalf("readiness=%+v", state)
	}
}

func readinessResponse(r *http.Request, body string) *http.Response {
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: r}
}

func TestSessionReadinessDoesNotConfuseUnavailableWithExpiry(t *testing.T) {
	for _, probeErr := range []error{errors.New("network unavailable"), auth.ErrRateLimited, context.DeadlineExceeded} {
		t.Run(probeErr.Error(), func(t *testing.T) {
			eng, _, mgr, bc := newTestEngine(t, newFakeAPI(), time.Now)
			mgr.SetLoggedIn(true)
			mgr.Client().SetTransport(readinessTransport(func(r *http.Request) (*http.Response, error) {
				t.Errorf("non-auth failure started login request: %s", r.URL)
				return nil, errors.New("unexpected login")
			}))
			eng.api = &readinessAPI{fakeVenueAPI: newFakeAPI(), probe: func(context.Context) error { return probeErr }}
			ch, unsub := bc.Subscribe()
			defer unsub()
			eng.checkSessionReady(context.Background(), config.WatchRule{ID: "r1"}, "early")
			if got := eng.warmupStatus["r1"]; got.State != "unavailable" || got.Stage != "early" || got.CheckedAt.IsZero() {
				t.Fatalf("readiness = %+v", got)
			}
			if !mgr.IsLoggedIn() {
				t.Fatal("unavailable probe cleared login state")
			}
			for len(ch) > 0 {
				if ev := <-ch; strings.HasPrefix(ev.Type, "auth_") {
					t.Fatalf("unexpected event %s", ev.Type)
				}
			}
		})
	}
}

func TestSessionReadinessReverifiesBusinessSessionAfterSilentLogin(t *testing.T) {
	for _, businessRecovered := range []bool{false, true} {
		t.Run(map[bool]string{false: "still expired", true: "restored"}[businessRecovered], func(t *testing.T) {
			eng, _, mgr, _ := newTestEngine(t, newFakeAPI(), time.Now)
			// Existing auth sees a logged-in landing page; readiness must still
			// recheck the authenticated business endpoint before announcing ready.
			mgr.Client().SetTransport(readinessTransport(func(r *http.Request) (*http.Response, error) {
				return readinessResponse(r, `<input id="userno" value="test-user">`), nil
			}))
			var probes atomic.Int32
			eng.api = &readinessAPI{fakeVenueAPI: newFakeAPI(), probe: func(context.Context) error {
				if probes.Add(1) > 1 && businessRecovered {
					return nil
				}
				return venue.ErrAuthExpired
			}}
			eng.checkSessionReady(context.Background(), config.WatchRule{ID: "r1"}, "late")
			want := "failed"
			if businessRecovered {
				want = "ready"
			}
			if got := eng.warmupStatus["r1"].State; got != want {
				t.Fatalf("readiness = %s, want %s", got, want)
			}
			if probes.Load() != 2 {
				t.Fatalf("expected business recheck, probes=%d", probes.Load())
			}
		})
	}
}

func TestSessionReadinessRestoresVaultAndPublishesMFA(t *testing.T) {
	eng, _, mgr, bc := newTestEngine(t, newFakeAPI(), time.Now)
	vs := vault.NewStore(t.TempDir())
	if err := vs.SaveAuth("test-user", "test-password"); err != nil {
		t.Fatal(err)
	}
	eng.SetVault(vs)
	eng.api = &readinessAPI{fakeVenueAPI: newFakeAPI(), probe: func(context.Context) error { return venue.ErrAuthExpired }}
	mgr.Client().SetTransport(readinessTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "org.xjtu.edu.cn" {
			return readinessResponse(r, `<title>Safety Verify</title><input name="secState" value="mfa-state"><input name="execution" value="exec"><input name="_eventId" value="submit">`), nil
		}
		return readinessResponse(r, `<input id="userno" value="">`), nil
	}))
	ch, unsub := bc.Subscribe()
	defer unsub()
	eng.checkSessionReady(context.Background(), config.WatchRule{ID: "r1"}, "early")
	if got := eng.warmupStatus["r1"].State; got != "manual_required" {
		t.Fatalf("readiness = %s", got)
	}
	if !mgr.HasMemoryPassword() {
		t.Fatal("vault credentials were not restored")
	}
	found := false
	for len(ch) > 0 {
		if ev := <-ch; ev.Type == "auth_mfa_required" {
			found = true
		}
	}
	if !found {
		t.Fatal("MFA challenge was not published")
	}
}

func TestSessionReadinessSharesConcurrentProbeAcrossRules(t *testing.T) {
	eng, _, _, _ := newTestEngine(t, newFakeAPI(), time.Now)
	started, release := make(chan struct{}), make(chan struct{})
	var probes atomic.Int32
	eng.api = &readinessAPI{fakeVenueAPI: newFakeAPI(), probe: func(ctx context.Context) error {
		if probes.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}}
	var wg sync.WaitGroup
	for _, ruleID := range []string{"r1", "r2"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			eng.checkSessionReady(context.Background(), config.WatchRule{ID: id}, "early")
		}(ruleID)
	}
	<-started
	deadline := time.Now().Add(time.Second)
	for {
		eng.mu.Lock()
		bothStarted := len(eng.warmupStatus) == 2
		eng.mu.Unlock()
		if bothStarted || time.Now().After(deadline) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	close(release)
	wg.Wait()
	if probes.Load() != 1 {
		t.Fatalf("parallel rules made %d probes", probes.Load())
	}
	for _, id := range []string{"r1", "r2"} {
		if got := eng.warmupStatus[id].State; got != "ready" {
			t.Fatalf("rule %s readiness = %s", id, got)
		}
	}
}

func TestSessionReadinessLateStageRechecksPreviousReady(t *testing.T) {
	eng, _, _, _ := newTestEngine(t, newFakeAPI(), time.Now)
	var probes atomic.Int32
	eng.api = &readinessAPI{fakeVenueAPI: newFakeAPI(), probe: func(context.Context) error {
		if probes.Add(1) == 1 {
			return nil
		}
		return auth.ErrRateLimited
	}}
	rule := config.WatchRule{ID: "r1"}
	eng.checkSessionReady(context.Background(), rule, "early")
	eng.checkSessionReady(context.Background(), rule, "late")
	if got := eng.warmupStatus[rule.ID]; got.State != "unavailable" || got.Stage != "late" {
		t.Fatalf("late probe reused earlier ready result: %+v", got)
	}
}

func TestSessionReadinessMissingCredentialsRequiresManualLogin(t *testing.T) {
	eng, _, mgr, _ := newTestEngine(t, newFakeAPI(), time.Now)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.running, eng.cancel = true, cancel
	eng.api = &readinessAPI{fakeVenueAPI: newFakeAPI(), probe: func(context.Context) error { return venue.ErrAuthExpired }}
	mgr.Client().SetTransport(readinessTransport(func(r *http.Request) (*http.Response, error) {
		return readinessResponse(r, `<input id="userno" value="">`), nil
	}))
	eng.checkSessionReady(ctx, config.WatchRule{ID: "r1"}, "early")
	if got := eng.warmupStatus["r1"].State; got != "manual_required" {
		t.Fatalf("readiness = %s", got)
	}
	if eng.Status().Running || ctx.Err() == nil {
		t.Fatal("manual login requirement must pause the engine while retaining readiness")
	}
}
