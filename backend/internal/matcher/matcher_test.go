package matcher

import (
	"testing"
	"time"

	"xjtu-venue-genius/internal/config"
	"xjtu-venue-genius/internal/venue"
)

func slot(id, stock int64, court, ts string, price float64, surplus int) venue.AreaSlot {
	return venue.AreaSlot{
		AreaDetailID: id,
		StockID:      stock,
		AreaName:     court,
		TimeSlot:     ts,
		Price:        price,
		Date:         "2026-12-05",
		AllCount:     1,
		Surplus:      surplus,
		ServiceID:    "42",
	}
}

func TestMatchRule_Consecutive2HoursPreferSameCourt(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, config.BeijingLoc)
	slots := []venue.AreaSlot{
		slot(1, 101, "3号场", "18:00-19:00", 20, 1),
		slot(2, 102, "3号场", "19:00-20:00", 20, 1),
		slot(3, 101, "4号场", "18:00-19:00", 20, 1),
		slot(4, 102, "5号场", "19:00-20:00", 20, 1),
	}
	rule := config.WatchRule{
		ID:               "r1",
		Name:             "羽毛球连订",
		Priority:         1,
		VenueID:          42,
		VenueName:        "思源羽毛球",
		TimeSlots:        []string{"18:00-19:00", "19:00-20:00"},
		ConsecutiveHours: 2,
		CourtPolicy: config.CourtPolicy{
			PreferredCourts:  []string{"4号场", "3号场"},
			AllowAnyFallback: true,
			SameCourtMode:    "prefer_same",
		},
	}

	cands := MatchRule(rule, "2026-12-05", slots, now, nil, 4)
	if len(cands) != 1 {
		t.Fatalf("expected only the legal same-court candidate, got %d", len(cands))
	}
	if !cands[0].SameCourt || cands[0].Slots[0].AreaName != "3号场" || cands[0].Slots[1].AreaName != "3号场" {
		t.Fatalf("expected same-court 3号场 first, got %+v", cands[0])
	}
	if cands[0].TotalPrice != 40 {
		t.Fatalf("expected totalPrice 40, got %v", cands[0].TotalPrice)
	}
}

func TestMatchRule_RequireSameCourtExcludesSplit(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, config.BeijingLoc)
	slots := []venue.AreaSlot{
		slot(3, 101, "4号场", "18:00-19:00", 20, 1),
		slot(4, 102, "5号场", "19:00-20:00", 20, 1),
	}
	rule := config.WatchRule{
		ID:               "r1",
		Priority:         1,
		VenueID:          42,
		TimeSlots:        []string{"18:00-19:00", "19:00-20:00"},
		ConsecutiveHours: 2,
		CourtPolicy: config.CourtPolicy{
			AllowAnyFallback: true,
			SameCourtMode:    "require_same",
		},
	}
	cands := MatchRule(rule, "2026-12-05", slots, now, nil, 4)
	if len(cands) != 0 {
		t.Fatalf("expected 0 candidates when require_same has only split courts, got %+v", cands)
	}
}

func TestMatchRule_PreferredCourtsNoFallback(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, config.BeijingLoc)
	slots := []venue.AreaSlot{
		slot(5, 101, "5号场", "18:00-19:00", 20, 1),
	}
	rule := config.WatchRule{
		ID:               "r1",
		Priority:         1,
		VenueID:          42,
		TimeSlots:        []string{"18:00-19:00"},
		ConsecutiveHours: 1,
		CourtPolicy: config.CourtPolicy{
			PreferredCourts:  []string{"3号场"},
			AllowAnyFallback: false,
			SameCourtMode:    "prefer_same",
		},
	}
	if cands := MatchRule(rule, "2026-12-05", slots, now, nil, 4); len(cands) != 0 {
		t.Fatalf("expected 0 candidates without fallback, got %+v", cands)
	}
}

func TestMatchRule_CourtlessVenueIgnoresCourtFilter(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, config.BeijingLoc)
	slots := []venue.AreaSlot{
		slot(1, 201, "预订", "18:00-19:00", 15, 10),
		slot(2, 202, "预订", "19:00-20:00", 15, 8),
	}
	rule := config.WatchRule{
		ID:               "r-swim",
		Priority:         1,
		VenueID:          99,
		TimeSlots:        []string{"18:00-19:00", "19:00-20:00"},
		ConsecutiveHours: 2,
		CourtPolicy: config.CourtPolicy{
			PreferredCourts:  []string{"3号场"},
			AllowAnyFallback: false,
			SameCourtMode:    "require_same",
		},
	}
	cands := MatchRule(rule, "2026-12-05", slots, now, nil, 4)
	if len(cands) != 1 || len(cands[0].Slots) != 2 {
		t.Fatalf("expected courtless venue to match 2 consecutive hours, got %+v", cands)
	}
}

func TestMatchRule_ExcludesEndedCooldownAndZeroSurplus(t *testing.T) {
	now := time.Date(2026, 12, 5, 19, 10, 0, 0, config.BeijingLoc)
	s1 := slot(1, 101, "3号场", "18:00-19:00", 20, 1)
	s2 := slot(2, 102, "3号场", "19:00-20:00", 20, 0)
	s3 := slot(3, 103, "3号场", "20:00-21:00", 20, 1)
	s4 := slot(4, 103, "4号场", "20:00-21:00", 20, 1)

	cooldown := map[string]time.Time{
		CandidateKey(42, "2026-12-05", []venue.AreaSlot{s3}): now.Add(20 * time.Second),
	}
	rule := config.WatchRule{
		ID:               "r1",
		Priority:         1,
		VenueID:          42,
		TimeSlots:        []string{"18:00-19:00", "19:00-20:00", "20:00-21:00"},
		ConsecutiveHours: 1,
		CourtPolicy:      config.CourtPolicy{AllowAnyFallback: true, SameCourtMode: "prefer_same"},
	}

	cands := MatchRule(rule, "2026-12-05", []venue.AreaSlot{s1, s2, s3, s4}, now, cooldown, 4)
	if len(cands) != 1 || cands[0].Slots[0].AreaName != "4号场" {
		t.Fatalf("expected only 4号场 valid, got %+v", cands)
	}
}

func TestRankCandidates_GlobalPriorityAcrossVenues(t *testing.T) {
	cLow := Candidate{RuleID: "rLow", Priority: 3, VenueID: 1, Date: "2026-12-05", Slots: []venue.AreaSlot{slot(1, 10, "1号场", "18:00-19:00", 20, 1)}}
	cHigh := Candidate{RuleID: "rHigh", Priority: 1, VenueID: 2, Date: "2026-12-05", Slots: []venue.AreaSlot{slot(2, 20, "8号场", "20:00-21:00", 20, 1)}}

	ranked := RankCandidates([]Candidate{cLow, cHigh}, map[string]config.WatchRule{
		"rLow":  {ID: "rLow", Priority: 3},
		"rHigh": {ID: "rHigh", Priority: 1},
	})
	if ranked[0].RuleID != "rHigh" {
		t.Fatalf("expected P1 rule first, got %+v", ranked[0])
	}
}

func TestMatchRule_RealServer01MinuteTimeSlotsAnd2HourConsecutive(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, config.BeijingLoc)
	// Real XJTU tennis/pickleball venues return 08:00-09:00, 09:01-10:00, 10:01-11:00
	slots := []venue.AreaSlot{
		slot(11, 301, "场地1", "08:00-09:00", 20, 1),
		slot(12, 302, "场地1", "09:01-10:00", 20, 1),
		slot(13, 303, "场地1", "10:01-11:00", 20, 1),
	}
	rule := config.WatchRule{
		ID:               "r-tennis",
		Priority:         1,
		VenueID:          301,
		TimeSlots:        []string{"09:00-10:00", "10:00-11:00", "08:00-09:00"},
		ConsecutiveHours: 2,
		CourtPolicy: config.CourtPolicy{
			PreferredCourts:  []string{"场地1"},
			AllowAnyFallback: false,
			SameCourtMode:    "require_same",
		},
	}

	cands := MatchRule(rule, "2026-12-05", slots, now, nil, 2)
	if len(cands) != 2 {
		t.Fatalf("expected 2 consecutive pairs (09:01+10:01 and 08:00+09:01), got %d: %+v", len(cands), cands)
	}
	if cands[0].Slots[0].TimeSlot != "09:01-10:00" || cands[0].Slots[1].TimeSlot != "10:01-11:00" {
		t.Fatalf("expected 09:01-10:00 + 10:01-11:00 ranked #1, got %+v", cands[0].Slots)
	}
}

func TestMatchRule_CourtNameCanonicalEquivalence(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, config.BeijingLoc)
	slots := []venue.AreaSlot{
		slot(21, 401, "场地1", "18:00-19:00", 20, 1),
		slot(22, 401, "场地2", "18:00-19:00", 20, 1),
	}
	rule := config.WatchRule{
		ID:               "r-canon",
		Priority:         1,
		VenueID:          301,
		TimeSlots:        []string{"18:00-19:00"},
		ConsecutiveHours: 1,
		CourtPolicy: config.CourtPolicy{
			PreferredCourts:  []string{"2号场", "1号场"},
			AllowAnyFallback: false,
			SameCourtMode:    "prefer_same",
		},
	}

	cands := MatchRule(rule, "2026-12-05", slots, now, nil, 2)
	if len(cands) != 2 {
		t.Fatalf("expected 2 canonical court matches, got %d", len(cands))
	}
	if cands[0].Slots[0].AreaName != "场地2" || cands[1].Slots[0].AreaName != "场地1" {
		t.Fatalf("expected 场地2 then 场地1 matching [2号场, 1号场], got %+v", cands)
	}
}

func TestMatchRule_SameTimeSameCategoryFallbackBeforeOtherTimes(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, config.BeijingLoc)
	slots := []venue.AreaSlot{
		slot(31, 501, "室内1号场", "18:00-19:00", 20, 0), // Preferred court is FULL at 18:00
		slot(32, 501, "室外1号场", "18:00-19:00", 20, 1), // Different category at 18:00
		slot(33, 501, "室内2号场", "18:00-19:00", 20, 1), // Same category ("室内") at 18:00!
		slot(34, 502, "室内1号场", "20:00-21:00", 20, 1), // Preferred court at secondary time 20:00
	}
	rule := config.WatchRule{
		ID:               "r-fallback",
		Priority:         1,
		VenueID:          41,
		TimeSlots:        []string{"18:00-19:00", "20:00-21:00"},
		ConsecutiveHours: 1,
		CourtPolicy: config.CourtPolicy{
			PreferredCourts:  []string{"室内1号场"},
			AllowAnyFallback: true,
			SameCourtMode:    "prefer_same",
		},
	}

	cands := MatchRule(rule, "2026-12-05", slots, now, nil, 4)
	if len(cands) != 3 {
		t.Fatalf("expected 3 available candidates, got %d", len(cands))
	}
	// Must grab same-time same-category ("18:00-19:00 室内2号场") first, then same-time other court ("18:00-19:00 室外1号场"), before 20:00-21:00!
	if cands[0].Slots[0].TimeSlot != "18:00-19:00" || cands[0].Slots[0].AreaName != "室内2号场" {
		t.Fatalf("expected 18:00-19:00 室内2号场 ranked #1, got %+v", cands[0].Slots[0])
	}
	if cands[1].Slots[0].TimeSlot != "18:00-19:00" || cands[1].Slots[0].AreaName != "室外1号场" {
		t.Fatalf("expected 18:00-19:00 室外1号场 ranked #2, got %+v", cands[1].Slots[0])
	}
}

func TestMatchRule_FulfillAllTimeSlotsSkipsCompletedAndTracksRemaining(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, config.BeijingLoc)
	slots := []venue.AreaSlot{
		slot(41, 601, "场地1", "09:01-10:00", 20, 1),
		slot(42, 601, "场地2", "09:01-10:00", 20, 1),
		slot(43, 602, "场地1", "14:00-15:00", 20, 1),
	}
	rule := config.WatchRule{
		ID:                  "r-multi-time",
		Priority:            1,
		VenueID:             301,
		TimeSlots:           []string{"09:00-10:00", "14:00-15:00"},
		ConsecutiveHours:    1,
		FulfillAllTimeSlots: true,
		FulfilledTimeSlots:  []string{"09:00-10:00"},
		CourtPolicy: config.CourtPolicy{
			PreferredCourts:  []string{"场地1"},
			AllowAnyFallback: true,
		},
	}

	if !HasRemainingTimeDemand(rule) {
		t.Fatal("expected HasRemainingTimeDemand=true when 14:00-15:00 is still unfulfilled")
	}
	cands := MatchRule(rule, "2026-12-05", slots, now, nil, 2)
	if len(cands) != 1 || cands[0].Slots[0].TimeSlot != "14:00-15:00" {
		t.Fatalf("expected only unfulfilled 14:00-15:00 candidate, got %+v", cands)
	}

	rule.FulfilledTimeSlots = []string{"09:00-10:00", "14:00-15:00"}
	if HasRemainingTimeDemand(rule) {
		t.Fatal("expected HasRemainingTimeDemand=false once all time slots are fulfilled")
	}
}
