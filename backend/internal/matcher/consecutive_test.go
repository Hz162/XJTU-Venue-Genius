package matcher

import (
	"fmt"
	"testing"
	"time"
	"xjtu-venue-genius/internal/config"
	"xjtu-venue-genius/internal/venue"
)

func TestIncompleteConsecutiveChainsDoNotDelayFallback(t *testing.T) {
	var slots []venue.AreaSlot
	for court := 1; court <= 12; court++ {
		for hour := 8; hour < 15; hour++ {
			slots = append(slots, slot(int64(court), int64(hour), fmt.Sprintf("%d号场", court), fmt.Sprintf("%02d:00-%02d:00", hour, hour+1), 10, 1))
		}
	}
	rule := config.WatchRule{ID: "r", VenueID: 42, ConsecutiveHours: 8, ConsecutiveFallback: "single", CourtPolicy: config.CourtPolicy{AllowAnyFallback: true, SameCourtMode: "prefer_same"}}
	started := time.Now()
	candidates := MatchRule(rule, "2026-12-05", slots, time.Date(2026, 12, 4, 0, 0, 0, 0, config.BeijingLoc), nil, 8)
	if len(candidates) != 336 || len(candidates[0].Slots) != 7 {
		t.Fatalf("expected all same-court groups of 1-7 slots, largest first, got %d", len(candidates))
	}
	if time.Since(started) > time.Second {
		t.Fatal("incomplete chains delayed fallback")
	}
}

func TestFulfillAllDoesNotCompleteWithUnbookedRemainder(t *testing.T) {
	rule := config.WatchRule{ConsecutiveHours: 3, FulfillAllTimeSlots: true, TimeSlots: []string{"18:00-19:00", "19:00-20:00", "20:00-21:00", "21:00-22:00"}, FulfilledTimeSlots: []string{"18:00-19:00", "19:00-20:00", "20:00-21:00"}}
	if !HasRemainingTimeDemand(rule) {
		t.Fatal("unbooked fourth slot must not count as completed")
	}
}

func TestConsecutiveActualSlotsAndFallback(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, config.BeijingLoc)
	slots := []venue.AreaSlot{slot(1, 101, "1号场", "18:00-18:30", 10, 1), slot(1, 102, "1号场", "18:30-19:00", 10, 1), slot(1, 103, "1号场", "19:01-20:00", 20, 1)}
	rule := config.WatchRule{ID: "chain", VenueID: 42, ConsecutiveHours: 3, CourtPolicy: config.CourtPolicy{SameCourtMode: "require_same", AllowAnyFallback: true}}
	got := MatchRule(rule, "2026-12-05", slots, now, nil, 4)
	if len(got) != 1 || len(got[0].Slots) != 3 || got[0].TotalPrice != 40 {
		t.Fatalf("wanted three actual slots, got %+v", got)
	}
	if got := MatchRule(rule, "2026-12-05", slots, now, nil, 2); len(got) != 0 {
		t.Fatal("must respect venue limit")
	}
	rule.ConsecutiveFallback = "single"
	got = MatchRule(rule, "2026-12-05", slots, now, nil, 4)
	if len(got) != 6 || len(got[0].Slots) != 3 || len(got[1].Slots) != 2 {
		t.Fatalf("full chain must precede shorter pairs and singles: %+v", got)
	}
	cooldown := map[string]time.Time{got[0].Key: now.Add(time.Minute)}
	got = MatchRule(rule, "2026-12-05", slots, now, cooldown, 4)
	if len(got) != 5 || len(got[0].Slots) != 2 {
		t.Fatalf("failed chain should fall back: %+v", got)
	}
	rule.TimeSlots = []string{"18:00-18:30", "18:30-19:00", "19:01-20:00"}
	rule.FulfillAllTimeSlots = true
	rule.FulfilledTimeSlots = []string{"18:00-18:30", "18:30-19:00"}
	if !HasRemainingTimeDemand(rule) {
		t.Fatal("fallback must continue remaining single")
	}
	got = MatchRule(rule, "2026-12-05", slots, now, nil, 4)
	if len(got) != 1 || got[0].Slots[0].StockID != 103 {
		t.Fatalf("must avoid rebooking fulfilled segments: %+v", got)
	}
}

func TestConsecutiveDoesNotJoinGapsOrCrossCourtsWhenRequired(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, config.BeijingLoc)
	rule := config.WatchRule{ID: "r", VenueID: 42, ConsecutiveHours: 3, CourtPolicy: config.CourtPolicy{SameCourtMode: "require_same", AllowAnyFallback: true}}
	slots := []venue.AreaSlot{slot(1, 1, "1号场", "08:00-10:00", 1, 1), slot(1, 2, "1号场", "10:01-12:00", 1, 1), slot(2, 3, "2号场", "12:01-14:00", 1, 1)}
	if len(MatchRule(rule, "2026-12-05", slots, now, nil, 3)) != 0 {
		t.Fatal("must require same court")
	}
	rule.CourtPolicy.SameCourtMode = "allow_split"
	if got := MatchRule(rule, "2026-12-05", slots, now, nil, 3); len(got) != 0 {
		t.Fatal("cross-court goal must not yield one illegal multi-court order")
	}
	slots[2].AreaName = "1号场"
	if got := MatchRule(rule, "2026-12-05", slots, now, nil, 3); len(got) != 1 || len(got[0].Slots) != 3 {
		t.Fatal("same-court multi-hour actual slots should join")
	}
	slots[2].TimeSlot = "14:00-16:00"
	if len(MatchRule(rule, "2026-12-05", slots, now, nil, 3)) != 0 {
		t.Fatal("must not bridge a gap")
	}
}
