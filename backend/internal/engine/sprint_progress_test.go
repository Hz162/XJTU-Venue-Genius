package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"xjtu-venue-genius/internal/config"
	"xjtu-venue-genius/internal/venue"
)

func TestPartialSprintPersistsOccurrenceAcrossPaymentAndRestart(t *testing.T) {
	e, s, api := setupProgressRule(t)
	r := s.Get().Rules[0]
	r.Mode, r.DateMode, r.FixedDate, r.RelativeDays = "sprint", "relative", "", 1
	r.SprintConfig = &config.SprintConfig{ReleaseTime: "10:00:00", BurstSeconds: 60, AfterBurst: "watch"}
	if _, err := s.UpsertRule(r); err != nil {
		t.Fatal(err)
	}
	api.fetchFn = func(_ context.Context, _ int, date string) ([]venue.AreaSlot, error) {
		return []venue.AreaSlot{{AreaDetailID: 1, StockID: 1, AreaName: "1号场", TimeSlot: "18:01-19:00", Date: date, Surplus: 1}, {AreaDetailID: 2, StockID: 3, AreaName: "1号场", TimeSlot: "20:01-21:00", Date: date, Surplus: 1}}, nil
	}
	e.runSingleTick(context.Background())
	pb := e.Status().Pending
	if pb == nil {
		t.Fatal("missing sprint candidate")
	}
	if _, err := e.SubmitPendingBooking(context.Background(), pb.PendingID, venue.SliderResult{}); err != nil {
		t.Fatal(err)
	}
	r = s.Get().Rules[0]
	if r.Progress == nil || r.Progress.SprintTiming == nil || r.Progress.State != "awaiting_payment" {
		t.Fatalf("timing not persisted before pause: %+v", r.Progress)
	}
	e.api = &progressAPI{api, func() *venue.OrderPage {
		return &venue.OrderPage{Orders: []venue.OrderInfo{{OrderID: "ORD-1", Status: 1}}}
	}}
	if _, err := e.ReconcileRule(context.Background(), r.ID); err != nil {
		t.Fatal(err)
	}
	restored, err := config.Load(s.Dir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 10, 10, 0, 5, 0, config.BeijingLoc)
	fresh := New(restored, e.mgr, nil, api, NewBroadcaster(), func() time.Time { return now })
	fresh.clockEstimate = venue.ClockEstimate{Status: "valid", OffsetMs: -4000, MeasuredAt: now}
	fresh.runSingleTick(context.Background())
	next := fresh.Status().Pending
	if next == nil || next.Date != "2026-12-11" || len(next.Slots) != 1 || next.Slots[0].StockID != 3 {
		t.Fatalf("resume skipped original remainder: %+v", next)
	}
	if got := fresh.pinnedSprints[r.ID]; got.releaseAt.Day() != 10 || got.window.burstEnd.Format(time.RFC3339Nano) != r.Progress.SprintTiming.BurstEnd {
		t.Fatalf("original window shifted: %+v", got)
	}
	if _, err := fresh.SkipOrCancelPending(context.Background(), next.PendingID, false); err != nil {
		t.Fatal(err)
	}
}

func TestPartialSprintResumedAfterOriginalWindowHonorsEndPolicy(t *testing.T) {
	for _, policy := range []string{"watch", "stop"} {
		t.Run(policy, func(t *testing.T) {
			e, s, _ := setupProgressRule(t)
			r := s.Get().Rules[0]
			r.Mode = "sprint"
			r.SprintConfig = &config.SprintConfig{ReleaseTime: "10:00:00", BurstSeconds: 60, AfterBurst: policy}
			r, err := s.UpsertRule(r)
			if err != nil {
				t.Fatal(err)
			}
			_, _, err = e.resolvePinnedSprintLocked(r, e.now())
			if err != nil {
				t.Fatal(err)
			}
			_, err = s.SetRuleProgress(r.ID, &config.RuleProgress{TargetDate: "2026-12-11", State: "partial", SprintTiming: captureSprintTiming(e.pinnedSprints[r.ID]), Orders: []config.RuleOrder{{OrderID: "paid", State: "confirmed", SlotKeys: []string{"18:00-19:00"}, Court: "1号场"}}})
			if err != nil {
				t.Fatal(err)
			}
			e.pinnedSprints = map[string]pinnedSprint{}
			e.nowFn = func() time.Time { return time.Date(2026, 12, 10, 10, 2, 0, 0, config.BeijingLoc) }
			e.runSingleTick(context.Background())
			r = s.Get().Rules[0]
			if policy == "stop" && (r.Enabled || r.Progress.State != "expired") {
				t.Fatalf("original stop ignored: %+v", r)
			}
			if policy == "watch" && (!r.Enabled || r.Mode != "watch" || r.FixedDate != "2026-12-11") {
				t.Fatalf("original watch conversion ignored: %+v", r)
			}
		})
	}
}

func TestOldPartialSprintUsesPinnedTargetAndMidnightAttempt(t *testing.T) {
	for _, mode := range []string{"relative", "fixed"} {
		r := config.WatchRule{Mode: "sprint", DateMode: mode, RelativeDays: 1, FixedDate: "2026-12-12", SprintConfig: &config.SprintConfig{ReleaseTime: "00:00:00", BurstSeconds: 60}, Progress: &config.RuleProgress{TargetDate: "2026-12-12", State: "partial", Orders: []config.RuleOrder{{SubmittedAt: "2026-12-10T23:59:59+08:00"}}}}
		rel, err := resolveProgressRelease(r, time.Date(2026, 12, 11, 0, 0, 5, 0, config.BeijingLoc))
		if err != nil || rel.Format("2006-01-02 15:04:05") != "2026-12-11 00:00:00" {
			t.Fatalf("%s rolled occurrence: %v %v", mode, rel, err)
		}
	}
}

func TestRejectedAttemptPersistenceFailureReleasesSubmittingState(t *testing.T) {
	e, s, api := setupProgressRule(t)
	api.fetchFn = func(context.Context, int, string) ([]venue.AreaSlot, error) {
		return []venue.AreaSlot{{AreaDetailID: 1, StockID: 1, AreaName: "1号场", TimeSlot: "18:01-19:00", Date: "2026-12-11", Surplus: 1}}, nil
	}
	api.submitFn = func(context.Context, int, []venue.AreaSlot, string, venue.SliderResult) (*venue.BookingResult, error) {
		if err := os.Mkdir(filepath.Join(s.Dir(), "config.json.tmp"), 0700); err != nil {
			t.Fatal(err)
		}
		return &venue.BookingResult{ErrorKind: venue.ErrKindSlotTaken}, nil
	}
	e.runSingleTick(context.Background())
	pb := e.Status().Pending
	if pb == nil {
		t.Fatal("missing candidate")
	}
	if _, err := e.SubmitPendingBooking(context.Background(), pb.PendingID, venue.SliderResult{}); err == nil {
		t.Fatal("expected persistence failure")
	}
	if st := e.Status(); st.State == StateSubmitting || st.Pending != nil {
		t.Fatalf("stuck after finished request: %+v", st)
	}
}
