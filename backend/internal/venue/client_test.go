package venue

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"

	"xjtu-venue-genius/internal/auth"
	"xjtu-venue-genius/internal/session"
)

func toGBK(t *testing.T, s string) []byte {
	t.Helper()
	b, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(s))
	if err != nil {
		t.Fatalf("encode GBK: %v", err)
	}
	return b
}

func TestDecodeGBKFallback(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("page") == "1" {
			_, _ = w.Write(toGBK(t, `[{"id":42,"name":"思源活动中心羽毛球","address":"兴庆校区","advanceday":7,"advancenum":4}]`))
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	defer ts.Close()

	mgr := session.NewManager(t.TempDir())
	client := NewClient(mgr, auth.NewService(mgr, ts.URL), ts.URL)
	venues, err := client.FetchVenues(context.Background())
	if err != nil {
		t.Fatalf("FetchVenues failed: %v", err)
	}
	if len(venues) != 1 || venues[0].Name != "思源活动中心羽毛球" || venues[0].AdvanceNum != 4 {
		t.Fatalf("unexpected venues: %+v", venues)
	}
}

func TestFetchSlots_HTMLNoticeReturnsNoticeError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=gbk")
		_, _ = w.Write(toGBK(t, `<html><head><title>未到预订时间</title></head><body>请于8点后再试</body></html>`))
	}))
	defer ts.Close()

	mgr := session.NewManager(t.TempDir())
	client := NewClient(mgr, auth.NewService(mgr, ts.URL), ts.URL)
	_, err := client.FetchSlots(context.Background(), 42, "2026-12-05", false)
	var noticeErr *NoticeError
	if !errors.As(err, &noticeErr) {
		t.Fatalf("expected *NoticeError, got %T: %v", err, err)
	}
	if noticeErr.Message != "未到预订时间" {
		t.Fatalf("notice message = %q, want 未到预订时间", noticeErr.Message)
	}
}

func TestFetchVenues_JSONWithTextHTMLContentTypeSucceeds(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.URL.Query().Get("page") == "1" {
			_, _ = w.Write([]byte(`[{"id":42,"name":"思源羽毛球馆","advanceday":7,"advancenum":4}]`))
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	defer ts.Close()

	mgr := session.NewManager(t.TempDir())
	client := NewClient(mgr, auth.NewService(mgr, ts.URL), ts.URL)
	venues, err := client.FetchVenues(context.Background())
	if err != nil {
		t.Fatalf("expected JSON with text/html Content-Type to succeed, got err: %v", err)
	}
	if len(venues) != 1 || venues[0].ID != 42 {
		t.Fatalf("unexpected venues: %+v", venues)
	}
}

func TestFetchVenues_MalformedJSONReturnsError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{not-valid-json`))
	}))
	defer ts.Close()

	mgr := session.NewManager(t.TempDir())
	client := NewClient(mgr, auth.NewService(mgr, ts.URL), ts.URL)
	if _, err := client.FetchVenues(context.Background()); err == nil {
		t.Fatalf("expected error on malformed JSON response")
	}
}

func TestSubmitBooking_DoesNotRetry500AndDetectsStaleCaptchaEpoch(t *testing.T) {
	var attempts atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/web/yyuser/searchorder.html":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[]`))
		case "/gen":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"cap-epoch","captcha":{"backgroundImage":"a","sliderImage":"b","backgroundImageWidth":590,"backgroundImageHeight":360,"sliderImageWidth":110,"sliderImageHeight":360}}`))
		case "/web/order/tobook.html":
			attempts.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer ts.Close()

	mgr := session.NewManager(t.TempDir())
	client := NewClient(mgr, auth.NewService(mgr, ts.URL), ts.URL)

	res, err := client.SubmitBooking(context.Background(), 42, []AreaSlot{{StockID: 10, AreaDetailID: 1}}, "cap-500", SliderResult{})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if res.Success || attempts.Load() != 1 {
		t.Fatalf("HTTP 500 must not retry: attempts=%d res=%+v", attempts.Load(), res)
	}

	attempts.Store(0)
	capData, err := client.GenerateCaptcha(context.Background(), 42)
	if err != nil {
		t.Fatalf("GenerateCaptcha failed: %v", err)
	}
	mgr.BumpEpoch()
	res2, err := client.SubmitBooking(context.Background(), 42, []AreaSlot{{StockID: 10, AreaDetailID: 1}}, capData.ID, SliderResult{})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if res2.Success || res2.ErrorKind != ErrKindCaptcha || attempts.Load() != 0 {
		t.Fatalf("stale captcha epoch must be rejected before POST: attempts=%d res=%+v", attempts.Load(), res2)
	}
}

func TestFetchSlots_LoginPreRedirectReturnsAuthExpired(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/web/login/pre.html") {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<title>登录</title>`))
			return
		}
		http.Redirect(w, r, "/web/login/pre.html?continueurl=/web/product/findOkArea.html", http.StatusFound)
	}))
	defer ts.Close()

	mgr := session.NewManager(t.TempDir())
	client := NewClient(mgr, auth.NewService(mgr, ts.URL), ts.URL)
	_, err := client.FetchSlots(context.Background(), 42, "2026-12-05", false)
	if !errors.Is(err, ErrAuthExpired) {
		t.Fatalf("expected ErrAuthExpired, got %v", err)
	}
}

func TestBuildBookingParam_StockIDKeyAreaIDValue(t *testing.T) {
	slots := []AreaSlot{
		{StockID: 101, AreaDetailID: 11, AreaName: "1号场", Date: "2026-12-11", TimeSlot: "18:01-19:00"},
		{StockID: 102, AreaDetailID: 11, AreaName: "1号场", Date: "2026-12-11", TimeSlot: "19:01-20:00"},
	}
	raw, err := BuildBookingParam(42, slots)
	if err != nil {
		t.Fatalf("BuildBookingParam failed: %v", err)
	}
	var got struct {
		StockDetail map[string]string `json:"stockdetail"`
		VenueReason string            `json:"venueReason"`
		FileURL     string            `json:"fileUrl"`
		Address     string            `json:"address"`
	}
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatalf("unmarshal param failed: %v", err)
	}
	if got.StockDetail["101"] != "11" || got.StockDetail["102"] != "11" || got.Address != "42" {
		t.Fatalf("unexpected booking param: %s", raw)
	}
}

func TestGenerateCaptcha_ProbesOrderEndpointBeforeGen(t *testing.T) {
	var order []string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		order = append(order, r.URL.Path)
		switch r.URL.Path {
		case "/web/yyuser/searchorder.html":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[]`))
		case "/gen":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"cap-1","captcha":{"backgroundImage":"data:image/jpeg;base64,AAA","sliderImage":"data:image/png;base64,BBB","backgroundImageWidth":590,"backgroundImageHeight":360,"sliderImageWidth":110,"sliderImageHeight":360}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	mgr := session.NewManager(t.TempDir())
	client := NewClient(mgr, auth.NewService(mgr, ts.URL), ts.URL)
	capData, err := client.GenerateCaptcha(context.Background(), 42)
	if err != nil {
		t.Fatalf("GenerateCaptcha failed: %v", err)
	}
	if capData.ID != "cap-1" || capData.BgWidth != 590 {
		t.Fatalf("unexpected captcha: %+v", capData)
	}
	if len(order) != 2 || order[0] != "/web/yyuser/searchorder.html" || order[1] != "/gen" {
		t.Fatalf("expected probe before /gen, got sequence %v", order)
	}
}

func TestSubmitBooking_Retries404AndCaptchaQuirk(t *testing.T) {
	var attempts atomic.Int32
	var seenYZM string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/web/order/tobook.html" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = r.ParseForm()
		seenYZM = r.FormValue("yzm")
		n := attempts.Add(1)
		switch n {
		case 1:
			w.WriteHeader(http.StatusNotFound)
		case 2:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"result":"100","message":"验证码有误"}`))
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"result":"2","message":"预订成功","object":{"orderid":"ORD123","price":40}}`))
		}
	}))
	defer ts.Close()

	mgr := session.NewManager(t.TempDir())
	client := NewClient(mgr, auth.NewService(mgr, ts.URL), ts.URL)
	res, err := client.SubmitBooking(context.Background(), 42, []AreaSlot{{StockID: 10, AreaDetailID: 1}}, "cap-xyz", SliderResult{
		BgImageWidth:      260,
		SliderImageHeight: 158,
		StartSlidingTime:  "2026-12-03T08:00:00Z",
		EntSlidingTime:    "2026-12-03T08:00:01Z",
		TrackList:         []TrackPoint{{X: 0, Y: 0, Type: "down", T: 900}, {X: 120, Y: 1, Type: "up", T: 1450}},
	})
	if err != nil {
		t.Fatalf("SubmitBooking error: %v", err)
	}
	if !res.Success || res.OrderID != "ORD123" || res.Price != 40 {
		t.Fatalf("unexpected booking result: %+v", res)
	}
	if attempts.Load() != 3 {
		t.Fatalf("expected 3 attempts, got %d", attempts.Load())
	}
	if !strings.Contains(seenYZM, "synjonescap-xyzsynjoneshttp://202.117.17.144:8071") || !strings.Contains(seenYZM, `"entSlidingTime"`) {
		t.Fatalf("unexpected yzm payload: %s", seenYZM)
	}
}

func TestSubmitBooking_StopsRetryIfLoginEpochChanged(t *testing.T) {
	var attempts atomic.Int32
	mgr := session.NewManager(t.TempDir())
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		mgr.BumpEpoch()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"result":"100","message":"验证码有误"}`))
	}))
	defer ts.Close()

	client := NewClient(mgr, auth.NewService(mgr, ts.URL), ts.URL)
	res, err := client.SubmitBooking(context.Background(), 42, []AreaSlot{{StockID: 10, AreaDetailID: 1}}, "cap-1", SliderResult{})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if res.Success || attempts.Load() != 1 {
		t.Fatalf("should stop after epoch change: res=%+v attempts=%d", res, attempts.Load())
	}
}

func TestClassifyBookingError(t *testing.T) {
	if got := ClassifyBookingError("100", "该时段已被预订"); got != ErrKindSlotTaken {
		t.Fatalf("got %q, want %q", got, ErrKindSlotTaken)
	}
	if got := ClassifyBookingError("100", "您有未支付订单，请先支付"); got != ErrKindAccountBlock {
		t.Fatalf("got %q, want %q", got, ErrKindAccountBlock)
	}
	if got := ClassifyBookingError("100", "验证码错误"); got != ErrKindCaptcha {
		t.Fatalf("got %q, want %q", got, ErrKindCaptcha)
	}
	if got := ClassifyBookingError("100", "系统繁忙"); got != ErrKindUnknown {
		t.Fatalf("got %q, want %q", got, ErrKindUnknown)
	}
}

func TestFetchOrders_HandlesArrayRowsObjectNull(t *testing.T) {
	bodies := []string{
		`[{"orderid":"O1","status":0,"price":40,"createdate":"2026-12-03 10:00","orderdetail":[{"price":40,"serviceid":"42","service":{"name":"思源羽毛球"},"stock":{"s_date":"2026-12-05","time_no":"18:00-19:00"},"stockdetail":{"sname":"3号场"}}]}]`,
		`{"rows":[{"orderid":"O2","status":1,"price":20}],"total":1}`,
		`{"object":null}`,
	}
	idx := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(bodies[idx]))
	}))
	defer ts.Close()

	mgr := session.NewManager(t.TempDir())
	client := NewClient(mgr, auth.NewService(mgr, ts.URL), ts.URL)

	p0, err := client.FetchOrders(context.Background(), 1, 20)
	if err != nil || len(p0.Orders) != 1 || p0.Orders[0].OrderID != "O1" || p0.Orders[0].VenueName != "思源羽毛球" {
		t.Fatalf("case 0 failed: page=%+v err=%v", p0, err)
	}
	idx = 1
	p1, err := client.FetchOrders(context.Background(), 1, 20)
	if err != nil || len(p1.Orders) != 1 || p1.Orders[0].OrderID != "O2" {
		t.Fatalf("case 1 failed: page=%+v err=%v", p1, err)
	}
	idx = 2
	p2, err := client.FetchOrders(context.Background(), 1, 20)
	if err != nil || len(p2.Orders) != 0 {
		t.Fatalf("case 2 failed: page=%+v err=%v", p2, err)
	}
}

func TestProbeClockOffset(t *testing.T) {
	serverTime := time.Now().UTC().Add(2 * time.Second).Truncate(time.Second)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Date", serverTime.Format(http.TimeFormat))
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	mgr := session.NewManager(t.TempDir())
	client := NewClient(mgr, auth.NewService(mgr, ts.URL), ts.URL)
	offset, err := client.ProbeClockOffset(context.Background())
	if err != nil {
		t.Fatalf("ProbeClockOffset failed: %v", err)
	}
	if offset < 500*time.Millisecond || offset > 4*time.Second {
		t.Fatalf("unexpected clock offset: %v", offset)
	}
}

func TestFetchOrders_SilentReloginOnExpiredVenueSession(t *testing.T) {
	var orderCalls atomic.Int32
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/web/yyuser/searchorder.html":
			orderCalls.Add(1)
			if c, err := r.Cookie("SESSION"); err == nil && c.Value == "recovered-sess" {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`[{"orderid":"O-RECOVERED","status":0,"price":20}]`))
				return
			}
			http.Redirect(w, r, "/web/login/pre.html", http.StatusFound)
		case "/web/login/pre.html":
			_, _ = w.Write([]byte(`<title>登录</title>`))
		case "/web/index.html":
			http.SetCookie(w, &http.Cookie{Name: "SESSION", Value: "recovered-sess", Path: "/web/"})
			_, _ = w.Write([]byte(`<input type="hidden" id="userno" value="000100000001"/>`))
		}
	}))
	defer ts.Close()

	mgr := session.NewManager(t.TempDir())
	client := NewClient(mgr, auth.NewService(mgr, ts.URL), ts.URL)

	page, err := client.FetchOrders(context.Background(), 1, 20)
	if err != nil {
		t.Fatalf("expected FetchOrders to recover via SilentRelogin, got err: %v", err)
	}
	if len(page.Orders) != 1 || page.Orders[0].OrderID != "O-RECOVERED" || orderCalls.Load() != 2 {
		t.Fatalf("unexpected page=%+v orderCalls=%d", page, orderCalls.Load())
	}
}

func TestDoAjaxGet_RetriesSingleTransientDrop(t *testing.T) {
	var hits atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
					return
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"id":301,"name":"兴庆校区东南网球场","advanceday":3,"advancenum":2}]`))
	}))
	defer ts.Close()

	mgr := session.NewManager(t.TempDir())
	client := NewClient(mgr, auth.NewService(mgr, ts.URL), ts.URL)
	venues, err := client.FetchVenues(context.Background())
	if err != nil {
		t.Fatalf("expected FetchVenues to recover from single transient drop, got err: %v", err)
	}
	if len(venues) != 1 || venues[0].ID != 301 || hits.Load() != 2 {
		t.Fatalf("unexpected venues=%+v hits=%d", venues, hits.Load())
	}
}

