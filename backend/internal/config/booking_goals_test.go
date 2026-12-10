package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func goalRule() WatchRule {
	return WatchRule{ID: "goal", Name: "三段全部要", VenueID: 42, Enabled: true,
		BookingGoal: "all", AllowPartialBooking: true, DateMode: "relative", RelativeDays: 2,
		TimeSlots:   []string{"18:01-19:00", "19:01-20:00", "20:01-21:00"},
		CourtPolicy: CourtPolicy{SameCourtMode: "require_same", FallbackScope: "any"}}
}

func TestBookingGoalsNormalizeLegacyAndExplicitIntent(t *testing.T) {
	legacy, err := NormalizeRule(WatchRule{VenueID: 42, FulfillAllTimeSlots: true, ConsecutiveHours: 3,
		ConsecutiveFallback: "single", TimeSlots: []string{"18:00-19:00", "19:01-20:00", "20:01-21:00"},
		CourtPolicy: CourtPolicy{AllowAnyFallback: true}})
	if err != nil || legacy.BookingGoal != "all" || !legacy.AllowPartialBooking || legacy.CourtPolicy.FallbackScope != "any" {
		t.Fatalf("legacy all intent lost: %+v %v", legacy, err)
	}
	any, err := NormalizeRule(WatchRule{VenueID: 42, ConsecutiveHours: 3, ConsecutiveFallback: "single"})
	if err != nil || any.BookingGoal != "any" || any.MinConsecutiveSlots != 1 {
		t.Fatalf("legacy any fallback lost: %+v %v", any, err)
	}
	r := goalRule()
	r.TimeSlots = append(r.TimeSlots, "20:00-21:00")
	r.ConsecutiveHours = 1
	r.StopOnSuccess = false
	norm, err := NormalizeRule(r)
	if err != nil || len(norm.TimeSlots) != 3 || norm.ConsecutiveHours != 3 || !norm.StopOnSuccess || !norm.FulfillAllTimeSlots {
		t.Fatalf("explicit all must retain three unique demands, not an old group count: %+v %v", norm, err)
	}
}

func TestProgressedGoalAllowsEquivalentLabelsButRejectsChangedDemand(t *testing.T) {
	s, _ := Load(t.TempDir())
	r, err := s.UpsertRule(goalRule())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = s.SetRuleProgress(r.ID, &RuleProgress{TargetDate: "2026-12-12", State: "partial", Orders: []RuleOrder{{OrderID: "paid", State: "confirmed", SlotKeys: []string{"18:00-19:00"}, Court: "1号场"}}})
	r.Name = "改名保留进度"
	r.TimeSlots = []string{"20:00-21:00", "18:00-19:00", "19:00-20:00"}
	updated, err := s.UpsertRule(r)
	if err != nil || updated.Progress == nil || updated.Progress.Orders[0].OrderID != "paid" {
		t.Fatalf("equivalent labels rejected/lost progress: %+v %v", updated, err)
	}
	r.TimeSlots[0] = "21:01-22:00"
	if _, err = s.UpsertRule(r); err == nil {
		t.Fatal("changed demand accepted")
	}
}

func TestBookingGoalsRejectContradictoryIntent(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*WatchRule)
	}{
		{"no selected demand", func(r *WatchRule) { r.TimeSlots = nil }},
		{"invalid goal", func(r *WatchRule) { r.BookingGoal = "unknown" }},
		{"strict discontinuous order", func(r *WatchRule) {
			r.AllowPartialBooking = false
			r.TimeSlots = []string{"09:00-10:00", "18:00-19:00"}
		}},
		{"invalid slot", func(r *WatchRule) { r.TimeSlots = []string{"29:00-30:00"} }},
		{"unknown scope", func(r *WatchRule) { r.CourtPolicy.FallbackScope = "whatever" }},
		{"empty selected courts", func(r *WatchRule) { r.CourtPolicy.FallbackScope = "selected" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := goalRule()
			tc.change(&r)
			if _, err := NormalizeRule(r); err == nil {
				t.Fatal("expected invalid intent rejected")
			}
		})
	}
	for _, minSlots := range []int{-1, 4} {
		r := goalRule()
		r.BookingGoal = "any"
		r.ConsecutiveHours = 3
		r.MinConsecutiveSlots = minSlots
		if _, err := NormalizeRule(r); err == nil {
			t.Fatalf("invalid minimum %d accepted", minSlots)
		}
	}
	r := goalRule()
	r.BookingGoal = "any"
	r.ConsecutiveHours = 3
	r.MinConsecutiveSlots = 2
	r.FallbackAfter = "tomorrow"
	if _, err := NormalizeRule(r); err == nil {
		t.Fatal("invalid explicit fallback date accepted")
	}
}

func TestBookingProgressOwnedByStoreAndSurvivesReload(t *testing.T) {
	dir := t.TempDir()
	s, _ := Load(dir)
	r := goalRule()
	r.Progress = &RuleProgress{TargetDate: "2099-01-01", State: "completed"}
	r.FulfilledTimeSlots = []string{"18:00-19:00"}
	saved, err := s.UpsertRule(r)
	if err != nil || saved.Progress != nil || len(saved.FulfilledTimeSlots) != 0 {
		t.Fatalf("client progress must be ignored: %+v %v", saved, err)
	}
	p := &RuleProgress{TargetDate: "2026-12-12", LockedCourt: "1号场", State: "partial", Orders: []RuleOrder{{OrderID: "O1", SlotKeys: []string{"18:00-19:00"}, Court: "1号场", State: "confirmed", SubmittedAt: "2026-12-10T08:00:00+08:00"}}}
	updated, err := s.SetRuleProgress(saved.ID, p)
	if err != nil || len(updated.FulfilledTimeSlots) != 1 {
		t.Fatalf("record progress: %+v %v", updated, err)
	}
	p.Orders[0].SlotKeys[0] = "tampered"
	updated.Progress.Orders[0].SlotKeys[0] = "tampered again"
	if got := s.Get().Rules[0].Progress.Orders[0].SlotKeys[0]; got != "18:00-19:00" {
		t.Fatalf("mutable alias: %s", got)
	}
	if err := s.SetRuleEnabled(saved.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetRuleEnabled(saved.ID, true); err != nil {
		t.Fatal(err)
	}
	edit := saved
	edit.Name = "只改名称"
	edit.Progress = nil
	edit.FulfilledTimeSlots = nil
	if _, err := s.UpsertRule(edit); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := reloaded.Get().Rules[0]
	if got.Progress == nil || got.Progress.LockedCourt != "1号场" || len(got.FulfilledTimeSlots) != 1 {
		t.Fatalf("progress lost: %+v", got)
	}
	date, err := ResolveTargetDate(got, time.Date(2026, 12, 11, 23, 0, 0, 0, BeijingLoc))
	if err != nil || date != "2026-12-12" {
		t.Fatalf("relative target drifted: %s %v", date, err)
	}
	edit.TimeSlots = []string{"20:01-21:00"}
	if _, err := s.UpsertRule(edit); err == nil || !strings.Contains(err.Error(), "新建") {
		t.Fatalf("goal edit with existing progress must reject: %v", err)
	}
}

func TestBookingProgressCompletedCannotBeRestarted(t *testing.T) {
	s, _ := Load(t.TempDir())
	r, err := s.UpsertRule(goalRule())
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.SetRuleProgress(r.ID, &RuleProgress{TargetDate: "2026-12-12", State: "completed"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetRuleEnabled(r.ID, true); err == nil {
		t.Fatal("completed task reenabled")
	}
	if s.Get().Rules[0].Enabled {
		t.Fatal("completed task remains enabled")
	}
	r.Enabled = true
	if _, err := s.UpsertRule(r); err == nil {
		t.Fatal("update endpoint restarted completed task")
	}
}

func TestBookingProgressLegacyUndatedOccupancyPauses(t *testing.T) {
	dir := t.TempDir()
	raw := `{"rules":[{"id":"legacy","enabled":true,"venueId":42,"dateMode":"relative","relativeDays":2,"fulfillAllTimeSlots":true,"timeSlots":["18:00-19:00","19:00-20:00"],"fulfilledTimeSlots":["18:00-19:00"]}]}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	r := s.Get().Rules[0]
	if r.Enabled || r.Progress == nil || r.Progress.State != "awaiting_confirmation" {
		t.Fatalf("legacy occupancy must require reconciliation: %+v", r)
	}
	if _, err := ResolveTargetDate(r, time.Now()); err == nil {
		t.Fatal("undated occupancy silently reused a new target date")
	}
}
