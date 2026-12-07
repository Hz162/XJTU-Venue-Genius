package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"xjtu-venue-genius/internal/venue"
)

// fakeProbeAPI 记录调用并按脚本返回。
type fakeProbeAPI struct {
	mu sync.Mutex

	captchas  []*venue.CaptchaData
	capCalls  int
	slots     []venue.AreaSlot
	slotCalls int
	venues    []venue.Venue
	venueCalls int

	submitResults []*venue.BookingResult
	submitErrs    []error
	submitCalls   int
	submitTracks  []venue.SliderResult

	cancelCalls   int
	cancelOrderIDs []string
}

func (f *fakeProbeAPI) GenerateCaptcha(ctx context.Context, serviceID int) (*venue.CaptchaData, error) {
	if f.capCalls >= len(f.captchas) {
		return nil, fmt.Errorf("no more captchas")
	}
	c := f.captchas[f.capCalls]
	f.capCalls++
	return c, nil
}

func (f *fakeProbeAPI) FetchVenues(ctx context.Context) ([]venue.Venue, error) {
	f.venueCalls++
	return f.venues, nil
}

func (f *fakeProbeAPI) FetchSlots(ctx context.Context, serviceID int, date string, includeLocked bool) ([]venue.AreaSlot, error) {
	f.slotCalls++
	return f.slots, nil
}

func (f *fakeProbeAPI) SubmitBooking(ctx context.Context, serviceID int, slots []venue.AreaSlot, captchaID string, slider venue.SliderResult) (*venue.BookingResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	i := f.submitCalls
	f.submitCalls++
	f.submitTracks = append(f.submitTracks, slider)
	if i >= len(f.submitResults) {
		return nil, fmt.Errorf("no scripted result")
	}
	return f.submitResults[i], f.submitErrs[i]
}

func (f *fakeProbeAPI) CancelOrder(ctx context.Context, orderID string) (*venue.OrderActionResult, error) {
	f.cancelCalls++
	f.cancelOrderIDs = append(f.cancelOrderIDs, orderID)
	return &venue.OrderActionResult{Success: true, Message: "ok"}, nil
}

func fixtureCaptchaP(id string) *venue.CaptchaData {
	return fixtureCaptcha(id)
}

func TestPickFullSlot(t *testing.T) {
	// 钳位陷阱：status==1 时 surplus 被 fetchSlotAction 钳到 >=1，满时段 Surplus 可能是 1
	t.Run("picks UsingNum>=AllCount despite surplus=1 clamp", func(t *testing.T) {
		slots := []venue.AreaSlot{
			{AllCount: 1, UsingNum: 1, Surplus: 1, AreaName: "full"},
			{AllCount: 10, UsingNum: 3, Surplus: 7, AreaName: "open"},
		}
		got := pickFullSlot(slots)
		if got == nil || got.AreaName != "full" {
			t.Fatalf("expected full slot picked, got %+v", got)
		}
	})

	t.Run("skips allCount=0 and non-full", func(t *testing.T) {
		slots := []venue.AreaSlot{
			{AllCount: 0, UsingNum: 0},
			{AllCount: 10, UsingNum: 3},
		}
		if got := pickFullSlot(slots); got != nil {
			t.Fatalf("expected nil, got %+v", got)
		}
	})

	t.Run("nil when none full", func(t *testing.T) {
		if got := pickFullSlot([]venue.AreaSlot{{AllCount: 5, UsingNum: 2}}); got != nil {
			t.Fatalf("expected nil, got %+v", got)
		}
	})
}

func TestRunProbeBaselineFails(t *testing.T) {
	// 错轨基线：满时段上错轨必须返回 captcha 类错误；返回 slot_taken 说明
	// 服务器先验库存，probe 判定口径失效。
	fake := &fakeProbeAPI{
		venues: []venue.Venue{{ID: 42, Name: "测试馆"}},
		slots: []venue.AreaSlot{
			{AreaDetailID: 1, StockID: 11, AllCount: 1, UsingNum: 1, Surplus: 1, ServiceID: "42", Date: "2026-12-07", TimeSlot: "08:00-09:00"},
		},
		captchas: []*venue.CaptchaData{fixtureCaptchaP("cap-b1")},
		submitResults: []*venue.BookingResult{
			{Success: false, Message: "该时段已被预订", ErrorKind: venue.ErrKindSlotTaken},
		},
		submitErrs: []error{nil},
	}
	opts := &options{n: 3, intervalMS: 0, venueID: 42, date: "2026-12-07"}
	var out strings.Builder
	_, err := runProbe(context.Background(), fake, opts, &out)
	if err == nil {
		t.Fatal("expected error when baseline wrong-track passes captcha")
	}
	if fake.submitCalls != 1 {
		t.Fatalf("baseline should stop after 1 submit, got %d", fake.submitCalls)
	}
	if !strings.Contains(err.Error(), "基线") {
		t.Fatalf("error should mention baseline, got: %v", err)
	}
}

func TestRunProbeNormal(t *testing.T) {
	// 3 次尝试：cap-1 margin 口径（141）过、cap-2 raw 口径（150）败、cap-3 margin 过
	// fixture 缺口在 150，margin=9 → raw=150 margin=141
	full := venue.AreaSlot{AreaDetailID: 1, StockID: 11, AllCount: 1, UsingNum: 1, Surplus: 1, ServiceID: "42", Date: "2026-12-07", TimeSlot: "08:00-09:00"}
	captchaErr := &venue.BookingResult{Success: false, Message: "验证码有误", ErrorKind: venue.ErrKindCaptcha}
	takenErr := &venue.BookingResult{Success: false, Message: "该时段已被预订", ErrorKind: venue.ErrKindSlotTaken}

	fake := &fakeProbeAPI{
		venues: []venue.Venue{{ID: 42, Name: "测试馆"}},
		slots:  []venue.AreaSlot{full},
		captchas: []*venue.CaptchaData{
			fixtureCaptchaP("cap-1"), fixtureCaptchaP("cap-2"), fixtureCaptchaP("cap-3"),
			fixtureCaptchaP("cap-baseline"),
		},
		// 基线错轨 → captcha 错误；随后 auto 轮转 raw/margin/raw：
		// raw 败（captcha）、margin 过（slot_taken）、raw 败（captcha）
		submitResults: []*venue.BookingResult{captchaErr, captchaErr, takenErr, captchaErr},
		submitErrs:    []error{nil, nil, nil, nil},
	}
	opts := &options{n: 3, intervalMS: 0, venueID: 42, date: "2026-12-07", offset: "auto"}
	var out strings.Builder
	report, err := runProbe(context.Background(), fake, opts, &out)
	if err != nil {
		t.Fatalf("runProbe: %v", err)
	}
	if fake.submitCalls != 4 { // 1 基线 + 3 尝试
		t.Fatalf("expected 4 submits, got %d", fake.submitCalls)
	}
	if fake.cancelCalls != 0 {
		t.Fatalf("no cancels expected, got %d", fake.cancelCalls)
	}
	if report.BaselineOK != true {
		t.Fatal("baseline should be OK")
	}
	if len(report.Attempts) != 3 {
		t.Fatalf("expected 3 attempts, got %d", len(report.Attempts))
	}
	// auto 轮转：第 1 次 raw、第 2 次 margin、第 3 次 raw
	if report.Attempts[0].Offset != "raw" || report.Attempts[1].Offset != "margin" || report.Attempts[2].Offset != "raw" {
		t.Fatalf("auto offsets wrong: %v", report.Attempts)
	}
	// raw 全败、margin 全过（在此夹具下 margin=141≠缺口 150 应该败？注意：
	// 假 API 按**脚本**返回而非按轨迹判定——cap-2 margin 脚本为 taken=过）
	if report.Attempts[1].Outcome != "passed" {
		t.Fatalf("attempt 2 should pass, got %s", report.Attempts[1].Outcome)
	}
	if report.Attempts[0].Outcome != "failed" || report.Attempts[2].Outcome != "failed" {
		t.Fatalf("raw attempts should fail per script: %v %v", report.Attempts[0].Outcome, report.Attempts[2].Outcome)
	}
	// 最后一轨的最终 x 必须等于所提交口径的位移
	last := fake.submitTracks[3].TrackList[len(fake.submitTracks[3].TrackList)-1]
	if last.X != 150 { // submit 0=基线，attempt 3（raw 口径）→ x=150
		t.Fatalf("raw track final x = %d, want 150", last.X)
	}
}

func TestRunProbeUnexpectedSuccess(t *testing.T) {
	full := venue.AreaSlot{AreaDetailID: 1, StockID: 11, AllCount: 1, UsingNum: 1, Surplus: 1, ServiceID: "42", Date: "2026-12-07", TimeSlot: "08:00-09:00"}
	captchaErr := &venue.BookingResult{Success: false, Message: "验证码有误", ErrorKind: venue.ErrKindCaptcha}
	fake := &fakeProbeAPI{
		venues: []venue.Venue{{ID: 42}},
		slots:  []venue.AreaSlot{full},
		captchas: []*venue.CaptchaData{fixtureCaptchaP("cap-b"), fixtureCaptchaP("cap-1")},
		submitResults: []*venue.BookingResult{
			captchaErr,
			{Success: true, OrderID: "ORD-999", Message: "预订成功"},
		},
		submitErrs: []error{nil, nil},
	}
	opts := &options{n: 1, intervalMS: 0, venueID: 42, date: "2026-12-07", offset: "raw"}
	var out strings.Builder
	report, err := runProbe(context.Background(), fake, opts, &out)
	if err != nil {
		t.Fatalf("runProbe: %v", err)
	}
	if fake.cancelCalls != 1 {
		t.Fatalf("unexpected success must trigger cancel, got %d", fake.cancelCalls)
	}
	if len(fake.cancelOrderIDs) == 1 && fake.cancelOrderIDs[0] != "ORD-999" {
		t.Fatalf("cancel wrong order id: %v", fake.cancelOrderIDs)
	}
	if report.UnexpectedSuccess != 1 {
		t.Fatalf("unexpectedSuccess = %d", report.UnexpectedSuccess)
	}
}

func TestRunProbeNoFullSlot(t *testing.T) {
	fake := &fakeProbeAPI{
		venues: []venue.Venue{{ID: 42}},
		slots:  []venue.AreaSlot{{AllCount: 10, UsingNum: 3, Surplus: 7}},
	}
	opts := &options{n: 3, intervalMS: 0, venueID: 42, date: "2026-12-07"}
	var out strings.Builder
	_, err := runProbe(context.Background(), fake, opts, &out)
	if err == nil || !strings.Contains(err.Error(), "满时段") {
		t.Fatalf("expected no-full-slot error, got: %v", err)
	}
	if fake.capCalls != 0 {
		t.Fatalf("should not fetch captcha without full slot, got %d", fake.capCalls)
	}
}

var _ = errors.New
