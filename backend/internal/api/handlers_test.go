package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"xjtu-venue-genius/internal/auth"
	"xjtu-venue-genius/internal/config"
	"xjtu-venue-genius/internal/engine"
	"xjtu-venue-genius/internal/session"
	"xjtu-venue-genius/internal/vault"
	"xjtu-venue-genius/internal/venue"
)

type stubVenueAPI struct {
	payFn func(ctx context.Context, orderID, payPassword string) (*venue.PayResult, error)
}

func (s *stubVenueAPI) FetchVenues(ctx context.Context) ([]venue.Venue, error) {
	return []venue.Venue{{ID: 42, Name: "思源羽毛球", AdvanceDay: 7, AdvanceNum: 4}}, nil
}
func (s *stubVenueAPI) FetchSlots(ctx context.Context, serviceID int, date string, includeLocked bool) ([]venue.AreaSlot, error) {
	return []venue.AreaSlot{{AreaDetailID: 1, StockID: 10, AreaName: "3号场", TimeSlot: "18:00-19:00", Price: 20, Date: date, Surplus: 1, ServiceID: "42"}}, nil
}
func (s *stubVenueAPI) GenerateCaptcha(ctx context.Context, serviceID int) (*venue.CaptchaData, error) {
	return &venue.CaptchaData{ID: "cap-1", BackgroundImage: "data:image/jpeg;base64,AAA", SliderImage: "data:image/png;base64,BBB", BgWidth: 590, BgHeight: 360, SliderWidth: 110, SliderHeight: 360}, nil
}
func (s *stubVenueAPI) SubmitBooking(ctx context.Context, serviceID int, slots []venue.AreaSlot, captchaID string, slider venue.SliderResult) (*venue.BookingResult, error) {
	return &venue.BookingResult{Success: true, OrderID: "ORD-1", Price: 20, Message: "预订成功", PaymentURL: "http://pay/ORD-1"}, nil
}
func (s *stubVenueAPI) FetchOrders(ctx context.Context, page, pageSize int) (*venue.OrderPage, error) {
	return &venue.OrderPage{Orders: []venue.OrderInfo{}, Page: page, PageSize: pageSize, OAuthLoginURL: "http://oauth"}, nil
}
func (s *stubVenueAPI) CancelOrder(ctx context.Context, orderID string) (*venue.OrderActionResult, error) {
	return &venue.OrderActionResult{Success: true, Message: "取消成功"}, nil
}
func (s *stubVenueAPI) PayOrder(ctx context.Context, orderID, payPassword string) (*venue.PayResult, error) {
	if s.payFn != nil {
		return s.payFn(ctx, orderID, payPassword)
	}
	return &venue.PayResult{Success: true, OrderID: orderID, PaidAmount: 20, Message: "支付成功"}, nil
}
func (s *stubVenueAPI) ProbeClockOffset(ctx context.Context) (time.Duration, error) { return 0, nil }
func (s *stubVenueAPI) PaymentURL(orderID string) string                            { return "http://pay/" + orderID }
func (s *stubVenueAPI) OAuthLoginURL() string                                       { return "http://oauth" }

func newTestServer(t *testing.T) (*httptest.Server, *engine.Broadcaster, *engine.Engine, *session.Manager) {
	t.Helper()
	dir := t.TempDir()
	store, err := config.Load(dir)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	mgr := session.NewManager(dir)
	authSvc := auth.NewService(mgr, "http://127.0.0.1:1")
	bc := engine.NewBroadcaster()
	vapi := &stubVenueAPI{}
	eng := engine.New(store, mgr, authSvc, vapi, bc, nil)

	router := NewRouter(RouterDeps{
		Store:       store,
		Session:     mgr,
		Auth:        authSvc,
		Venue:       vapi,
		Engine:      eng,
		Broadcaster: bc,
		Version:     "test",
		MockMode:    true,
	})
	ts := httptest.NewServer(router)
	t.Cleanup(ts.Close)
	return ts, bc, eng, mgr
}

func TestHealthAndAuthStatus(t *testing.T) {
	ts, _, _, _ := newTestServer(t)
	resp, err := http.Get(ts.URL + "/api/health")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("health failed: resp=%v err=%v", resp, err)
	}
	var h map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&h)
	resp.Body.Close()
	if h["ok"] != true || h["mock"] != true {
		t.Fatalf("unexpected health payload: %+v", h)
	}

	aresp, err := http.Get(ts.URL + "/api/auth/status")
	if err != nil || aresp.StatusCode != 200 {
		t.Fatalf("auth status failed: %v", err)
	}
	var st map[string]any
	_ = json.NewDecoder(aresp.Body).Decode(&st)
	aresp.Body.Close()
	if _, ok := st["hasMemoryPassword"]; !ok {
		t.Fatalf("auth status missing hasMemoryPassword: %+v", st)
	}
}

func TestRulesCRUDAndValidation(t *testing.T) {
	ts, _, _, _ := newTestServer(t)

	badResp, _ := http.Post(ts.URL+"/api/rules", "application/json", strings.NewReader(`{"name":"bad"}`))
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid rule, got %d", badResp.StatusCode)
	}
	badResp.Body.Close()

	body := `{"name":"晚间羽毛球","enabled":true,"priority":1,"venueId":42,"venueName":"思源羽毛球","dateMode":"relative","relativeDays":2,"timeSlots":["18:00-19:00","19:00-20:00"],"consecutiveHours":2,"courtPolicy":{"preferredCourts":["3号场"],"allowAnyFallback":true,"sameCourtMode":"prefer_same"},"mode":"watch","stopOnSuccess":true}`
	createResp, err := http.Post(ts.URL+"/api/rules", "application/json", strings.NewReader(body))
	if err != nil || createResp.StatusCode != http.StatusOK {
		t.Fatalf("create rule failed: resp=%v err=%v", createResp, err)
	}
	var created config.WatchRule
	_ = json.NewDecoder(createResp.Body).Decode(&created)
	createResp.Body.Close()
	if created.ID == "" {
		t.Fatalf("expected rule ID")
	}

	listResp, _ := http.Get(ts.URL + "/api/rules")
	var rules []config.WatchRule
	_ = json.NewDecoder(listResp.Body).Decode(&rules)
	listResp.Body.Close()
	if len(rules) != 1 {
		t.Fatalf("expected 1 rule, got %d", len(rules))
	}

	req, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/rules/"+created.ID, nil)
	delResp, _ := http.DefaultClient.Do(req)
	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("delete failed: %d", delResp.StatusCode)
	}
	delResp.Body.Close()
}

func TestManualPrepareConflictReturns409(t *testing.T) {
	ts, _, _, _ := newTestServer(t)
	payload := `{"venueId":42,"venueName":"思源羽毛球","date":"2026-12-05","slots":[{"areaDetailId":1,"stockId":10,"areaName":"3号场","timeSlot":"18:00-19:00","price":20,"date":"2026-12-05","surplus":1}]}`
	r1, err := http.Post(ts.URL+"/api/booking/prepare", "application/json", strings.NewReader(payload))
	if err != nil || r1.StatusCode != http.StatusOK {
		t.Fatalf("first prepare failed: resp=%v err=%v", r1, err)
	}
	var pb engine.PendingBooking
	_ = json.NewDecoder(r1.Body).Decode(&pb)
	r1.Body.Close()

	r2, err := http.Post(ts.URL+"/api/booking/prepare", "application/json", strings.NewReader(payload))
	if err != nil || r2.StatusCode != http.StatusConflict {
		t.Fatalf("second prepare expected 409 Conflict, got %v err=%v", r2.StatusCode, err)
	}
	r2.Body.Close()

	cResp, _ := http.Post(ts.URL+"/api/booking/"+pb.PendingID+"/cancel", "application/json", bytes.NewBufferString(`{"tryBackup":false}`))
	if cResp.StatusCode != http.StatusOK {
		t.Fatalf("cancel failed: %d", cResp.StatusCode)
	}
	cResp.Body.Close()
}

func TestSSEStreamsMatchReadyEvent(t *testing.T) {
	ts, bc, _, _ := newTestServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("SSE connect failed: %v", err)
	}
	defer resp.Body.Close()

	go func() {
		time.Sleep(50 * time.Millisecond)
		bc.Publish(engine.Event{Type: "match_ready", Data: map[string]any{"pendingId": "pend-test"}})
	}()

	scanner := bufio.NewScanner(resp.Body)
	sawEvent := false
	for scanner.Scan() {
		line := scanner.Text()
		if strings.Contains(line, "event: match_ready") {
			sawEvent = true
			break
		}
	}
	if !sawEvent {
		t.Fatalf("did not receive match_ready SSE event")
	}
}

func TestLogoutStopsEngineAndClearsSession(t *testing.T) {
	ts, _, _, mgr := newTestServer(t)
	mgr.SetCredentials("2213000001", "pw")
	mgr.SetLoggedIn(true)

	resp, err := http.Post(ts.URL+"/api/auth/logout", "application/json", nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("logout failed: %v", err)
	}
	resp.Body.Close()

	if mgr.IsLoggedIn() || mgr.HasMemoryPassword() {
		t.Fatalf("session not cleared after logout")
	}
}

func TestCORSBlocksArbitraryExternalOrigin(t *testing.T) {
	ts, _, _, _ := newTestServer(t)
	req, _ := http.NewRequest(http.MethodOptions, ts.URL+"/api/orders", nil)
	req.Header.Set("Origin", "https://evil.example.com")
	req.Header.Set("Access-Control-Request-Method", "GET")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("CORS preflight request failed: %v", err)
	}
	resp.Body.Close()
	if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("external origin must NOT be allowed by CORS, got %q", got)
	}
}

type fakeAuth struct {
	alive      bool
	loginErr   error
	loginCalls int
	mgr        *session.Manager
}

func (f *fakeAuth) IsSessionAlive(ctx context.Context) bool { return f.alive }
func (f *fakeAuth) Login(ctx context.Context, account, password, captcha string) error {
	f.loginCalls++
	if f.loginErr != nil {
		return f.loginErr
	}
	f.mgr.SetCredentials(account, password)
	f.mgr.SetLoggedIn(true)
	f.alive = true
	return nil
}
func (f *fakeAuth) FetchCaptcha(ctx context.Context) ([]byte, string, error) {
	return []byte("img"), "image/jpeg", nil
}
func (f *fakeAuth) InitMFA(ctx context.Context, mfaType string) (*auth.MFAInitResult, error) {
	return &auth.MFAInitResult{Target: "138****0000", Type: mfaType}, nil
}
func (f *fakeAuth) SendMFACode(ctx context.Context) error { return nil }
func (f *fakeAuth) VerifyMFACode(ctx context.Context, code string, trustDevice bool) error {
	f.mgr.SetLoggedIn(true)
	f.alive = true
	return nil
}
func (f *fakeAuth) ChooseAccount(ctx context.Context, label string) error {
	f.mgr.SetLoggedIn(true)
	f.alive = true
	return nil
}
func (f *fakeAuth) OAuthLoginURL() string { return "http://oauth" }

func TestAutoLoginFromVaultAndCircuitBreakerAndLogoutWipe(t *testing.T) {
	dir := t.TempDir()
	store, err := config.Load(dir)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	vstore := vault.NewStore(dir)
	if err := vstore.SaveAuth("2213000001", "good-pwd"); err != nil {
		t.Fatalf("SaveAuth: %v", err)
	}
	if err := vstore.SetPayPassword("123456"); err != nil {
		t.Fatalf("SetPayPassword: %v", err)
	}

	mgr := session.NewManager(dir)
	fa := &fakeAuth{alive: false, mgr: mgr}
	vapi := &stubVenueAPI{}
	bc := engine.NewBroadcaster()
	eng := engine.New(store, mgr, nil, vapi, bc, nil)
	eng.SetVault(vstore)

	ts := httptest.NewServer(NewRouter(RouterDeps{
		Store:       store,
		Vault:       vstore,
		Session:     mgr,
		Auth:        fa,
		Venue:       vapi,
		Engine:      eng,
		Broadcaster: bc,
		MockMode:    true,
	}))
	defer ts.Close()

	// 1) Dead session + saved vault credentials -> probe=1 auto-logs in!
	r1, err := http.Get(ts.URL + "/api/auth/status?probe=1")
	if err != nil || r1.StatusCode != http.StatusOK {
		t.Fatalf("probe 1 failed: %v", err)
	}
	var st1 map[string]any
	_ = json.NewDecoder(r1.Body).Decode(&st1)
	r1.Body.Close()
	if st1["loggedIn"] != true || st1["sessionAlive"] != true || fa.loginCalls != 1 {
		t.Fatalf("expected auto-login success on probe=1, got st=%+v loginCalls=%d", st1, fa.loginCalls)
	}

	// 2) Simulate session expiry + transient network error: 3 strikes trips circuit breaker!
	fa.alive = false
	mgr.SetLoggedIn(false)
	fa.loginCalls = 0
	fa.loginErr = context.DeadlineExceeded

	r2, err := http.Get(ts.URL + "/api/auth/status?probe=1")
	if err != nil {
		t.Fatalf("probe 2 failed: %v", err)
	}
	var st2 map[string]any
	_ = json.NewDecoder(r2.Body).Decode(&st2)
	r2.Body.Close()
	if st2["loggedIn"] != false || st2["autoLoginFallback"] != true {
		t.Fatalf("expected autoLoginFallback=true after 3 failed retries, got %+v", st2)
	}
	if fa.loginCalls != 3 {
		t.Fatalf("expected 3 retry attempts before tripping circuit breaker, got %d", fa.loginCalls)
	}

	// Subsequent probe must NOT hammer Login while circuit breaker is open.
	r3, _ := http.Get(ts.URL + "/api/auth/status?probe=1")
	r3.Body.Close()
	if fa.loginCalls != 3 {
		t.Fatalf("circuit breaker failed to block extra auto-login attempt (calls=%d)", fa.loginCalls)
	}

	// 3) Manual login succeeds -> resets circuit breaker and persists new credentials.
	fa.loginErr = nil
	loginResp, err := http.Post(ts.URL+"/api/auth/login", "application/json", strings.NewReader(`{"account":"2213000001","password":"new-good-pwd"}`))
	if err != nil || loginResp.StatusCode != http.StatusOK {
		t.Fatalf("manual login failed: resp=%v err=%v", loginResp, err)
	}
	loginResp.Body.Close()
	if vstore.Status().AutoLoginFailCount != 0 {
		t.Fatal("expected AutoLoginFailCount reset to 0 after manual login")
	}

	// 4) Logout clears session, vault (both login & pay passwords), and rememberedAccount.
	loResp, err := http.Post(ts.URL+"/api/auth/logout", "application/json", nil)
	if err != nil || loResp.StatusCode != http.StatusOK {
		t.Fatalf("logout failed: %v", err)
	}
	loResp.Body.Close()
	vst := vstore.Status()
	if vst.HasLoginCredentials || vst.HasPayPassword {
		t.Fatalf("expected vault cleared on logout, got %+v", vst)
	}
	if store.Get().RememberedAccount != "" {
		t.Fatalf("expected RememberedAccount cleared on logout, got %q", store.Get().RememberedAccount)
	}
}

func TestVaultPayPasswordAndOrderPayEndpoints(t *testing.T) {
	dir := t.TempDir()
	store, _ := config.Load(dir)
	vstore := vault.NewStore(dir)
	mgr := session.NewManager(dir)
	var receivedPIN string
	vapi := &stubVenueAPI{
		payFn: func(ctx context.Context, orderID, payPassword string) (*venue.PayResult, error) {
			receivedPIN = payPassword
			return &venue.PayResult{Success: true, OrderID: orderID, PaidAmount: 30, Message: "支付成功"}, nil
		},
	}
	bc := engine.NewBroadcaster()
	eng := engine.New(store, mgr, nil, vapi, bc, nil)
	eng.SetVault(vstore)

	ts := httptest.NewServer(NewRouter(RouterDeps{
		Store:       store,
		Vault:       vstore,
		Session:     mgr,
		Auth:        &fakeAuth{alive: true, mgr: mgr},
		Venue:       vapi,
		Engine:      eng,
		Broadcaster: bc,
		MockMode:    true,
	}))
	defer ts.Close()

	// Invalid PIN rejected with 400
	badReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/vault/pay-password", strings.NewReader(`{"payPassword":"abc"}`))
	badReq.Header.Set("Content-Type", "application/json")
	badResp, _ := http.DefaultClient.Do(badReq)
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid PIN, got %d", badResp.StatusCode)
	}
	badResp.Body.Close()

	// Valid PIN stored and never leaked in GET /api/vault/status
	okReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/vault/pay-password", strings.NewReader(`{"payPassword":"246810"}`))
	okReq.Header.Set("Content-Type", "application/json")
	okResp, _ := http.DefaultClient.Do(okReq)
	if okResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for valid PIN, got %d", okResp.StatusCode)
	}
	okResp.Body.Close()

	stResp, _ := http.Get(ts.URL + "/api/vault/status")
	var rawBuf bytes.Buffer
	_, _ = rawBuf.ReadFrom(stResp.Body)
	stResp.Body.Close()
	if strings.Contains(rawBuf.String(), "246810") {
		t.Fatalf("/api/vault/status leaked PIN: %s", rawBuf.String())
	}

	// POST /api/orders/ORD-99/pay uses vault PIN when omitted
	payResp1, err := http.Post(ts.URL+"/api/orders/ORD-99/pay", "application/json", strings.NewReader(`{}`))
	if err != nil || payResp1.StatusCode != http.StatusOK {
		t.Fatalf("pay order 1 failed: resp=%v err=%v", payResp1, err)
	}
	payResp1.Body.Close()
	if receivedPIN != "246810" {
		t.Fatalf("expected vault PIN 246810 used, got %q", receivedPIN)
	}

	// POST /api/orders/ORD-100/pay with explicit PIN + savePassword=true updates vault
	payResp2, err := http.Post(ts.URL+"/api/orders/ORD-100/pay", "application/json", strings.NewReader(`{"payPassword":"112233","savePassword":true}`))
	if err != nil || payResp2.StatusCode != http.StatusOK {
		t.Fatalf("pay order 2 failed: resp=%v err=%v", payResp2, err)
	}
	payResp2.Body.Close()
	creds, _ := vstore.Load()
	if creds.PayPassword != "112233" {
		t.Fatalf("expected vault updated to 112233 on savePassword=true, got %q", creds.PayPassword)
	}

	// If stored vault PIN later fails with wrong_password, handlePayOrder must clear it from vault!
	vapi.payFn = func(ctx context.Context, orderID, payPassword string) (*venue.PayResult, error) {
		return &venue.PayResult{
			Success:        false,
			OrderID:        orderID,
			PasswordNeeded: true,
			ErrorKind:      "wrong_password",
			Message:        "一卡通支付密码错误",
		}, nil
	}
	payResp3, err := http.Post(ts.URL+"/api/orders/ORD-101/pay", "application/json", strings.NewReader(`{}`))
	if err != nil || payResp3.StatusCode != http.StatusOK {
		t.Fatalf("pay order 3 failed: %v", err)
	}
	payResp3.Body.Close()
	if vstore.Status().HasPayPassword {
		t.Fatal("expected handlePayOrder to clear stored vault PIN when server rejects it as wrong_password")
	}
}

func TestAutoLogin_RateLimitStopsRetryWithoutIncrementingVaultFailCount(t *testing.T) {
	dir := t.TempDir()
	store, _ := config.Load(dir)
	vstore := vault.NewStore(dir)
	_ = vstore.SaveAuth("2213000001", "good-pwd")

	mgr := session.NewManager(dir)
	fa := &fakeAuth{alive: false, loginErr: auth.ErrRateLimited, mgr: mgr}
	vapi := &stubVenueAPI{}
	bc := engine.NewBroadcaster()
	eng := engine.New(store, mgr, nil, vapi, bc, nil)

	ts := httptest.NewServer(NewRouter(RouterDeps{
		Store:       store,
		Vault:       vstore,
		Session:     mgr,
		Auth:        fa,
		Venue:       vapi,
		Engine:      eng,
		Broadcaster: bc,
		MockMode:    true,
	}))
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/api/auth/status?probe=1")
	if err != nil {
		t.Fatalf("probe failed: %v", err)
	}
	var st map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&st)
	resp.Body.Close()

	if fa.loginCalls != 1 {
		t.Fatalf("expected auto-login to stop after 1 rate-limited call instead of hammering WAF, got %d calls", fa.loginCalls)
	}
	if vstore.Status().AutoLoginFailCount != 0 || st["autoLoginFallback"] == true {
		t.Fatalf("gateway rate-limit must NOT increment vault fail counter or trip circuit breaker! vault=%+v st=%+v", vstore.Status(), st)
	}
}

type rateLimitedCheckerAuth struct {
	*fakeAuth
	checkErr error
}

func (a *rateLimitedCheckerAuth) CheckSessionAlive(ctx context.Context) (bool, error) {
	return a.alive, a.checkErr
}

func TestAuthStatusProbeRateLimitSkipsAutoLogin(t *testing.T) {
	dir := t.TempDir()
	store, _ := config.Load(dir)
	vstore := vault.NewStore(dir)
	_ = vstore.SaveAuth("2213000001", "good-pwd")

	mgr := session.NewManager(dir)
	mgr.SetLoggedIn(true)
	fa := &rateLimitedCheckerAuth{
		fakeAuth: &fakeAuth{alive: false, mgr: mgr},
		checkErr: auth.ErrRateLimited,
	}
	vapi := &stubVenueAPI{}
	bc := engine.NewBroadcaster()
	eng := engine.New(store, mgr, nil, vapi, bc, nil)

	ts := httptest.NewServer(NewRouter(RouterDeps{
		Store:       store,
		Vault:       vstore,
		Session:     mgr,
		Auth:        fa,
		Venue:       vapi,
		Engine:      eng,
		Broadcaster: bc,
		MockMode:    true,
	}))
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/api/auth/status?probe=1")
	if err != nil {
		t.Fatalf("probe failed: %v", err)
	}
	var st map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&st)
	resp.Body.Close()

	if fa.loginCalls != 0 {
		t.Fatalf("probe rate-limit must skip auto-login completely, got %d login calls", fa.loginCalls)
	}
	if st["loggedIn"] != true || vstore.Status().AutoLoginFailCount != 0 {
		t.Fatalf("probe rate-limit must preserve existing login state and failCount, got st=%+v vault=%+v", st, vstore.Status())
	}
}


