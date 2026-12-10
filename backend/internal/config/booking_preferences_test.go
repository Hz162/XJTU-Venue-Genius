package config

import "testing"

func TestExplicitGoalRequiresCourtChangeOptIn(t *testing.T) {
	for _, tc := range []struct {
		name, goal, mode, want string
		partial                bool
	}{
		{"missing mode", "all", "", "require_same", true},
		{"ambiguous preference", "all", "prefer_same", "require_same", true},
		{"invalid mode", "all", "invalid", "require_same", true},
		{"explicit change", "all", "allow_split", "allow_split", true},
		{"strict order", "all", "allow_split", "require_same", false},
		{"single group", "any", "allow_split", "require_same", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := goalRule()
			r.BookingGoal, r.CourtPolicy.SameCourtMode = tc.goal, tc.mode
			r.AllowPartialBooking = tc.partial
			r.ConsecutiveHours = 2
			norm, err := NormalizeRule(r)
			if err != nil || norm.CourtPolicy.SameCourtMode != tc.want {
				t.Fatalf("court policy = %q, want %q, error %v", norm.CourtPolicy.SameCourtMode, tc.want, err)
			}
		})
	}
}

func TestLegacyPartialCourtPermissionSurvivesConversion(t *testing.T) {
	for _, tc := range []struct{ old, want string }{
		{"prefer_same", "allow_split"}, {"allow_split", "allow_split"}, {"require_same", "require_same"},
	} {
		t.Run(tc.old, func(t *testing.T) {
			r := goalRule()
			r.BookingGoal = ""
			r.FulfillAllTimeSlots = true
			r.ConsecutiveHours = 3
			r.ConsecutiveFallback = "single"
			r.CourtPolicy.SameCourtMode = tc.old
			norm, err := NormalizeRule(r)
			if err != nil || norm.CourtPolicy.SameCourtMode != tc.want {
				t.Fatalf("legacy permission lost: mode %q, error %v", norm.CourtPolicy.SameCourtMode, err)
			}
			again, err := NormalizeRule(norm)
			if err != nil || again.CourtPolicy.SameCourtMode != tc.want {
				t.Fatalf("converted explicit goal changed on save: mode %q, error %v", again.CourtPolicy.SameCourtMode, err)
			}
		})
	}
}
