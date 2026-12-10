package venue

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"xjtu-venue-genius/internal/auth"
	"xjtu-venue-genius/internal/session"
)

func TestBusinessSessionProbeDistinguishesExpiryFromUnavailable(t *testing.T) {
	cases := []struct {
		name            string
		status          int
		body            string
		wantErr         bool
		wantExpired     bool
		wantRateLimited bool
	}{
		{"empty orders", 200, `[]`, false, false, false},
		{"paged orders", 200, `{"rows":[],"total":0}`, false, false, false},
		{"null rows", 200, `{"rows":null,"total":0}`, false, false, false},
		{"login marker", 200, `USERNOTLOGINYET`, true, true, false},
		{"unauthorized", 401, `denied`, true, true, false},
		{"forbidden", 403, `denied`, true, true, false},
		{"rate limited", 429, `<a href="/web/login/pre.html">请求频繁</a>`, true, false, true},
		{"gateway failure", 503, `<a href="/web/login/pre.html">unavailable</a>`, true, false, false},
		{"rate limit page", 200, `<html>请求频繁</html>`, true, false, true},
		{"unexpected JSON", 200, `{"error":"busy"}`, true, false, false},
		{"empty body", 200, ``, true, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/web/yyuser/searchorder.html" || r.URL.Query().Get("rows") != "1" {
					t.Errorf("unexpected probe target: %s", r.URL)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			mgr := session.NewManager(t.TempDir())
			client := NewClient(mgr, auth.NewService(mgr, server.URL), server.URL)
			prober, ok := any(client).(interface{ ProbeBusinessSession(context.Context) error })
			if !ok {
				t.Fatal("venue client cannot probe the business session without triggering login")
			}
			err := prober.ProbeBusinessSession(context.Background())
			if (err != nil) != tc.wantErr || errors.Is(err, ErrAuthExpired) != tc.wantExpired || errors.Is(err, auth.ErrRateLimited) != tc.wantRateLimited {
				t.Fatalf("probe error = %v, expected error=%v expired=%v limited=%v", err, tc.wantErr, tc.wantExpired, tc.wantRateLimited)
			}
		})
	}
}

func TestBusinessSessionProbeSharesRateLimitCooldown(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()
	mgr := session.NewManager(t.TempDir())
	client := NewClient(mgr, nil, server.URL)
	err := client.ProbeBusinessSession(context.Background())
	var limited *RateLimitError
	if !errors.As(err, &limited) || limited.RetryAfter < 5*time.Second {
		t.Fatalf("probe lost shared Retry-After information: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err = client.FetchOrders(ctx, 1, 1)
	if !errors.Is(err, context.DeadlineExceeded) || requests.Load() != 1 {
		t.Fatalf("orders query bypassed probe cooldown: requests=%d error=%v", requests.Load(), err)
	}
}
