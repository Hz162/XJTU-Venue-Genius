package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"xjtu-venue-genius/internal/session"
	"xjtu-venue-genius/internal/venue"
)

func TestBookingLimitEndpointSurvivesUnavailableCatalogue(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html><title>未到可预订时间</title></html>`)
	}))
	defer upstream.Close()
	client := venue.NewClient(session.NewManager(t.TempDir()), nil, upstream.URL)
	router := NewRouter(RouterDeps{Venue: client})
	for _, tc := range []struct {
		id, limit int
		source string
	}{{42, 4, "v1_manual"}, {99999, 0, "unknown"}} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/venues/%d/booking-limit", tc.id), nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("metadata unavailable: status=%d body=%s", rec.Code, rec.Body)
		}
		var info venue.BookingLimitInfo
		if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil || info.VenueID != tc.id || info.Limit != tc.limit || info.Source != tc.source || info.Notice != "未到可预订时间" {
			t.Fatalf("wrong fallback metadata: %+v %v", info, err)
		}
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/venues/", nil))
	var notice map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &notice)
	if notice["ok"] != false || notice["notice"] != "未到可预订时间" {
		t.Fatalf("whole catalogue failure must remain visible: %s", rec.Body)
	}
}

func TestBookingLimitEndpointPreservesRateLimit(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "12")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer upstream.Close()
	client := venue.NewClient(session.NewManager(t.TempDir()), nil, upstream.URL)
	router := NewRouter(RouterDeps{Venue: client})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/venues/42/booking-limit", nil))
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "12" {
		t.Fatalf("rate limit must be preserved: status=%d headers=%v body=%s", rec.Code, rec.Header(), rec.Body)
	}
}
