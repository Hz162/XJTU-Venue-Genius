package matcher

import (
	"testing"
	"xjtu-venue-genius/internal/config"
	"xjtu-venue-genius/internal/venue"
)

func TestExplicitGoalWithoutCourtOptInKeepsConfirmedCourt(t *testing.T) {
	for _, mode := range []string{"", "prefer_same", "invalid"} {
		t.Run(mode, func(t *testing.T) {
			r := allGoal()
			r.CourtPolicy.SameCourtMode = mode
			r.Progress = &config.RuleProgress{TargetDate: "2026-12-05", State: "partial", Orders: []config.RuleOrder{{Court: "1号场", State: "confirmed", SlotKeys: []string{"18:00-19:00"}}}}
			if c := MatchRule(r, "2026-12-05", threeSlots("2号场"), goalNow(), nil, 8); len(c) != 0 {
				t.Fatalf("missing explicit permission switched court: %+v", c)
			}
		})
	}
}

func TestAllowedCourtChangePrefersLastConfirmedCourtBeforeTime(t *testing.T) {
	r := allGoal()
	r.CourtPolicy.SameCourtMode = "allow_split"
	r.CourtPolicy.PreferredCourts = []string{"1号场", "2号场"}
	r.Progress = &config.RuleProgress{TargetDate: "2026-12-05", State: "partial", Orders: []config.RuleOrder{
		{Court: "1号场", State: "confirmed", SlotKeys: []string{"17:00-18:00"}},
		{Court: "2号场", State: "confirmed", SlotKeys: []string{"18:00-19:00"}},
		{Court: "1号场", State: "cancelled", SlotKeys: []string{"19:00-20:00"}},
	}}
	slots := []venue.AreaSlot{
		slot(1, 101, "1号场", "19:01-20:00", 20, 1),
		slot(2, 102, "场地2", "20:01-21:00", 20, 1),
	}
	c := MatchRule(r, "2026-12-05", slots, goalNow(), nil, 1)
	if len(c) != 2 || c[0].Slots[0].AreaName != "场地2" {
		t.Fatalf("equal coverage should continue last confirmed court: %+v", c)
	}
	// Court continuity must never broaden the permitted scope.
	r.CourtPolicy.PreferredCourts = []string{"1号场"}
	r.CourtPolicy.FallbackScope = "selected"
	c = MatchRule(r, "2026-12-05", slots, goalNow(), nil, 1)
	if len(c) != 1 || c[0].Slots[0].AreaName != "1号场" {
		t.Fatalf("court continuity bypassed selected-only scope: %+v", c)
	}
}

func TestAllowedCourtChangeStillPrefersLargerRemainingGroup(t *testing.T) {
	r := allGoal()
	r.CourtPolicy.SameCourtMode = "allow_split"
	r.Progress = &config.RuleProgress{TargetDate: "2026-12-05", State: "partial", Orders: []config.RuleOrder{{Court: "2号场", State: "confirmed", SlotKeys: []string{"18:00-19:00"}}}}
	slots := append(threeSlots("1号场"), threeSlots("2号场")[1])
	c := MatchRule(r, "2026-12-05", slots, goalNow(), nil, 2)
	if len(c) == 0 || len(c[0].Slots) != 2 || c[0].Slots[0].AreaName != "1号场" {
		t.Fatalf("court continuity reduced achievable group: %+v", c)
	}
}

func TestExplicitGoalRanksChronologicallyInsteadOfClickOrder(t *testing.T) {
	r := allGoal()
	r.BookingGoal = "any"
	r.ConsecutiveHours, r.MinConsecutiveSlots = 1, 1
	r.TimeSlots = []string{"20:01-21:00", "18:01-19:00", "19:01-20:00"}
	c := MatchRule(r, "2026-12-05", threeSlots("1号场"), goalNow(), nil, 2)
	if len(c) != 3 || c[0].Slots[0].TimeSlot != "18:01-19:00" || c[2].Slots[0].TimeSlot != "20:01-21:00" {
		t.Fatalf("explicit target followed click order: %+v", c)
	}
	r.BookingGoal = ""
	c = MatchRule(r, "2026-12-05", threeSlots("1号场"), goalNow(), nil, 2)
	if len(c) != 3 || c[0].Slots[0].TimeSlot != "20:01-21:00" {
		t.Fatalf("legacy time preference was discarded: %+v", c)
	}
}
