package engine

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"xjtu-venue-genius/internal/config"
	"xjtu-venue-genius/internal/venue"
)

type progressAPI struct {
	*fakeVenueAPI
	orders func() *venue.OrderPage
}

type twoSlotLimitAPI struct{ *fakeVenueAPI }

func (*twoSlotLimitAPI) BookingLimit(int) int { return 2 }

func TestAllThreeSlotsCompleteAsTwoLegalOrders(t *testing.T) {
	for _, changeCourt := range []bool{false, true} {
		t.Run(fmt.Sprintf("change_court_%v", changeCourt), func(t *testing.T) {
			e, s, api := setupProgressRule(t)
			if changeCourt {
				r := s.Get().Rules[0]
				r.CourtPolicy.SameCourtMode = "allow_split"
				if _, err := s.UpsertRule(r); err != nil {
					t.Fatal(err)
				}
			}
			e.api = &twoSlotLimitAPI{api}
			settings := s.Get().Settings
			settings.AutoPay = true
			if err := s.UpdateSettings(settings); err != nil {
				t.Fatal(err)
			}
			api.fetchFn = func(context.Context, int, string) ([]venue.AreaSlot, error) {
				slots := []venue.AreaSlot{}
				for i, label := range []string{"18:01-19:00", "19:01-20:00", "20:01-21:00"} {
					court := "1号场"
					if changeCourt && i == 2 {
						court = "2号场"
					}
					slots = append(slots, venue.AreaSlot{AreaDetailID: int64(i + 1), StockID: int64(i + 1), AreaName: court, TimeSlot: label, Date: "2026-12-11", Surplus: 1})
				}
				return slots, nil
			}
			booked := map[string]bool{}
			calls := 0
			api.submitFn = func(_ context.Context, _ int, slots []venue.AreaSlot, _ string, _ venue.SliderResult) (*venue.BookingResult, error) {
				calls++
				if len(slots) > 2 {
					t.Error("exceeded venue limit")
				}
				for _, slot := range slots {
					if booked[slot.TimeSlot] {
						t.Error("duplicated slot")
					}
					booked[slot.TimeSlot] = true
				}
				return &venue.BookingResult{Success: true, OrderID: fmt.Sprintf("paid-%d", calls)}, nil
			}
			for i := 0; i < 2; i++ {
				e.runSingleTick(context.Background())
				pb := e.Status().Pending
				if pb == nil {
					t.Fatalf("missing candidate at step %d", i)
				}
				if _, err := e.SubmitPendingBooking(context.Background(), pb.PendingID, venue.SliderResult{}); err != nil {
					t.Fatal(err)
				}
			}
			r := s.Get().Rules[0]
			if r.Enabled || r.Progress.State != "completed" || len(booked) != 3 || len(r.Progress.Orders) != 2 {
				t.Fatalf("goal not completed exactly once: %+v, %v", r.Progress, booked)
			}
			if err := s.SetRuleEnabled("goal", true); err == nil {
				t.Error("completed goal reenabled")
			}
			e.runSingleTick(context.Background())
			if e.Status().Pending != nil || calls != 2 {
				t.Fatal("completed task repeated")
			}
		})
	}
}

func TestOtherRuleOccupiedSlotDoesNotStarveValidCandidate(t *testing.T) {
	e, s, api := setupProgressRule(t)
	r := s.Get().Rules[0]
	r.ID = "other"
	r.TimeSlots = []string{"18:01-19:00"}
	if _, err := s.UpsertRule(r); err != nil {
		t.Fatal(err)
	}
	_, _ = s.SetRuleProgress("other", &config.RuleProgress{TargetDate: "2026-12-11", State: "completed", Orders: []config.RuleOrder{{OrderID: "other-paid", State: "confirmed", SlotKeys: []string{"18:00-19:00"}, Court: "2号场"}}})
	api.fetchFn = func(context.Context, int, string) ([]venue.AreaSlot, error) {
		return []venue.AreaSlot{{AreaDetailID: 1, StockID: 1, AreaName: "1号场", Date: "2026-12-11", TimeSlot: "18:01-19:00", Surplus: 1}, {AreaDetailID: 1, StockID: 2, AreaName: "1号场", Date: "2026-12-11", TimeSlot: "19:01-20:00", Surplus: 1}}, nil
	}
	e.runSingleTick(context.Background())
	pb := e.Status().Pending
	if pb == nil || len(pb.Slots) != 1 || pb.Slots[0].StockID != 2 {
		t.Fatalf("occupied slot starved remaining legal candidate: %+v", pb)
	}
}

func (a *progressAPI) FetchOrders(context.Context, int, int) (*venue.OrderPage, error) {
	return a.orders(), nil
}

func setupProgressRule(t *testing.T) (*Engine, *config.Store, *fakeVenueAPI) {
	t.Helper()
	api := newFakeAPI()
	e, s, _, _ := newTestEngine(t, api, func() time.Time { return time.Date(2026, 12, 10, 10, 0, 0, 0, config.BeijingLoc) })
	_, err := s.UpsertRule(config.WatchRule{ID: "goal", Name: "三段都有球打", Enabled: true, VenueID: 42, DateMode: "fixed", FixedDate: "2026-12-11", TimeSlots: []string{"18:01-19:00", "19:01-20:00", "20:01-21:00"}, BookingGoal: "all", AllowPartialBooking: true, CourtPolicy: config.CourtPolicy{AllowAnyFallback: true, SameCourtMode: "require_same"}})
	if err != nil {
		t.Fatal(err)
	}
	return e, s, api
}

func TestPartialGoalWaitsForPaymentThenResumesSameCourt(t *testing.T) {
	e, s, api := setupProgressRule(t)
	api.fetchFn = func(context.Context, int, string) ([]venue.AreaSlot, error) {
		return []venue.AreaSlot{{AreaDetailID: 1, StockID: 1, AreaName: "1号场", TimeSlot: "18:01-19:00", Date: "2026-12-11", Surplus: 1}}, nil
	}
	status := 0
	e.api = &progressAPI{api, func() *venue.OrderPage {
		return &venue.OrderPage{Orders: []venue.OrderInfo{{OrderID: "ORD-1", Status: status}}}
	}}
	e.runSingleTick(context.Background())
	pb := e.Status().Pending
	if pb == nil {
		t.Fatal("no candidate")
	}
	outcome, err := e.SubmitPendingBooking(context.Background(), pb.PendingID, venue.SliderResult{})
	if err != nil {
		t.Fatal(err)
	}
	r := s.Get().Rules[0]
	if !outcome.EnginePaused || r.Progress == nil || r.Progress.State != "awaiting_payment" || len(r.Progress.Orders) != 1 {
		t.Fatalf("must reserve once and wait for payment: %+v %+v", outcome, r.Progress)
	}
	if err := e.Start(); err == nil {
		e.Stop()
		t.Fatal("must not restart with unpaid order")
	}
	status = 1
	r, err = e.ReconcileRule(context.Background(), "goal")
	if err != nil {
		t.Fatal(err)
	}
	if r.Progress.State != "partial" || r.Progress.LockedCourt != "1号场" {
		t.Fatalf("incorrect progress: %+v", r.Progress)
	}
	api.fetchFn = func(context.Context, int, string) ([]venue.AreaSlot, error) {
		return []venue.AreaSlot{
			{AreaDetailID: 1, StockID: 1, AreaName: "1号场", TimeSlot: "18:01-19:00", Date: "2026-12-11", Surplus: 1},
			{AreaDetailID: 1, StockID: 2, AreaName: "1号场", TimeSlot: "19:01-20:00", Date: "2026-12-11", Surplus: 1},
			{AreaDetailID: 2, StockID: 2, AreaName: "2号场", TimeSlot: "19:01-20:00", Date: "2026-12-11", Surplus: 1},
			{AreaDetailID: 2, StockID: 3, AreaName: "2号场", TimeSlot: "20:01-21:00", Date: "2026-12-11", Surplus: 1},
		}, nil
	}
	e.runSingleTick(context.Background())
	next := e.Status().Pending
	if next == nil || len(next.Slots) != 1 || next.Slots[0].StockID != 2 || next.Slots[0].AreaName != "1号场" {
		t.Fatalf("must only fill missing demand on pinned court: %+v", next)
	}
}

func TestUncertainSubmissionPersistsAndCannotRetryAfterRestart(t *testing.T) {
	e, s, api := setupProgressRule(t)
	api.fetchFn = func(context.Context, int, string) ([]venue.AreaSlot, error) {
		return []venue.AreaSlot{{AreaDetailID: 1, StockID: 1, AreaName: "1号场", TimeSlot: "18:01-19:00", Date: "2026-12-11", Surplus: 1}}, nil
	}
	var calls int
	api.submitFn = func(context.Context, int, []venue.AreaSlot, string, venue.SliderResult) (*venue.BookingResult, error) {
		calls++
		return nil, context.DeadlineExceeded
	}
	e.runSingleTick(context.Background())
	pb := e.Status().Pending
	if pb == nil {
		t.Fatal("no candidate")
	}
	_, err := e.SubmitPendingBooking(context.Background(), pb.PendingID, venue.SliderResult{})
	if err == nil {
		t.Fatal("expected timeout")
	}
	e.runSingleTick(context.Background())
	if calls != 1 || e.Status().Pending != nil {
		t.Fatal("unknown submit was retried")
	}
	restored, err := config.Load(s.Dir())
	if err != nil {
		t.Fatal(err)
	}
	fresh := New(restored, e.mgr, nil, api, NewBroadcaster(), e.nowFn)
	if err = fresh.Start(); err == nil {
		fresh.Stop()
		t.Fatal("restart must retain uncertainty barrier")
	}
	if restored.Get().Rules[0].Progress.State != "awaiting_confirmation" {
		t.Fatal("uncertain state lost")
	}
}

func TestReconcileAbsentOrderKeepsUncertainty(t *testing.T) {
	e, s, api := setupProgressRule(t)
	_, err := s.SetRuleProgress("goal", &config.RuleProgress{TargetDate: "2026-12-11", State: "awaiting_confirmation", Orders: []config.RuleOrder{{State: "uncertain", Court: "1号场", SlotKeys: []string{"18:00-19:00"}, SubmittedAt: "2026-12-10T02:00:00Z"}}})
	if err != nil {
		t.Fatal(err)
	}
	e.api = &progressAPI{api, func() *venue.OrderPage { return &venue.OrderPage{} }}
	r, err := e.ReconcileRule(context.Background(), "goal")
	if err != nil {
		t.Fatal(err)
	}
	if !unsettledProgress(r) {
		t.Fatal("missing order must not be treated as confirmed no-order")
	}
}

func TestSubmitPendingRejectsConcurrentDuplicate(t *testing.T) {
	api := newFakeAPI()
	entered, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	api.submitFn = func(context.Context, int, []venue.AreaSlot, string, venue.SliderResult) (*venue.BookingResult, error) {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
		}
		return &venue.BookingResult{Success: true, OrderID: "one"}, nil
	}
	e, _, _, _ := newTestEngine(t, api, func() time.Time { return time.Date(2026, 12, 10, 10, 0, 0, 0, config.BeijingLoc) })
	pending, err := e.PrepareManualBooking(context.Background(), 42, "测试场馆", "2026-12-11", []venue.AreaSlot{{AreaDetailID: 1, StockID: 1, AreaName: "1号场", TimeSlot: "18:01-19:00", Date: "2026-12-11"}})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = e.SubmitPendingBooking(context.Background(), pending.PendingID, venue.SliderResult{})
	}()
	<-entered
	e.Stop()
	if err := e.Start(); !errors.Is(err, ErrBookingConflict) {
		t.Errorf("stop must preserve in-flight submit barrier: %v", err)
	}
	if _, err := e.SkipOrCancelPending(context.Background(), pending.PendingID, true); !errors.Is(err, ErrBookingConflict) {
		t.Errorf("cannot skip a submission already in flight: %v", err)
	}
	if _, err := e.RefreshPendingCaptcha(context.Background(), pending.PendingID); !errors.Is(err, ErrBookingConflict) {
		t.Errorf("cannot refresh a captcha already being submitted: %v", err)
	}
	_, secondErr := e.SubmitPendingBooking(context.Background(), pending.PendingID, venue.SliderResult{})
	close(release)
	<-done
	if !errors.Is(secondErr, ErrBookingConflict) || calls.Load() != 1 {
		t.Fatalf("duplicate submit must be refused: err=%v calls=%d", secondErr, calls.Load())
	}
}

func TestExplicitNoOrderRecoveryRechecksBeforeClearing(t *testing.T) {
	for _, found := range []bool{false, true} {
		t.Run(map[bool]string{false: "verified absent", true: "order appeared"}[found], func(t *testing.T) {
			e, s, api := setupProgressRule(t)
			_, _ = s.SetRuleProgress("goal", &config.RuleProgress{TargetDate: "2026-12-11", State: "awaiting_confirmation", Orders: []config.RuleOrder{{State: "uncertain", Court: "1号场", SlotKeys: []string{"18:00-19:00"}, SubmittedAt: "2026-12-10T02:00:00Z"}}})
			e.api = &progressAPI{api, func() *venue.OrderPage {
				p := &venue.OrderPage{}
				if found {
					p.Orders = []venue.OrderInfo{{OrderID: "appeared", Status: 0, CreatedAt: "2026-12-10 10:00:01", Details: []venue.OrderDetail{{ServiceID: "42", Date: "2026-12-11", AreaName: "1号场", TimeSlot: "18:01-19:00"}}}}
				}
				return p
			}}
			r, err := e.ConfirmRuleNoOrder(context.Background(), "goal")
			if err != nil {
				t.Fatal(err)
			}
			if found && (r.Progress == nil || r.Progress.State != "awaiting_payment" || r.Progress.Orders[0].OrderID != "appeared") {
				t.Fatalf("real order was cleared: %+v", r.Progress)
			}
			if !found && r.Progress != nil {
				t.Fatalf("explicit no-order assertion did not clear attempt: %+v", r.Progress)
			}
		})
	}
}

func TestExpiredGoalRetainsConfirmedPartialProgress(t *testing.T) {
	e, s, _ := setupProgressRule(t)
	_, _ = s.SetRuleProgress("goal", &config.RuleProgress{TargetDate: "2026-12-11", State: "partial", LockedCourt: "1号场", Orders: []config.RuleOrder{{OrderID: "kept", State: "confirmed", Court: "1号场", SlotKeys: []string{"18:00-19:00"}}}})
	e.nowFn = func() time.Time { return time.Date(2026, 12, 11, 21, 0, 0, 0, config.BeijingLoc) }
	e.runSingleTick(context.Background())
	r := s.Get().Rules[0]
	if r.Enabled || r.Progress.State != "expired" || len(r.Progress.Orders) != 1 {
		t.Fatalf("expired goal lost progress or remained enabled: %+v", r)
	}
}
