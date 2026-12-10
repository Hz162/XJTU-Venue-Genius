package engine

import (
	"context"
	"testing"
	"time"
	"xjtu-venue-genius/internal/config"
	"xjtu-venue-genius/internal/venue"
)

func TestConsecutiveSubmissionFailureFallsBackAndContinuesRemainingDemand(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, config.BeijingLoc)
	api := newFakeAPI()
	api.fetchFn = func(ctx context.Context, id int, date string) ([]venue.AreaSlot, error) {
		return []venue.AreaSlot{
			{AreaDetailID: 1, StockID: 1, AreaName: "1号场", TimeSlot: "18:00-18:30", Date: date, Surplus: 1},
			{AreaDetailID: 1, StockID: 2, AreaName: "1号场", TimeSlot: "18:30-19:00", Date: date, Surplus: 1},
			{AreaDetailID: 1, StockID: 3, AreaName: "1号场", TimeSlot: "19:01-20:00", Date: date, Surplus: 1},
		}, nil
	}
	api.submitFn = func(ctx context.Context, id int, slots []venue.AreaSlot, captcha string, slider venue.SliderResult) (*venue.BookingResult, error) {
		if len(slots) > 1 {
			return &venue.BookingResult{ErrorKind: venue.ErrKindSlotTaken, Message: "组合已被抢"}, nil
		}
		return &venue.BookingResult{Success: true, OrderID: "test"}, nil
	}
	e, store, _, _ := newTestEngine(t, api, func() time.Time { return now })
	settings := store.Get().Settings
	settings.AutoPay = true
	if err := store.UpdateSettings(settings); err != nil {
		t.Fatal(err)
	}
	_, err := store.UpsertRule(config.WatchRule{ID: "r", Enabled: true, VenueID: 42, Mode: "watch", DateMode: "fixed", FixedDate: "2026-12-05",
		ConsecutiveHours: 3, ConsecutiveFallback: "single", FulfillAllTimeSlots: true, StopOnSuccess: true,
		TimeSlots: []string{"18:00-18:30", "18:30-19:00", "19:01-20:00"}, CourtPolicy: config.CourtPolicy{AllowAnyFallback: true, SameCourtMode: "require_same"}})
	if err != nil {
		t.Fatal(err)
	}
	e.runSingleTick(context.Background())
	first := e.Status().Pending
	if first == nil || len(first.Slots) != 3 {
		t.Fatalf("expected full chain first: %+v", first)
	}
	out, err := e.SubmitPendingBooking(context.Background(), first.PendingID, venue.SliderResult{})
	if err != nil || out.NextPending == nil || len(out.NextPending.Slots) != 2 {
		t.Fatalf("fallback missing: %+v %v", out, err)
	}
	for attempts := 0; out.NextPending != nil && len(out.NextPending.Slots) > 1 && attempts < 4; attempts++ {
		out, err = e.SubmitPendingBooking(context.Background(), out.NextPending.PendingID, venue.SliderResult{})
		if err != nil {
			t.Fatal(err)
		}
	}
	if out.NextPending == nil || len(out.NextPending.Slots) != 1 {
		t.Fatal("single fallback missing after larger candidates were taken")
	}
	_, err = e.SubmitPendingBooking(context.Background(), out.NextPending.PendingID, venue.SliderResult{})
	if err != nil {
		t.Fatal(err)
	}
	rule := store.Get().Rules[0]
	if !rule.Enabled || len(rule.FulfilledTimeSlots) != 1 {
		t.Fatalf("partial fallback incorrectly completed rule: %+v", rule)
	}
	e.runSingleTick(context.Background())
	next := e.Status().Pending
	if next == nil || len(next.Slots) == 0 || next.Slots[0].StockID == 1 {
		t.Fatalf("must continue remaining single demand: %+v", next)
	}
}
