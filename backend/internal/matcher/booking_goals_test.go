package matcher

import (
	"testing"
	"time"
	"xjtu-venue-genius/internal/config"
	"xjtu-venue-genius/internal/venue"
)

func allGoal() config.WatchRule {
	return config.WatchRule{ID: "all", VenueID: 42, Priority: 1, BookingGoal: "all", AllowPartialBooking: true,
		TimeSlots:   []string{"18:01-19:00", "19:01-20:00", "20:01-21:00"},
		CourtPolicy: config.CourtPolicy{SameCourtMode: "require_same", FallbackScope: "any"}}
}
func goalNow() time.Time { return time.Date(2026, 12, 4, 10, 0, 0, 0, config.BeijingLoc) }
func threeSlots(court string) []venue.AreaSlot {
	return []venue.AreaSlot{slot(1, 101, court, "18:01-19:00", 20, 1), slot(2, 102, court, "19:01-20:00", 20, 1), slot(3, 103, court, "20:01-21:00", 20, 1)}
}

func TestAllGoalThreeRequiredPrefersWholeThenLargestLegalChunks(t *testing.T) {
	r := allGoal()
	r.ConsecutiveHours = 1
	slots := threeSlots("1号场")
	c := MatchRule(r, "2026-12-05", slots, goalNow(), nil, 8)
	if len(c) == 0 || len(c[0].Slots) != 3 {
		t.Fatalf("all three demand degraded to old count: %+v", c)
	}
	c = MatchRule(r, "2026-12-05", slots, goalNow(), nil, 2)
	if len(c) == 0 || len(c[0].Slots) != 2 {
		t.Fatalf("partial plan must use largest legal two-slot order: %+v", c)
	}
	for _, candidate := range c {
		if len(candidate.Slots) > 2 || !candidate.SameCourt {
			t.Fatalf("illegal order %+v", candidate)
		}
	}
	r.AllowPartialBooking = false
	if c := MatchRule(r, "2026-12-05", slots, goalNow(), nil, 2); len(c) != 0 {
		t.Fatal("strict all silently split over venue limit")
	}
}

func TestAllGoalPinsCourtAndDateAcrossPartialOrders(t *testing.T) {
	r := allGoal()
	r.Progress = &config.RuleProgress{TargetDate: "2026-12-05", LockedCourt: "1号场", State: "partial", Orders: []config.RuleOrder{{OrderID: "O1", Court: "1号场", State: "confirmed", SlotKeys: []string{"18:00-19:00"}}}}
	slots := append(threeSlots("场地1"), threeSlots("2号场")...)
	c := MatchRule(r, "2026-12-05", slots, goalNow(), nil, 8)
	if len(c) == 0 || len(c[0].Slots) != 2 {
		t.Fatalf("expected remaining pair: %+v", c)
	}
	for _, candidate := range c {
		for _, s := range candidate.Slots {
			if s.AreaName != "场地1" || NormalizeTimeSlotKey(s.TimeSlot) == "18:00-19:00" {
				t.Fatalf("rebook or switched court: %+v", s)
			}
		}
	}
	if c := MatchRule(r, "2026-12-06", slots, goalNow(), nil, 8); len(c) != 0 {
		t.Fatal("progress used for wrong target date")
	}
	r.CourtPolicy.SameCourtMode = "allow_split"
	if c := MatchRule(r, "2026-12-05", threeSlots("2号场"), goalNow(), nil, 8); len(c) == 0 || len(c[0].Slots) != 2 {
		t.Fatalf("explicit court change must allow remaining demand: %+v", c)
	}
}

func TestAllGoalCrossCourtUsesSeparateOrdersAndStrictModeWaits(t *testing.T) {
	r := allGoal()
	r.CourtPolicy.SameCourtMode = "allow_split"
	slots := threeSlots("1号场")
	slots[2].AreaName = "2号场"
	c := MatchRule(r, "2026-12-05", slots, goalNow(), nil, 8)
	if len(c) == 0 || len(c[0].Slots) != 2 {
		t.Fatalf("expected same-court pair first: %+v", c)
	}
	for _, candidate := range c {
		if !candidate.SameCourt {
			t.Fatalf("cross-court single order %+v", candidate)
		}
	}
	r.AllowPartialBooking = false
	if c := MatchRule(r, "2026-12-05", slots, goalNow(), nil, 8); len(c) != 0 {
		t.Fatal("strict goal submitted partial order")
	}
}

func TestAnyGoalMinimumAndFallbackTime(t *testing.T) {
	r := allGoal()
	r.BookingGoal = "any"
	r.ConsecutiveHours = 3
	r.MinConsecutiveSlots = 2
	r.FallbackAfter = "2026-12-04 10:00:01"
	slots := threeSlots("1号场")[:2]
	if c := MatchRule(r, "2026-12-05", slots, goalNow(), nil, 8); len(c) != 0 {
		t.Fatal("shortened before explicit fallback time")
	}
	c := MatchRule(r, "2026-12-05", slots, goalNow().Add(time.Second), nil, 8)
	if len(c) != 1 || len(c[0].Slots) != 2 {
		t.Fatalf("minimum fallback wrong: %+v", c)
	}
	c = MatchRule(r, "2026-12-05", threeSlots("1号场"), goalNow().Add(time.Second), nil, 8)
	if len(c) != 3 || len(c[0].Slots) != 3 {
		t.Fatalf("full must outrank two fallback pairs, never singles: %+v", c)
	}
}

func TestProgressBlocksFurtherCandidatesUntilResolved(t *testing.T) {
	for _, state := range []string{"awaiting_payment", "awaiting_confirmation", "completed", "completed_fallback", "expired"} {
		t.Run(state, func(t *testing.T) {
			r := allGoal()
			r.Progress = &config.RuleProgress{TargetDate: "2026-12-05", State: state}
			if c := MatchRule(r, "2026-12-05", threeSlots("1号场"), goalNow(), nil, 8); len(c) != 0 {
				t.Fatalf("blocked progress yielded %+v", c)
			}
		})
	}
}

func TestCourtScopeRestrictsFallbackInsteadOfJustRanking(t *testing.T) {
	r := allGoal()
	r.BookingGoal = "any"
	r.ConsecutiveHours = 1
	r.MinConsecutiveSlots = 1
	r.CourtPolicy = config.CourtPolicy{PreferredCourts: []string{"室内1号场"}, FallbackScope: "same_category"}
	slots := []venue.AreaSlot{slot(1, 101, "室内2号场", "18:01-19:00", 20, 1), slot(2, 101, "室外1号场", "18:01-19:00", 20, 1)}
	c := MatchRule(r, "2026-12-05", slots, goalNow(), nil, 8)
	if len(c) != 1 || c[0].Slots[0].AreaName != "室内2号场" {
		t.Fatalf("same-category scope leaked: %+v", c)
	}
	r.CourtPolicy.PreferredCourts = []string{"1号场"}
	if c := MatchRule(r, "2026-12-05", threeSlots("2号场"), goalNow(), nil, 8); len(c) != 0 {
		t.Fatal("unknown category must not be guessed from numeric name")
	}
}
