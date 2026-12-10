package venue

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"xjtu-venue-genius/internal/session"
)

func TestBookingLimitsUseV1ManualWhenCatalogueUnavailable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<html><title>未到可预订时间</title></html>`)
	}))
	defer server.Close()
	client := NewClient(session.NewManager(t.TempDir()), nil, server.URL)
	for _, tc := range []struct{ id, want int }{
		{41, 4}, {42, 4}, {43, 4}, {44, 3}, {121, 1}, {181, 1},
		{55, 2}, {56, 2}, {53, 1}, {301, 2}, {52, 2}, {54, 2},
		{321, 2}, {341, 2}, {50, 4}, {51, 2}, {361, 2}, {362, 2},
		{82, 2}, {101, 2}, {103, 2}, {104, 2}, {102, 2}, {105, 2},
	} {
		limit, err := client.EnsureBookingLimit(context.Background(), tc.id)
		if err != nil || limit != tc.want {
			t.Fatalf("venue %d: limit=%d err=%v, want v1 cap %d", tc.id, limit, err, tc.want)
		}
	}
}

func TestMissingAndInvalidLiveLimitsUseHistoricalCap(t *testing.T) {
	for _, raw := range []string{``, `,"advancenum":0`, `,"advancenum":-2`, `,"advancenum":"invalid"`, `,"advancenum":2.5`, `,"advancenum":true`} {
		t.Run(raw, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `[{"id":42,"name":"文体中心三楼羽毛球场地"%s}]`, raw)
			}))
			defer server.Close()
			client := NewClient(session.NewManager(t.TempDir()), nil, server.URL)
			venues, err := client.FetchVenues(context.Background())
			if err != nil || len(venues) != 1 || venues[0].AdvanceNum != 4 {
				t.Fatalf("invalid/missing live cap should use v1=4: %+v, %v", venues, err)
			}
		})
	}
}
