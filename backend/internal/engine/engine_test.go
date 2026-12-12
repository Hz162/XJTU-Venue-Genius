package engine

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"xjtu-venue-genius/internal/auth"
	"xjtu-venue-genius/internal/config"
	"xjtu-venue-genius/internal/session"
	"xjtu-venue-genius/internal/vault"
	"xjtu-venue-genius/internal/venue"
)

type fakeVenueAPI struct {
	mu         sync.Mutex
	fetchFn    func(ctx context.Context, serviceID int, date string) ([]venue.AreaSlot, error)
	genFn      func(ctx context.Context, serviceID int) (*venue.CaptchaData, error)
	submitFn   func(ctx context.Context, serviceID int, slots []venue.AreaSlot, captchaID string, slider venue.SliderResult) (*venue.BookingResult, error)
	payFn      func(ctx context.Context, orderID, payPassword string) (*venue.PayResult, error)
	fetchCalls map[string]int
	genCounter atomic.Int32
}

func newFakeAPI() *fakeVenueAPI {
	return &fakeVenueAPI{fetchCalls: map[string]int{}}
}

func (f *fakeVenueAPI) FetchVenues(ctx context.Context) ([]venue.Venue, error) { return nil, nil }

func (f *fakeVenueAPI) FetchSlots(ctx context.Context, serviceID int, date string, includeLocked bool) ([]venue.AreaSlot, error) {
	f.mu.Lock()
	f.fetchCalls[fmt.Sprintf("%d|%s", serviceID, date)]++
	fn := f.fetchFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, serviceID, date)
	}
	return nil, nil
}

func (f *fakeVenueAPI) GenerateCaptcha(ctx context.Context, serviceID int) (*venue.CaptchaData, error) {
	f.mu.Lock()
	fn := f.genFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, serviceID)
	}
	n := f.genCounter.Add(1)
	return &venue.CaptchaData{
		ID:              fmt.Sprintf("cap-%d", n),
		BackgroundImage: "data:image/jpeg;base64,AAA",
		SliderImage:     "data:image/png;base64,BBB",
		BgWidth:         590,
		BgHeight:        360,
		SliderWidth:     110,
		SliderHeight:    360,
	}, nil
}

func (f *fakeVenueAPI) SubmitBooking(ctx context.Context, serviceID int, slots []venue.AreaSlot, captchaID string, slider venue.SliderResult) (*venue.BookingResult, error) {
	f.mu.Lock()
	fn := f.submitFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, serviceID, slots, captchaID, slider)
	}
	return &venue.BookingResult{Success: true, OrderID: "ORD-1", Price: 40, Message: "预订成功"}, nil
}

func (f *fakeVenueAPI) FetchOrders(ctx context.Context, page, pageSize int) (*venue.OrderPage, error) {
	return &venue.OrderPage{}, nil
}
func (f *fakeVenueAPI) CancelOrder(ctx context.Context, orderID string) (*venue.OrderActionResult, error) {
	return &venue.OrderActionResult{Success: true}, nil
}
func (f *fakeVenueAPI) PayOrder(ctx context.Context, orderID, payPassword string) (*venue.PayResult, error) {
	f.mu.Lock()
	fn := f.payFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, orderID, payPassword)
	}
	return &venue.PayResult{Success: true, OrderID: orderID, PaidAmount: 20, Message: "自动支付成功"}, nil
}
func (f *fakeVenueAPI) ProbeClockOffset(ctx context.Context) (time.Duration, error) { return 0, nil }
func (f *fakeVenueAPI) PaymentURL(orderID string) string                            { return "http://pay/" + orderID }
func (f *fakeVenueAPI) OAuthLoginURL() string                                       { return "http://oauth" }

func newTestEngine(t *testing.T, api *fakeVenueAPI, nowFn func() time.Time) (*Engine, *config.Store, *session.Manager, *Broadcaster) {
	t.Helper()
	dir := t.TempDir()
	store, err := config.Load(dir)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	mgr := session.NewManager(dir)
	authSvc := auth.NewService(mgr, "http://127.0.0.1:1")
	bc := NewBroadcaster()
	eng := New(store, mgr, authSvc, api, bc, nowFn)
	return eng, store, mgr, bc
}

func TestEngine_PerTickPriorityBarrierAcrossVenues(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, config.BeijingLoc)
	api := newFakeAPI()
	api.fetchFn = func(ctx context.Context, serviceID int, date string) ([]venue.AreaSlot, error) {
		if serviceID == 1 {
			return []venue.AreaSlot{{AreaDetailID: 1, StockID: 10, AreaName: "1号场", TimeSlot: "18:00-19:00", Price: 20, Date: date, Surplus: 1}}, nil
		}
		time.Sleep(50 * time.Millisecond)
		return []venue.AreaSlot{{AreaDetailID: 2, StockID: 20, AreaName: "3号场", TimeSlot: "18:00-19:00", Price: 30, Date: date, Surplus: 1}}, nil
	}

	eng, store, _, bc := newTestEngine(t, api, func() time.Time { return now })
	_, _ = store.UpsertRule(config.WatchRule{
		ID: "r-low", Name: "低优", Enabled: true, Priority: 3, VenueID: 1, VenueName: "场馆A",
		DateMode: "fixed", FixedDate: "2026-12-05", TimeSlots: []string{"18:00-19:00"}, ConsecutiveHours: 1,
		CourtPolicy: config.CourtPolicy{AllowAnyFallback: true}, Mode: "watch",
	})
	_, _ = store.UpsertRule(config.WatchRule{
		ID: "r-high", Name: "高优", Enabled: true, Priority: 1, VenueID: 2, VenueName: "场馆B",
		DateMode: "fixed", FixedDate: "2026-12-05", TimeSlots: []string{"18:00-19:00"}, ConsecutiveHours: 1,
		CourtPolicy: config.CourtPolicy{AllowAnyFallback: true}, Mode: "watch",
	})

	ch, unsub := bc.Subscribe()
	defer unsub()

	eng.runSingleTick(context.Background())

	var matched *PendingBooking
	deadline := time.After(2 * time.Second)
	for matched == nil {
		select {
		case ev := <-ch:
			if ev.Type == "match_ready" {
				matched = ev.Data.(*PendingBooking)
			}
		case <-deadline:
			t.Fatalf("timed out waiting for match_ready")
		}
	}
	if matched.RuleID != "r-high" || matched.VenueID != 2 || matched.BackupCount != 1 {
		t.Fatalf("expected high-priority venue 2 with 1 backup, got %+v", matched)
	}
}

func TestEngine_DeduplicatesSameVenueDate(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, config.BeijingLoc)
	api := newFakeAPI()
	eng, store, _, _ := newTestEngine(t, api, func() time.Time { return now })
	_, _ = store.UpsertRule(config.WatchRule{
		ID: "r1", Enabled: true, Priority: 1, VenueID: 42, DateMode: "fixed", FixedDate: "2026-12-05",
		TimeSlots: []string{"18:00-19:00"}, ConsecutiveHours: 1, CourtPolicy: config.CourtPolicy{AllowAnyFallback: true}, Mode: "watch",
	})
	_, _ = store.UpsertRule(config.WatchRule{
		ID: "r2", Enabled: true, Priority: 2, VenueID: 42, DateMode: "fixed", FixedDate: "2026-12-05",
		TimeSlots: []string{"19:00-20:00"}, ConsecutiveHours: 1, CourtPolicy: config.CourtPolicy{AllowAnyFallback: true}, Mode: "watch",
	})

	eng.runSingleTick(context.Background())

	api.mu.Lock()
	calls := api.fetchCalls["42|2026-12-05"]
	api.mu.Unlock()
	if calls != 1 {
		t.Fatalf("expected 1 deduplicated fetch, got %d", calls)
	}
}

func TestEngine_SprintSuspendsWatchWithin30Seconds(t *testing.T) {
	now := time.Date(2026, 12, 4, 7, 59, 40, 0, config.BeijingLoc)
	api := newFakeAPI()
	eng, store, _, _ := newTestEngine(t, api, func() time.Time { return now })
	_, _ = store.UpsertRule(config.WatchRule{
		ID: "watch-1", Enabled: true, Priority: 1, VenueID: 10, DateMode: "fixed", FixedDate: "2026-12-05",
		TimeSlots: []string{"18:00-19:00"}, ConsecutiveHours: 1, CourtPolicy: config.CourtPolicy{AllowAnyFallback: true}, Mode: "watch",
	})
	_, _ = store.UpsertRule(config.WatchRule{
		ID: "sprint-1", Enabled: true, Priority: 1, VenueID: 42, DateMode: "relative", RelativeDays: 2,
		TimeSlots: []string{"18:00-19:00"}, ConsecutiveHours: 1, CourtPolicy: config.CourtPolicy{AllowAnyFallback: true}, Mode: "sprint",
		SprintConfig: &config.SprintConfig{ReleaseDate: "2026-12-04", ReleaseTime: "08:00:00", PreWarmSeconds: 60, BurstSeconds: 60, BurstIntervalMs: 250, AfterBurst: "stop"},
	})

	eng.runSingleTick(context.Background())

	api.mu.Lock()
	watchCalls := api.fetchCalls["10|2026-12-05"]
	api.mu.Unlock()
	if watchCalls != 0 {
		t.Fatalf("watch rule must be suspended within Sprint T-30s protection window, got %d calls", watchCalls)
	}
}

func TestEngine_SprintNoticeContinuesWithoutErrorAndDrops(t *testing.T) {
	var curMu sync.Mutex
	cur := time.Date(2026, 12, 4, 7, 59, 59, 900_000_000, config.BeijingLoc)
	nowFn := func() time.Time {
		curMu.Lock()
		defer curMu.Unlock()
		return cur
	}
	api := newFakeAPI()
	released := false
	api.fetchFn = func(ctx context.Context, serviceID int, date string) ([]venue.AreaSlot, error) {
		curMu.Lock()
		isReleased := released
		curMu.Unlock()
		if !isReleased {
			return nil, &venue.NoticeError{Message: "未到预订时间"}
		}
		return []venue.AreaSlot{{AreaDetailID: 9, StockID: 90, AreaName: "3号场", TimeSlot: "18:00-19:00", Price: 20, Date: date, Surplus: 1}}, nil
	}

	eng, store, _, _ := newTestEngine(t, api, nowFn)
	_, _ = store.UpsertRule(config.WatchRule{
		ID: "sprint-1", Enabled: true, Priority: 1, VenueID: 42, DateMode: "relative", RelativeDays: 2,
		TimeSlots: []string{"18:00-19:00"}, ConsecutiveHours: 1, CourtPolicy: config.CourtPolicy{AllowAnyFallback: true}, Mode: "sprint",
		SprintConfig: &config.SprintConfig{ReleaseDate: "2026-12-04", ReleaseTime: "08:00:00", PreWarmSeconds: 60, BurstSeconds: 60, BurstIntervalMs: 250, AfterBurst: "stop"},
	})

	eng.runSingleTick(context.Background())
	if eng.consecutiveNetErrors() != 0 {
		t.Fatalf("NoticeError during sprint must not count as network error, got %d", eng.consecutiveNetErrors())
	}

	curMu.Lock()
	cur = time.Date(2026, 12, 4, 8, 0, 0, 100_000_000, config.BeijingLoc)
	released = true
	curMu.Unlock()
	eng.runSingleTick(context.Background())
	st := eng.Status()
	if st.State != StateAwaitingCaptcha || st.Pending == nil || st.Pending.Date != "2026-12-06" {
		t.Fatalf("expected awaiting_captcha for 2026-12-06, got %+v", st)
	}
}

func TestEngine_SlotTakenCooldownAndAutoSwitchBackup(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, config.BeijingLoc)
	api := newFakeAPI()
	api.fetchFn = func(ctx context.Context, serviceID int, date string) ([]venue.AreaSlot, error) {
		return []venue.AreaSlot{
			{AreaDetailID: 1, StockID: 10, AreaName: "3号场", TimeSlot: "18:00-19:00", Price: 20, Date: date, Surplus: 1},
			{AreaDetailID: 2, StockID: 10, AreaName: "4号场", TimeSlot: "18:00-19:00", Price: 20, Date: date, Surplus: 1},
		}, nil
	}
	api.submitFn = func(ctx context.Context, serviceID int, slots []venue.AreaSlot, captchaID string, slider venue.SliderResult) (*venue.BookingResult, error) {
		return &venue.BookingResult{Success: false, Message: "该场地已被预订", ErrorKind: venue.ErrKindSlotTaken}, nil
	}

	eng, store, _, _ := newTestEngine(t, api, func() time.Time { return now })
	_, _ = store.UpsertRule(config.WatchRule{
		ID: "r1", Enabled: true, Priority: 1, VenueID: 42, DateMode: "fixed", FixedDate: "2026-12-05",
		TimeSlots: []string{"18:00-19:00"}, ConsecutiveHours: 1,
		CourtPolicy: config.CourtPolicy{PreferredCourts: []string{"3号场", "4号场"}, AllowAnyFallback: true},
		Mode:        "watch",
	})

	eng.runSingleTick(context.Background())
	first := eng.Status().Pending
	if first == nil || first.Slots[0].AreaName != "3号场" {
		t.Fatalf("expected 3号场 pending, got %+v", first)
	}

	outcome, err := eng.SubmitPendingBooking(context.Background(), first.PendingID, venue.SliderResult{})
	if err != nil {
		t.Fatalf("SubmitPendingBooking err: %v", err)
	}
	if outcome.NextPending == nil || outcome.NextPending.Slots[0].AreaName != "4号场" {
		t.Fatalf("expected auto-switch to backup 4号场, got %+v", outcome)
	}
	if outcome.NextPending.Captcha.ID == first.Captcha.ID {
		t.Fatalf("expected refreshed captcha ID on backup switch")
	}
}

func TestEngine_AccountBlockPausesEngineImmediately(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, config.BeijingLoc)
	api := newFakeAPI()
	api.fetchFn = func(ctx context.Context, serviceID int, date string) ([]venue.AreaSlot, error) {
		return []venue.AreaSlot{
			{AreaDetailID: 1, StockID: 10, AreaName: "3号场", TimeSlot: "18:00-19:00", Price: 20, Date: date, Surplus: 1},
			{AreaDetailID: 2, StockID: 10, AreaName: "4号场", TimeSlot: "18:00-19:00", Price: 20, Date: date, Surplus: 1},
		}, nil
	}
	api.submitFn = func(ctx context.Context, serviceID int, slots []venue.AreaSlot, captchaID string, slider venue.SliderResult) (*venue.BookingResult, error) {
		return &venue.BookingResult{Success: false, Message: "您有未支付订单，请先支付", ErrorKind: venue.ErrKindAccountBlock}, nil
	}

	eng, store, _, _ := newTestEngine(t, api, func() time.Time { return now })
	_, _ = store.UpsertRule(config.WatchRule{
		ID: "r1", Enabled: true, Priority: 1, VenueID: 42, DateMode: "fixed", FixedDate: "2026-12-05",
		TimeSlots: []string{"18:00-19:00"}, ConsecutiveHours: 1, CourtPolicy: config.CourtPolicy{AllowAnyFallback: true}, Mode: "watch",
	})

	eng.runSingleTick(context.Background())
	pending := eng.Status().Pending
	outcome, err := eng.SubmitPendingBooking(context.Background(), pending.PendingID, venue.SliderResult{})
	if err != nil {
		t.Fatalf("SubmitPendingBooking err: %v", err)
	}
	if outcome.NextPending != nil {
		t.Fatalf("account_block must NOT auto-switch to backup")
	}
	if eng.Status().State != StateIdle {
		t.Fatalf("account_block must pause/stop engine, got state=%s", eng.Status().State)
	}
}

func TestEngine_ManualPrepareReturnsConflictWhenPending(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, config.BeijingLoc)
	api := newFakeAPI()
	eng, _, _, _ := newTestEngine(t, api, func() time.Time { return now })

	slots := []venue.AreaSlot{{AreaDetailID: 1, StockID: 10, AreaName: "3号场", TimeSlot: "18:00-19:00", Price: 20, Date: "2026-12-05", Surplus: 1}}
	p1, err := eng.PrepareManualBooking(context.Background(), 42, "思源羽毛球", "2026-12-05", slots)
	if err != nil || p1 == nil {
		t.Fatalf("first manual prepare failed: %v", err)
	}
	_, err = eng.PrepareManualBooking(context.Background(), 42, "思源羽毛球", "2026-12-05", slots)
	if !errors.Is(err, ErrBookingConflict) {
		t.Fatalf("expected ErrBookingConflict, got %v", err)
	}
}

func TestEngine_SprintPreWarmMissingPasswordEmitsAuthExpired(t *testing.T) {
	now := time.Date(2026, 12, 4, 7, 59, 10, 0, config.BeijingLoc)
	api := newFakeAPI()
	eng, store, _, bc := newTestEngine(t, api, func() time.Time { return now })
	eng.api = &readinessAPI{fakeVenueAPI: api, probe: func(context.Context) error { return venue.ErrAuthExpired }}
	_, _ = store.UpsertRule(config.WatchRule{
		ID: "sprint-1", Enabled: true, Priority: 1, VenueID: 42, DateMode: "relative", RelativeDays: 2,
		TimeSlots: []string{"18:00-19:00"}, ConsecutiveHours: 1, CourtPolicy: config.CourtPolicy{AllowAnyFallback: true}, Mode: "sprint",
		SprintConfig: &config.SprintConfig{ReleaseDate: "2026-12-04", ReleaseTime: "08:00:00", PreWarmSeconds: 60, BurstSeconds: 60, BurstIntervalMs: 250, AfterBurst: "stop"},
	})

	ch, unsub := bc.Subscribe()
	defer unsub()

	eng.runSingleTick(context.Background())

	gotAuthExpired := false
	deadline := time.After(1 * time.Second)
	for !gotAuthExpired {
		select {
		case ev := <-ch:
			if ev.Type == "auth_expired" {
				gotAuthExpired = true
			}
		case <-deadline:
			t.Fatalf("expected auth_expired event during Sprint pre-warm without memory password")
		}
	}
}

func TestEngine_EmptyReleaseDateSprintStaysPinnedPastT0AndStopsAfterBurst(t *testing.T) {
	cur := time.Date(2026, 12, 3, 23, 59, 59, 900_000_000, config.BeijingLoc)
	var curMu sync.Mutex
	nowFn := func() time.Time {
		curMu.Lock()
		defer curMu.Unlock()
		return cur
	}

	api := newFakeAPI()
	released := false
	var queriedDates []string
	api.fetchFn = func(ctx context.Context, serviceID int, date string) ([]venue.AreaSlot, error) {
		curMu.Lock()
		queriedDates = append(queriedDates, date)
		isReleased := released
		curMu.Unlock()
		if !isReleased {
			return nil, &venue.NoticeError{Message: "未到预订时间"}
		}
		return []venue.AreaSlot{{AreaDetailID: 9, StockID: 90, AreaName: "3号场", TimeSlot: "18:00-19:00", Price: 20, Date: date, Surplus: 1}}, nil
	}

	eng, store, _, _ := newTestEngine(t, api, nowFn)
	_, _ = store.UpsertRule(config.WatchRule{
		ID: "sprint-empty-date", Name: "零点冲刺", Enabled: true, Priority: 1, VenueID: 42, VenueName: "思源羽毛球",
		DateMode: "relative", RelativeDays: 2, TimeSlots: []string{"18:00-19:00"}, ConsecutiveHours: 1,
		CourtPolicy: config.CourtPolicy{AllowAnyFallback: true}, Mode: "sprint",
		SprintConfig: &config.SprintConfig{ReleaseDate: "", ReleaseTime: "00:00:00", PreWarmSeconds: 60, BurstSeconds: 30, BurstIntervalMs: 250, AfterBurst: "stop"},
	})

	eng.runSingleTick(context.Background())

	curMu.Lock()
	cur = time.Date(2026, 12, 4, 0, 0, 0, 200_000_000, config.BeijingLoc)
	released = true
	curMu.Unlock()

	eng.runSingleTick(context.Background())
	st := eng.Status()
	if st.State != StateAwaitingCaptcha || st.Pending == nil {
		t.Fatalf("empty-releaseDate sprint rolled over at T+200ms instead of bursting! state=%s queried=%v", st.State, queriedDates)
	}
	if st.Pending.Date != "2026-12-06" {
		t.Fatalf("expected pinned target date 2026-12-06, got %s", st.Pending.Date)
	}
}

func TestEngine_UnrecoverableAuthExpiredStopsEngine(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, config.BeijingLoc)
	api := newFakeAPI()
	api.fetchFn = func(ctx context.Context, serviceID int, date string) ([]venue.AreaSlot, error) {
		return nil, venue.ErrAuthExpired
	}
	eng, store, _, _ := newTestEngine(t, api, func() time.Time { return now })
	_, _ = store.UpsertRule(config.WatchRule{
		ID: "r1", Enabled: true, Priority: 1, VenueID: 42, DateMode: "fixed", FixedDate: "2026-12-05",
		TimeSlots: []string{"18:00-19:00"}, ConsecutiveHours: 1, CourtPolicy: config.CourtPolicy{AllowAnyFallback: true}, Mode: "watch",
	})

	eng.mu.Lock()
	eng.running = true
	eng.state = StateRunning
	eng.mu.Unlock()

	eng.runSingleTick(context.Background())
	if eng.Status().State != StateIdle {
		t.Fatalf("unrecoverable auth_expired must stop engine, got state=%s", eng.Status().State)
	}
}

func TestEngine_ClockOffsetRaceFree(t *testing.T) {
	api := newFakeAPI()
	eng, _, _, _ := newTestEngine(t, api, time.Now)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			eng.syncClockOffset(context.Background())
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 50; i++ {
			_ = eng.now()
			_ = eng.Status()
		}
	}()
	wg.Wait()
}

func TestEngine_BackupPromotionBlocksConcurrentManualPrepare(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, config.BeijingLoc)
	api := newFakeAPI()
	api.fetchFn = func(ctx context.Context, serviceID int, date string) ([]venue.AreaSlot, error) {
		return []venue.AreaSlot{
			{AreaDetailID: 1, StockID: 10, AreaName: "3号场", TimeSlot: "18:00-19:00", Price: 20, Date: date, Surplus: 1},
			{AreaDetailID: 2, StockID: 10, AreaName: "4号场", TimeSlot: "18:00-19:00", Price: 20, Date: date, Surplus: 1},
		}, nil
	}
	inBackupGen := make(chan struct{})
	releaseBackupGen := make(chan struct{})
	var genCount atomic.Int32
	api.genFn = func(ctx context.Context, serviceID int) (*venue.CaptchaData, error) {
		n := genCount.Add(1)
		if n == 2 {
			close(inBackupGen)
			<-releaseBackupGen
		}
		return &venue.CaptchaData{ID: fmt.Sprintf("cap-%d", n), BgWidth: 590, BgHeight: 360, SliderWidth: 110, SliderHeight: 360}, nil
	}
	api.submitFn = func(ctx context.Context, serviceID int, slots []venue.AreaSlot, captchaID string, slider venue.SliderResult) (*venue.BookingResult, error) {
		return &venue.BookingResult{Success: false, Message: "该场地已被预订", ErrorKind: venue.ErrKindSlotTaken}, nil
	}

	eng, store, _, _ := newTestEngine(t, api, func() time.Time { return now })
	_, _ = store.UpsertRule(config.WatchRule{
		ID: "r1", Enabled: true, Priority: 1, VenueID: 42, DateMode: "fixed", FixedDate: "2026-12-05",
		TimeSlots: []string{"18:00-19:00"}, ConsecutiveHours: 1,
		CourtPolicy: config.CourtPolicy{PreferredCourts: []string{"3号场", "4号场"}, AllowAnyFallback: true}, Mode: "watch",
	})
	eng.runSingleTick(context.Background())
	first := eng.Status().Pending

	done := make(chan error, 1)
	go func() {
		_, err := eng.SubmitPendingBooking(context.Background(), first.PendingID, venue.SliderResult{})
		done <- err
	}()

	<-inBackupGen
	_, err := eng.PrepareManualBooking(context.Background(), 42, "思源", "2026-12-05", first.Slots)
	close(releaseBackupGen)
	<-done
	if !errors.Is(err, ErrBookingConflict) {
		t.Fatalf("manual prepare slipped into backup promotion gap! got err=%v, want ErrBookingConflict", err)
	}
}

func TestEngine_SubmitPendingBookingTriggersAutoPayWithVaultPassword(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, config.BeijingLoc)
	api := newFakeAPI()
	var gotOrderID, gotPIN string
	api.payFn = func(ctx context.Context, orderID, payPassword string) (*venue.PayResult, error) {
		gotOrderID = orderID
		gotPIN = payPassword
		return &venue.PayResult{
			Success:         true,
			OrderID:         orderID,
			PlatformOrderID: "M202612040001",
			PaidAmount:      40,
			Message:         "一卡通自动支付成功",
		}, nil
	}

	eng, store, _, bc := newTestEngine(t, api, func() time.Time { return now })
	vstore := vault.NewStore(t.TempDir())
	if err := vstore.SetPayPassword("135790"); err != nil {
		t.Fatalf("SetPayPassword: %v", err)
	}
	eng.SetVault(vstore)

	s := store.Get().Settings
	s.AutoPay = true
	if err := store.UpdateSettings(s); err != nil {
		t.Fatalf("UpdateSettings: %v", err)
	}

	ch, unsub := bc.Subscribe()
	defer unsub()

	slots := []venue.AreaSlot{{AreaDetailID: 1, StockID: 10, AreaName: "3号场", TimeSlot: "18:00-19:00", Price: 40, Date: "2026-12-05", Surplus: 1}}
	pb, err := eng.PrepareManualBooking(context.Background(), 42, "思源羽毛球", "2026-12-05", slots)
	if err != nil {
		t.Fatalf("PrepareManualBooking: %v", err)
	}
	outcome, err := eng.SubmitPendingBooking(context.Background(), pb.PendingID, venue.SliderResult{})
	if err != nil {
		t.Fatalf("SubmitPendingBooking: %v", err)
	}
	if outcome.Payment == nil || !outcome.Payment.Success {
		t.Fatalf("expected auto-pay success in SubmitOutcome, got %+v", outcome)
	}
	if gotOrderID != "ORD-1" || gotPIN != "135790" {
		t.Fatalf("PayOrder received (%q, %q), want (ORD-1, 135790)", gotOrderID, gotPIN)
	}

	sawPaymentEvent := false
	deadline := time.After(time.Second)
	for !sawPaymentEvent {
		select {
		case ev := <-ch:
			if ev.Type == "payment_result" {
				sawPaymentEvent = true
			}
		case <-deadline:
			t.Fatal("expected SSE payment_result event")
		}
	}
}

func TestEngine_AutoPayWrongPasswordClearsVaultPINToPreventCardLockout(t *testing.T) {
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, config.BeijingLoc)
	api := newFakeAPI()
	api.payFn = func(ctx context.Context, orderID, payPassword string) (*venue.PayResult, error) {
		return &venue.PayResult{
			Success:        false,
			OrderID:        orderID,
			PasswordNeeded: true,
			ErrorKind:      "wrong_password",
			Message:        "一卡通支付密码错误，请核对后重试",
		}, nil
	}

	eng, store, _, _ := newTestEngine(t, api, func() time.Time { return now })
	vstore := vault.NewStore(t.TempDir())
	_ = vstore.SetPayPassword("999999")
	eng.SetVault(vstore)

	s := store.Get().Settings
	s.AutoPay = true
	_ = store.UpdateSettings(s)

	slots := []venue.AreaSlot{{AreaDetailID: 1, StockID: 10, AreaName: "3号场", TimeSlot: "18:00-19:00", Price: 40, Date: "2026-12-05", Surplus: 1}}
	pb, _ := eng.PrepareManualBooking(context.Background(), 42, "思源羽毛球", "2026-12-05", slots)
	outcome, err := eng.SubmitPendingBooking(context.Background(), pb.PendingID, venue.SliderResult{})
	if err != nil {
		t.Fatalf("SubmitPendingBooking: %v", err)
	}
	if outcome.Payment == nil || outcome.Payment.ErrorKind != "wrong_password" {
		t.Fatalf("expected wrong_password outcome, got %+v", outcome.Payment)
	}
	if vstore.Status().HasPayPassword {
		t.Fatal("stored wrong PayPassword must be cleared from vault immediately on wrong_password to prevent campus card lockout!")
	}
}

func makeSolvableTestCaptcha(n int) *venue.CaptchaData {
	const bw, bh, sw, sh = 520, 300, 96, 300
	cutX := 180 + (n%5)*30
	cutY := 100
	bg := image.NewNRGBA(image.Rect(0, 0, bw, bh))
	for y := 0; y < bh; y++ {
		for x := 0; x < bw; x++ {
			c := color.NRGBA{R: uint8(50 + (x*150)/bw), G: uint8(90 + (y*120)/bh), B: 170, A: 255}
			if x >= cutX && x < cutX+76 && y >= cutY && y < cutY+76 {
				c = color.NRGBA{R: 20, G: 30, B: 45, A: 255}
			}
			bg.SetNRGBA(x, y, c)
		}
	}
	sl := image.NewNRGBA(image.Rect(0, 0, sw, sh))
	for y := cutY; y < cutY+76; y++ {
		for x := 8; x < 8+76; x++ {
			origX := cutX + (x - 8)
			sl.SetNRGBA(x, y, color.NRGBA{R: uint8(50 + (origX*150)/bw), G: uint8(90 + (y*120)/bh), B: 170, A: 255})
		}
	}
	var bgBuf, slBuf bytes.Buffer
	_ = jpeg.Encode(&bgBuf, bg, &jpeg.Options{Quality: 90})
	_ = png.Encode(&slBuf, sl)
	return &venue.CaptchaData{
		ID:              fmt.Sprintf("solvable-cap-%d", n),
		BackgroundImage: "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(bgBuf.Bytes()),
		SliderImage:     "data:image/png;base64," + base64.StdEncoding.EncodeToString(slBuf.Bytes()),
		BgWidth:         bw,
		BgHeight:        bh,
		SliderWidth:     sw,
		SliderHeight:    sh,
	}
}

func TestEngine_MultiSportMultiTimeFullAutoGrabCourtFallbackAndSequentialAutoPay(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, config.BeijingLoc)
	api := newFakeAPI()

	var capSeq atomic.Int32
	api.genFn = func(ctx context.Context, serviceID int) (*venue.CaptchaData, error) {
		return makeSolvableTestCaptcha(int(capSeq.Add(1))), nil
	}

	var mu sync.Mutex
	bookedKeys := map[string]bool{}
	unpaidOrders := map[string]bool{}
	var paidHistory []string

	api.fetchFn = func(ctx context.Context, serviceID int, date string) ([]venue.AreaSlot, error) {
		mu.Lock()
		defer mu.Unlock()
		var raw []venue.AreaSlot
		switch serviceID {
		case 301:
			raw = []venue.AreaSlot{
				{AreaDetailID: 3011, StockID: 801, AreaName: "场地1", TimeSlot: "08:00-09:00", Price: 20, Date: date, Surplus: 1, AllCount: 1},
				{AreaDetailID: 3012, StockID: 801, AreaName: "场地2", TimeSlot: "08:00-09:00", Price: 20, Date: date, Surplus: 1, AllCount: 1},
				{AreaDetailID: 3013, StockID: 814, AreaName: "场地1", TimeSlot: "14:00-15:00", Price: 20, Date: date, Surplus: 1, AllCount: 1},
			}
		case 362:
			raw = []venue.AreaSlot{
				{AreaDetailID: 3621, StockID: 918, AreaName: "场地1", TimeSlot: "18:00-19:00", Price: 20, Date: date, Surplus: 1, AllCount: 1},
				{AreaDetailID: 3622, StockID: 919, AreaName: "场地1", TimeSlot: "19:00-20:00", Price: 20, Date: date, Surplus: 1, AllCount: 1},
			}
		}
		out := make([]venue.AreaSlot, 0, len(raw))
		for _, s := range raw {
			if !bookedKeys[fmt.Sprintf("%d:%d", s.StockID, s.AreaDetailID)] {
				out = append(out, s)
			}
		}
		return out, nil
	}

	var orderSeq int
	api.submitFn = func(ctx context.Context, serviceID int, slots []venue.AreaSlot, captchaID string, slider venue.SliderResult) (*venue.BookingResult, error) {
		mu.Lock()
		defer mu.Unlock()
		if len(unpaidOrders) > 0 {
			return &venue.BookingResult{
				Success:   false,
				Message:   "您有未支付订单，请先支付",
				ErrorKind: venue.ErrKindAccountBlock,
			}, nil
		}
		if serviceID == 301 && len(slots) == 1 && slots[0].AreaDetailID == 3011 {
			bookedKeys["801:3011"] = true
			return &venue.BookingResult{
				Success:   false,
				Message:   "该场地已被预订",
				ErrorKind: venue.ErrKindSlotTaken,
			}, nil
		}
		orderSeq++
		oid := fmt.Sprintf("ORD-%d", orderSeq)
		var total float64
		for _, s := range slots {
			total += s.Price
			bookedKeys[fmt.Sprintf("%d:%d", s.StockID, s.AreaDetailID)] = true
		}
		unpaidOrders[oid] = true
		return &venue.BookingResult{
			Success: true,
			OrderID: oid,
			Price:   total,
			Message: "预订成功",
		}, nil
	}

	api.payFn = func(ctx context.Context, orderID, payPassword string) (*venue.PayResult, error) {
		mu.Lock()
		defer mu.Unlock()
		if payPassword != "654321" {
			return &venue.PayResult{Success: false, OrderID: orderID, PasswordNeeded: true, ErrorKind: "password_needed"}, nil
		}
		delete(unpaidOrders, orderID)
		paidHistory = append(paidHistory, orderID)
		return &venue.PayResult{Success: true, OrderID: orderID, PaidAmount: 40, Message: "一卡通自动支付成功"}, nil
	}

	eng, store, _, _ := newTestEngine(t, api, func() time.Time { return now })
	vstore := vault.NewStore(t.TempDir())
	_ = vstore.SetPayPassword("654321")
	eng.SetVault(vstore)

	st := store.Get().Settings
	st.AutoSolveCaptcha = true
	st.AutoPay = true
	_ = store.UpdateSettings(st)

	_, _ = store.UpsertRule(config.WatchRule{
		ID:                  "rule-tennis-two-times",
		Name:                "东南网球早+午两场",
		Enabled:             true,
		Priority:            1,
		VenueID:             301,
		VenueName:           "兴庆校区东南网球场",
		DateMode:            "fixed",
		FixedDate:           "2026-12-09",
		TimeSlots:           []string{"08:00-09:00", "14:00-15:00"},
		ConsecutiveHours:    1,
		FulfillAllTimeSlots: true,
		CourtPolicy: config.CourtPolicy{
			PreferredCourts:  []string{"场地1"},
			AllowAnyFallback: true,
			SameCourtMode:    "prefer_same",
		},
		Mode:          "watch",
		StopOnSuccess: true,
	})

	_, _ = store.UpsertRule(config.WatchRule{
		ID:               "rule-pickleball-2h",
		Name:             "雁塔匹克球晚间连订",
		Enabled:          true,
		Priority:         2,
		VenueID:          362,
		VenueName:        "雁塔校区财经田径场匹克球场",
		DateMode:         "fixed",
		FixedDate:        "2026-12-09",
		TimeSlots:        []string{"18:00-19:00", "19:00-20:00"},
		ConsecutiveHours: 2,
		CourtPolicy: config.CourtPolicy{
			PreferredCourts:  []string{"场地1"},
			AllowAnyFallback: true,
			SameCourtMode:    "require_same",
		},
		Mode:          "watch",
		StopOnSuccess: true,
	})

	for i := 0; i < 4; i++ {
		eng.runSingleTick(context.Background())
	}

	mu.Lock()
	defer mu.Unlock()
	if len(paidHistory) != 3 {
		t.Fatalf("expected all 3 demands (2 tennis times + 1 pickleball 2h) booked & paid, got %d (%v), bookedKeys=%v",
			len(paidHistory), paidHistory, bookedKeys)
	}
	if !bookedKeys["801:3012"] || !bookedKeys["814:3013"] || !bookedKeys["918:3621"] || !bookedKeys["919:3622"] {
		t.Fatalf("expected Tennis 08:00 场地2 (fallback), Tennis 14:00 场地1, and Pickleball 18:00-20:00 场地1 all booked! got %v", bookedKeys)
	}
	for _, r := range store.Get().Rules {
		if r.Enabled {
			t.Fatalf("expected rule %s to be disabled after all its time demands were fulfilled", r.ID)
		}
	}
}

func TestEngine_WhiteHorseRateLimitNoticeTriggersAdaptiveCooldown(t *testing.T) {
	cur := time.Date(2026, 12, 7, 8, 0, 0, 50_000_000, config.BeijingLoc)
	api := newFakeAPI()
	api.fetchFn = func(ctx context.Context, serviceID int, date string) ([]venue.AreaSlot, error) {
		return nil, &venue.NoticeError{Message: "请求频繁，稍后重试"}
	}

	eng, store, _, _ := newTestEngine(t, api, func() time.Time { return cur })
	_, _ = store.UpsertRule(config.WatchRule{
		ID: "sprint-rl", Enabled: true, Priority: 1, VenueID: 301, DateMode: "relative", RelativeDays: 2,
		TimeSlots: []string{"18:00-19:00"}, ConsecutiveHours: 1, CourtPolicy: config.CourtPolicy{AllowAnyFallback: true},
		Mode:         "sprint",
		SprintConfig: &config.SprintConfig{ReleaseDate: "2026-12-07", ReleaseTime: "08:00:00", PreWarmSeconds: 60, BurstSeconds: 60, BurstIntervalMs: 100, AfterBurst: "watch"},
	})

	delay := eng.runSingleTick(context.Background())
	if delay < 2500*time.Millisecond {
		t.Fatalf("expected adaptive cooldown >= 2.5s when WhiteHorse returns 请求频繁，稍后重试 during sprint, got %v", delay)
	}
}

func TestEngine_UnreleasedDateSprintWaitsQuietlyAndPinsTargetDateWhenConvertedToWatch(t *testing.T) {
	var mu sync.Mutex
	now := time.Date(2026, 12, 7, 16, 0, 0, 0, config.BeijingLoc)
	nowFn := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	var queriedDates []string
	api := newFakeAPI()
	api.fetchFn = func(ctx context.Context, serviceID int, date string) ([]venue.AreaSlot, error) {
		mu.Lock()
		queriedDates = append(queriedDates, date)
		mu.Unlock()
		return nil, nil
	}

	eng, store, _, _ := newTestEngine(t, api, nowFn)
	// Unreleased future date 2026-12-12 (advanceDay=4 -> releases on 2026-12-08 08:40:00)
	_, _ = store.UpsertRule(config.WatchRule{
		ID: "future-sprint", Name: "周六未放号预抢", Enabled: true, Priority: 1, VenueID: 42,
		DateMode: "relative", RelativeDays: 4,
		TimeSlots: []string{"19:00-20:00"}, ConsecutiveHours: 1,
		CourtPolicy:  config.CourtPolicy{AllowAnyFallback: true},
		Mode:         "sprint",
		SprintConfig: &config.SprintConfig{ReleaseDate: "2026-12-08", ReleaseTime: "08:40:00", PreWarmSeconds: 60, BurstSeconds: 60, BurstIntervalMs: 100, AfterBurst: "watch"},
	})

	// 1) Before release day (2026-12-07 16:00), sprint rule must NOT waste requests polling unreleased slots
	eng.runSingleTick(context.Background())
	mu.Lock()
	n0 := len(queriedDates)
	mu.Unlock()
	if n0 != 0 {
		t.Fatalf("expected 0 slot queries before release window, got %v", queriedDates)
	}

	// 2) At release burst (2026-12-08 08:40:00), queries exact target date 2026-12-12
	mu.Lock()
	now = time.Date(2026, 12, 8, 8, 40, 0, 0, config.BeijingLoc)
	mu.Unlock()
	eng.runSingleTick(context.Background())
	mu.Lock()
	if len(queriedDates) != 1 || queriedDates[0] != "2026-12-12" {
		mu.Unlock()
		t.Fatalf("expected sprint burst to query 2026-12-12, got %v", queriedDates)
	}
	mu.Unlock()

	// 3) After burst ends (2026-12-08 08:42:00), converts to watch AND stays pinned to 2026-12-12 even the next day (2026-12-09)
	mu.Lock()
	now = time.Date(2026, 12, 8, 8, 42, 0, 0, config.BeijingLoc)
	mu.Unlock()
	eng.runSingleTick(context.Background())

	mu.Lock()
	queriedDates = nil
	now = time.Date(2026, 12, 9, 10, 0, 0, 0, config.BeijingLoc)
	mu.Unlock()
	eng.runSingleTick(context.Background())
	mu.Lock()
	defer mu.Unlock()
	if len(queriedDates) != 1 || queriedDates[0] != "2026-12-12" {
		t.Fatalf("expected post-burst watch to stay pinned on 2026-12-12 across midnight, got %v", queriedDates)
	}
}

func TestEngine_SprintKeepsSelectedIntervalAndClearsRateLimitedSubmit(t *testing.T) {
	var mu sync.Mutex
	now := time.Date(2026, 12, 8, 8, 39, 59, 500_000_000, config.BeijingLoc)
	nowFn := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	api := newFakeAPI()
	api.fetchFn = func(ctx context.Context, serviceID int, date string) ([]venue.AreaSlot, error) {
		return nil, nil
	}

	eng, store, _, _ := newTestEngine(t, api, nowFn)
	_, _ = store.UpsertRule(config.WatchRule{
		ID: "taper-sprint", Name: "分段冲刺测试", Enabled: true, Priority: 1, VenueID: 42,
		DateMode: "fixed", FixedDate: "2026-12-12",
		TimeSlots: []string{"19:00-20:00"}, ConsecutiveHours: 1,
		CourtPolicy:  config.CourtPolicy{AllowAnyFallback: true},
		Mode:         "sprint",
		SprintConfig: &config.SprintConfig{ReleaseDate: "2026-12-08", ReleaseTime: "08:40:00", PreWarmSeconds: 60, BurstSeconds: 60, BurstIntervalMs: 350, AfterBurst: "watch"},
	})

	// 1) Pre-release early probe window (T-500ms) uses earlyProbeInterval = 700ms
	if delay := eng.runSingleTick(context.Background()); delay != 700*time.Millisecond {
		t.Fatalf("early probe delay = %v, want 700ms", delay)
	}

	// 2) First 10s of burst window (T+2s) uses configured 350ms
	mu.Lock()
	now = time.Date(2026, 12, 8, 8, 40, 2, 0, config.BeijingLoc)
	mu.Unlock()
	if delay := eng.runSingleTick(context.Background()); delay != 350*time.Millisecond {
		t.Fatalf("initial burst delay = %v, want 350ms", delay)
	}

	// 3) Later in the burst window (T+12s, T+50s) keeps the selected 350ms; no taper
	for _, sec := range []int{12, 50} {
		mu.Lock()
		now = time.Date(2026, 12, 8, 8, 40, sec, 0, config.BeijingLoc)
		mu.Unlock()
		if delay := eng.runSingleTick(context.Background()); delay != 350*time.Millisecond {
			t.Fatalf("burst delay at T+%ds = %v, want 350ms (no taper)", sec, delay)
		}
	}

	// 4) Rate-limited SubmitPendingBooking clears pending attempt instead of pausing as uncertain
	api.fetchFn = func(ctx context.Context, serviceID int, date string) ([]venue.AreaSlot, error) {
		return []venue.AreaSlot{{AreaDetailID: 1, StockID: 10, AreaName: "1号场", TimeSlot: "19:00-20:00", Price: 20, Date: date, Surplus: 1}}, nil
	}
	api.submitFn = func(ctx context.Context, serviceID int, slots []venue.AreaSlot, captchaID string, slider venue.SliderResult) (*venue.BookingResult, error) {
		return nil, &venue.RateLimitError{RetryAfter: 6 * time.Second, Message: "请求频繁，稍后重试"}
	}
	eng.runSingleTick(context.Background())
	pb := eng.Status().Pending
	if pb == nil {
		t.Fatalf("expected pending booking ready for captcha")
	}
	_, err := eng.SubmitPendingBooking(context.Background(), pb.PendingID, venue.SliderResult{})
	var rateErr *venue.RateLimitError
	if !errors.As(err, &rateErr) {
		t.Fatalf("expected RateLimitError from SubmitPendingBooking, got %v", err)
	}
	if eng.Status().State != StateAwaitingCaptcha {
		t.Fatalf("expected engine to remain in awaiting_captcha on rate-limit submit, got %s", eng.Status().State)
	}
	for _, r := range store.Get().Rules {
		if r.ID == "taper-sprint" && r.Progress != nil && r.Progress.State == "awaiting_confirmation" {
			t.Fatalf("rate-limited submit must not freeze rule in awaiting_confirmation: %+v", r.Progress)
		}
	}
}
