package engine

import (
	"context"
	"strings"
	"testing"

	"xjtu-venue-genius/internal/venue"
)

func threeBookingSlots() []venue.AreaSlot {
	return []venue.AreaSlot{
		{AreaDetailID: 1, StockID: 1, AreaName: "1号场", TimeSlot: "18:01-19:00", Date: "2026-12-11", Surplus: 1},
		{AreaDetailID: 2, StockID: 2, AreaName: "1号场", TimeSlot: "19:01-20:00", Date: "2026-12-11", Surplus: 1},
		{AreaDetailID: 3, StockID: 3, AreaName: "1号场", TimeSlot: "20:01-21:00", Date: "2026-12-11", Surplus: 1},
	}
}

func TestManualPrepareRejectsOverVenueLimitBeforeCaptcha(t *testing.T) {
	e, _, api := setupProgressRule(t)
	e.api = &twoSlotLimitAPI{api}
	pb, err := e.PrepareManualBooking(context.Background(), 42, "场馆", "2026-12-11", threeBookingSlots())
	if err == nil || !strings.Contains(err.Error(), "上限") || pb != nil {
		t.Fatalf("over-limit manual selection accepted: %+v %v", pb, err)
	}
	if api.genCounter.Load() != 0 {
		t.Fatal("invalid order fetched a captcha")
	}
}

func TestSubmitRechecksVenueLimitAfterPrepare(t *testing.T) {
	e, _, api := setupProgressRule(t)
	pb, err := e.PrepareManualBooking(context.Background(), 42, "场馆", "2026-12-11", threeBookingSlots())
	if err != nil {
		t.Fatal(err)
	}
	e.api = &twoSlotLimitAPI{api}
	submitted := false
	api.submitFn = func(context.Context, int, []venue.AreaSlot, string, venue.SliderResult) (*venue.BookingResult, error) {
		submitted = true
		return &venue.BookingResult{Success: true}, nil
	}
	_, err = e.SubmitPendingBooking(context.Background(), pb.PendingID, venue.SliderResult{})
	if err == nil || !strings.Contains(err.Error(), "上限") || submitted {
		t.Fatalf("submit ignored tightened limit: submitted=%v err=%v", submitted, err)
	}
}
