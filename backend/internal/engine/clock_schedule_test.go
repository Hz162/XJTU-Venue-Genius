package engine

import (
	"testing"
	"time"
	"xjtu-venue-genius/internal/config"
	"xjtu-venue-genius/internal/venue"
)

func TestHTTPClockEstimateCannotDelayLocalReleaseProbe(t *testing.T) {
	release := time.Date(2026, 12, 11, 8, 40, 0, 0, config.BeijingLoc)
	now := release.Add(-time.Minute)
	estimate := venue.ClockEstimate{Status: "valid", OffsetMs: -3000, UncertaintyMs: 1100, MeasuredAt: now}
	w := makeSprintWindow(release, config.SprintConfig{BurstSeconds: 60, ProbeLeadMs: 1000}, estimate, now, true)
	if !w.probeStart.Before(release) {
		t.Fatal("negative HTTP estimate delayed probing")
	}
	if !w.estimatedRelease.Equal(release.Add(3 * time.Second)) {
		t.Fatal("wrong offset direction")
	}
	if w.burstEnd.Before(release.Add(63 * time.Second)) {
		t.Fatal("window must cover both release predictions")
	}
	estimate.OffsetMs = 3000
	w = makeSprintWindow(release, config.SprintConfig{BurstSeconds: 60, ProbeLeadMs: 1000}, estimate, now, true)
	if !w.probeStart.Before(release.Add(-3 * time.Second)) {
		t.Fatal("positive offset should advance probe")
	}
	estimate.OffsetMs = 300000
	w = makeSprintWindow(release, config.SprintConfig{BurstSeconds: 60, ProbeLeadMs: 1000}, estimate, now, true)
	if w.probeStart.Before(release.Add(-8 * time.Second)) {
		t.Fatal("unbounded clock estimate")
	}
	estimate.OffsetMs = -3000
	estimate.MeasuredAt = now.Add(-time.Hour)
	w = makeSprintWindow(release, config.SprintConfig{BurstSeconds: 60, ProbeLeadMs: 1000}, estimate, now, true)
	if !w.estimatedRelease.IsZero() {
		t.Fatal("stale measurement used")
	}
	estimate.MeasuredAt = now
	w = makeSprintWindow(release, config.SprintConfig{BurstSeconds: 60, ProbeLeadMs: 1000}, estimate, now, false)
	if !w.estimatedRelease.IsZero() {
		t.Fatal("disabled calibration used")
	}
}

func TestClockReferenceNeverChangesEngineWallTimeAndFreezesWindow(t *testing.T) {
	now := time.Date(2026, 12, 11, 8, 39, 40, 0, config.BeijingLoc)
	e, _, _, _ := newTestEngine(t, newFakeAPI(), func() time.Time { return now })
	e.clockOffsetNs.Store(int64(-3 * time.Second))
	if !e.now().Equal(now) {
		t.Fatal("HTTP Date must not shift local scheduling clock")
	}
	r := config.WatchRule{ID: "r", Mode: "sprint", RelativeDays: 2, SprintConfig: &config.SprintConfig{ReleaseDate: "2026-12-11", ReleaseTime: "08:40:00", BurstSeconds: 60, ProbeLeadMs: 1000}}
	e.clockEstimate = venue.ClockEstimate{Status: "valid", OffsetMs: -3000, UncertaintyMs: 1000, MeasuredAt: now}
	e.mu.Lock()
	_, _, err := e.resolvePinnedSprintLocked(r, now)
	first := e.pinnedSprints[r.ID].window
	e.clockEstimate.OffsetMs = 3000
	_, _, err2 := e.resolvePinnedSprintLocked(r, now)
	second := e.pinnedSprints[r.ID].window
	e.mu.Unlock()
	if err != nil || err2 != nil {
		t.Fatal(err, err2)
	}
	if !first.probeStart.Equal(second.probeStart) {
		t.Fatal("protected sprint baseline changed")
	}
}
