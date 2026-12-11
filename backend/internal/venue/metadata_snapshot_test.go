package venue

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"xjtu-venue-genius/internal/session"
)

const snapshot101Name = "创新港一号巨构羽毛球场"
const snapshotObservedAt = "2026-12-11T10:09:09.4655249+08:00"
const snapshotSourceURL = "http://202.117.17.144:8080/web/product/productData.html?page=1&rows=50&merccode=100001&remark=defaultProList"

type metadataTransport func(*http.Request) (*http.Response, error)

func (f metadataTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func metadataOfflineClient(t *testing.T, origin string) *Client {
	t.Helper()
	mgr := session.NewManager(t.TempDir())
	mgr.Client().SetTransport(metadataTransport(func(r *http.Request) (*http.Response, error) {
		t.Errorf("unexpected request: %s", r.URL)
		return nil, fmt.Errorf("unexpected request")
	}))
	c := NewClient(mgr, nil, origin)
	c.SetMetadataRefreshAllowed(func() bool { return false })
	return c
}

func TestMetadataSnapshotBootstrapsOfflineCapWithOriginalProvenance(t *testing.T) {
	dir := t.TempDir()
	observedAt, err := time.Parse(time.RFC3339Nano, snapshotObservedAt)
	if err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		c := metadataOfflineClient(t, session.VenueBaseURL)
		if err := c.EnableMetadataCache(dir); err != nil {
			t.Fatal(err)
		}
		info, err := c.FetchBookingLimitForVenue(context.Background(), 101, snapshot101Name)
		if err != nil || info.Limit != 2 || info.Source != "cached_live" || info.IdentityConflict || !info.UpdatedAt.Equal(observedAt) {
			t.Fatalf("offline cap after restart %d: %+v, %v", attempt, info, err)
		}
		encoded, err := json.Marshal(info)
		if err != nil {
			t.Fatal(err)
		}
		var publicInfo map[string]any
		if err := json.Unmarshal(encoded, &publicInfo); err != nil {
			t.Fatal(err)
		}
		if publicInfo["sourceUrl"] != snapshotSourceURL {
			t.Fatalf("lost original API source: %s", encoded)
		}
		oldIdentity, err := c.FetchBookingLimitForVenue(context.Background(), 101, "创新港气膜馆羽毛球场")
		if err != nil || !oldIdentity.IdentityConflict || oldIdentity.Limit != 0 {
			t.Fatalf("snapshot revived historical ID identity: %+v, %v", oldIdentity, err)
		}
		if !c.metadataNextRefresh.IsZero() {
			t.Fatal("snapshot deferred the first live refresh")
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, "venue-metadata.json"))
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Entries []struct {
			VenueID   int       `json:"venueId"`
			SourceURL string    `json:"sourceUrl"`
			UpdatedAt time.Time `json:"updatedAt"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Entries) != 24 {
		t.Fatalf("not all observed venues were persisted: %d", len(file.Entries))
	}
	for _, entry := range file.Entries {
		if entry.SourceURL != snapshotSourceURL || !entry.UpdatedAt.Equal(observedAt) {
			t.Fatalf("lost persisted observation provenance: %+v", entry)
		}
	}
}

func TestMetadataSnapshotRequiresExplicitEnableAndMatchingOrigin(t *testing.T) {
	for _, tc := range []struct {
		name   string
		origin string
		enable bool
	}{
		{"not enabled", session.VenueBaseURL, false},
		{"other origin", "http://other.invalid", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := metadataOfflineClient(t, tc.origin)
			if tc.enable {
				if err := c.EnableMetadataCache(t.TempDir()); err != nil {
					t.Fatal(err)
				}
			}
			info, err := c.FetchBookingLimitForVenue(context.Background(), 101, snapshot101Name)
			if err != nil || info.Limit != 0 || info.Source != "unknown" {
				t.Fatalf("snapshot escaped its explicit origin scope: %+v, %v", info, err)
			}
		})
	}
}

func TestMetadataSnapshotMergesWithoutRevivingConflictingLocalIdentity(t *testing.T) {
	observedAt, _ := time.Parse(time.RFC3339Nano, snapshotObservedAt)
	for _, tc := range []struct {
		name          string
		entryName     string
		observedName  string
		updatedAt     time.Time
		wantLimit     int
		wantUpdatedAt time.Time
	}{
		{"newer local wins", snapshot101Name, snapshot101Name, observedAt.Add(time.Second), 4, observedAt.Add(time.Second)},
		{"newer matching snapshot wins", snapshot101Name, snapshot101Name, observedAt.Add(-time.Hour), 2, observedAt},
		{"conflicting old entry blocks snapshot", "新羽毛球馆", "", observedAt.Add(-time.Hour), 4, observedAt.Add(-time.Hour)},
		{"new identity without a limit blocks snapshot", "", "新羽毛球馆", observedAt.Add(time.Second), 0, time.Time{}},
		{"new observed identity blocks old snapshot", snapshot101Name, "新羽毛球馆", observedAt.Add(-time.Hour), 0, time.Time{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			nextRefresh := time.Now().Add(5 * time.Minute)
			file := metadataFile{
				Version: 1, Origin: session.VenueBaseURL, NextRefresh: nextRefresh,
				ObservedNames: map[int]string{},
				Entries:       []metadataEntry{{VenueID: 999, VenueName: "本地新增场馆", Limit: 7, UpdatedAt: observedAt}},
			}
			if tc.entryName != "" {
				file.Entries = append(file.Entries, metadataEntry{VenueID: 101, VenueName: tc.entryName, Limit: 4, UpdatedAt: tc.updatedAt})
			}
			if tc.observedName != "" {
				file.ObservedNames[101] = tc.observedName
			}
			raw, err := json.Marshal(file)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "venue-metadata.json"), raw, 0600); err != nil {
				t.Fatal(err)
			}
			for restart := 0; restart < 2; restart++ {
				c := metadataOfflineClient(t, session.VenueBaseURL)
				if err := c.EnableMetadataCache(dir); err != nil {
					t.Fatal(err)
				}
				info, err := c.FetchBookingLimitForVenue(context.Background(), 101, "")
				if err != nil || info.Limit != tc.wantLimit || !info.UpdatedAt.Equal(tc.wantUpdatedAt) {
					t.Fatalf("local identity precedence after restart %d: %+v, %v", restart, info, err)
				}
				if c.BookingLimit(999) != 7 || !c.metadataNextRefresh.Equal(nextRefresh) {
					t.Fatal("snapshot erased unrelated local data or refresh deadline")
				}
			}
		})
	}
}

func TestMetadataSnapshotDoesNotPreventImmediateLiveRefresh(t *testing.T) {
	c := metadataOfflineClient(t, session.VenueBaseURL)
	dir := t.TempDir()
	if err := c.EnableMetadataCache(dir); err != nil {
		t.Fatal(err)
	}
	if c.BookingLimit(101) != 2 {
		t.Fatal("missing initial offline cap")
	}
	calls := 0
	c.mgr.Client().SetTransport(metadataTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != snapshotSourceURL {
			t.Errorf("wrong catalogue request: %s", r.URL)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`[{"id":101,"name":"创新港一号巨构羽毛球场","advancenum":4}]`)),
			Request:    r,
		}, nil
	}))
	c.SetMetadataRefreshAllowed(func() bool { return true })
	if err := c.RefreshMetadataIfDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	info, err := c.FetchBookingLimitForVenue(context.Background(), 101, snapshot101Name)
	if err != nil || calls != 1 || info.Limit != 4 || info.Source != "live" {
		t.Fatalf("snapshot suppressed or overrode live refresh: calls=%d, info=%+v, err=%v", calls, info, err)
	}
	const liveSourceURL = "http://202.117.17.144:8080/web/product/productData.html"
	if info.SourceURL != liveSourceURL {
		t.Fatalf("live refresh lost its API source: %+v", info)
	}
	restarted := metadataOfflineClient(t, session.VenueBaseURL)
	if err := restarted.EnableMetadataCache(dir); err != nil {
		t.Fatal(err)
	}
	cached, err := restarted.FetchBookingLimitForVenue(context.Background(), 101, snapshot101Name)
	if err != nil || cached.Limit != 4 || cached.Source != "cached_live" || cached.SourceURL != liveSourceURL || !cached.UpdatedAt.Equal(info.UpdatedAt) {
		t.Fatalf("restart lost live observation or its provenance: %+v, %v", cached, err)
	}
}

func TestMetadataSnapshotRejectsUnverifiedObservation(t *testing.T) {
	now := time.Date(2026, 12, 11, 3, 0, 0, 0, time.UTC)
	valid := `{"observedAt":"2026-12-11T10:09:09.4655249+08:00","source":"` + snapshotSourceURL + `","status":200,"rows":[{"id":"101","name":"创新港一号巨构羽毛球场","advancenum":2}]}`
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"future time", strings.Replace(valid, snapshotObservedAt, "2026-12-11T03:00:00.000000001Z", 1)},
		{"missing time", strings.Replace(valid, `"observedAt":"`+snapshotObservedAt+`",`, "", 1)},
		{"malformed time", strings.Replace(valid, snapshotObservedAt, "invalid", 1)},
		{"rate limited", strings.Replace(valid, `"status":200`, `"status":429`, 1)},
		{"redirect", strings.Replace(valid, `"status":200`, `"status":302`, 1)},
		{"missing status", strings.Replace(valid, `"status":200,`, "", 1)},
		{"other origin", strings.Replace(valid, "202.117.17.144", "other.invalid", 1)},
		{"wrong endpoint", strings.Replace(valid, "/product/productData.html", "/login.html", 1)},
		{"source credentials", strings.Replace(valid, "http://202.", "http://user@202.", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entries, _ := loadMetadataSnapshot([]byte(tc.raw), session.VenueBaseURL, now)
			if len(entries) != 0 {
				t.Fatalf("unverified observation accepted: %+v", entries)
			}
		})
	}
}

func TestMetadataSnapshotSkipsInvalidRowsWithoutDroppingValidObservation(t *testing.T) {
	raw := `{"observedAt":"2026-12-11T10:09:09.4655249+08:00","source":"` + snapshotSourceURL + `","status":200,"rows":[
		{"id":"901","name":"有效场馆","advancenum":2},
		{"id":"0","name":"无效ID","advancenum":2},
		{"id":-1,"name":"无效ID","advancenum":2},
		{"id":1.5,"name":"无效ID","advancenum":2},
		{"id":"1.5","name":"无效ID","advancenum":2},
		{"id":"902","name":" ","advancenum":2},
		{"id":"903","name":null,"advancenum":2},
		{"id":"904","name":"无效上限","advancenum":0},
		{"id":"905","name":"无效上限","advancenum":-1},
		{"id":"906","name":"无效上限","advancenum":1.5},
		{"id":"907","name":"无效上限","advancenum":null},
		{"id":"908","name":"无效上限","advancenum":"2.5"},
		true,
		null
	]}`
	entries, err := loadMetadataSnapshot([]byte(raw), session.VenueBaseURL, time.Date(2026, 12, 11, 3, 0, 0, 0, time.UTC))
	if err != nil || len(entries) != 1 || entries[0].VenueID != 901 || entries[0].Limit != 2 {
		t.Fatalf("invalid rows polluted or erased valid snapshot data: %+v, %v", entries, err)
	}
}

func TestMetadataSnapshotDoesNotTreatFutureLocalValueAsNewerObservation(t *testing.T) {
	dir := t.TempDir()
	file := metadataFile{Version: 1, Origin: session.VenueBaseURL, Entries: []metadataEntry{
		{VenueID: 101, VenueName: snapshot101Name, Limit: 999, UpdatedAt: time.Now().Add(30 * time.Second)},
	}}
	raw, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "venue-metadata.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	c := metadataOfflineClient(t, session.VenueBaseURL)
	if err := c.EnableMetadataCache(dir); err != nil {
		t.Fatal(err)
	}
	info, err := c.FetchBookingLimitForVenue(context.Background(), 101, snapshot101Name)
	if err != nil || info.Limit != 2 || info.Source != "cached_live" {
		t.Fatalf("future local observation overrode verified snapshot: %+v, %v", info, err)
	}
}
