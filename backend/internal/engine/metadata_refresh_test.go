package engine

import (
	"testing"
	"time"

	"xjtu-venue-genius/internal/config"
)

func TestMetadataRefreshAvoidsBookingAndSprintProtection(t *testing.T) {
	now := time.Date(2026, 12, 10, 8, 38, 0, 0, config.BeijingLoc)
	e, store, _, _ := newTestEngine(t, newFakeAPI(), func() time.Time { return now })
	if !e.MetadataRefreshAllowed() {
		t.Fatal("idle refresh rejected")
	}
	e.pendingReserved = true
	if e.MetadataRefreshAllowed() {
		t.Fatal("refresh allowed during reserved submission")
	}
	e.pendingReserved = false
	e.state = StateSubmitting
	if e.MetadataRefreshAllowed() {
		t.Fatal("refresh allowed during submission")
	}
	e.state = StateIdle
	_, err := store.UpsertRule(config.WatchRule{Enabled: true, VenueID: 42, Mode: "sprint", DateMode: "fixed", FixedDate: "2026-12-11", TimeSlots: []string{"18:00-19:00"}, SprintConfig: &config.SprintConfig{ReleaseDate: "2026-12-10", ReleaseTime: "08:40:00", BurstSeconds: 60}})
	if err != nil {
		t.Fatal(err)
	}
	e.running = true
	if !e.MetadataRefreshAllowed() {
		t.Fatal("early prewarm refresh rejected")
	}
	now = time.Date(2026, 12, 10, 8, 39, 25, 0, config.BeijingLoc)
	if e.MetadataRefreshAllowed() {
		t.Fatal("request could cross into protected window")
	}
	now = time.Date(2026, 12, 10, 8, 40, 1, 0, config.BeijingLoc)
	if e.MetadataRefreshAllowed() {
		t.Fatal("refresh allowed during sprint")
	}
	now = time.Date(2026, 12, 10, 8, 42, 0, 0, config.BeijingLoc)
	if !e.MetadataRefreshAllowed() {
		t.Fatal("refresh did not resume after sprint")
	}
}
