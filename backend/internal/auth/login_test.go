package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"xjtu-venue-genius/internal/session"
)

func testRSAPubPEM(t *testing.T) string {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatalf("rsa key: %v", err)
	}
	der, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatalf("marshal pub: %v", err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
}

func TestHasUserNo(t *testing.T) {
	if HasUserNo(`<html><input id="userno" value="" /></html>`) {
		t.Fatalf("empty userno must be false")
	}
	if HasUserNo(`<html><input value="" id="userno" /></html>`) {
		t.Fatalf("empty userno before id must be false")
	}
	if HasUserNo(`<html><div id="userno"></div><input value="other" /></html>`) {
		t.Fatalf("neighboring input value must not count as userno")
	}
	if !HasUserNo(`<html><input id="userno" value="2213000001" /></html>`) {
		t.Fatalf("populated userno must be true")
	}
	if !HasUserNo(`<html><input type="hidden" value="000100000001" id="userno"/></html>`) {
		t.Fatalf("populated userno before id must be true")
	}
	if HasUserNo(`<html>no user field</html>`) {
		t.Fatalf("missing userno must be false")
	}
}

func TestSilentReloginWithoutMemoryPassword(t *testing.T) {
	mgr := session.NewManager(t.TempDir())
	svc := NewService(mgr, "http://127.0.0.1:1")
	err := svc.SilentRelogin(context.Background())
	if !errors.Is(err, ErrNoMemoryPassword) {
		t.Fatalf("expected ErrNoMemoryPassword, got %v", err)
	}
}

func TestIsSessionAlive_IndexAndSearchOrderFallback(t *testing.T) {
	mode := "logged_out"
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/web/index.html":
			switch mode {
			case "index_ok":
				_, _ = w.Write([]byte(`<input type="hidden" id="userno" value="000100000001"/>`))
			case "logged_out":
				_, _ = w.Write([]byte(`<input type="hidden" id="userno" value=""/>`))
			case "no_userno_field_but_orders_ok":
				_, _ = w.Write([]byte(`<html><body>welcome</body></html>`))
			case "expired":
				http.Redirect(w, r, "/web/login/pre.html?continueurl=/web/index.html", http.StatusFound)
			}
		case "/web/login/pre.html":
			_, _ = w.Write([]byte(`<title>登录</title>`))
		case "/web/product/productData.html":
			// Real server always returns public venue JSON even when logged out!
			_, _ = w.Write([]byte(`[{"id":1,"name":"思源羽毛球"}]`))
		case "/web/yyuser/searchorder.html":
			if mode == "no_userno_field_but_orders_ok" || mode == "index_ok" {
				_, _ = w.Write([]byte(`[]`))
			} else {
				http.Redirect(w, r, "/web/login/pre.html?continueurl=/web/yyuser/searchorder.html", http.StatusFound)
			}
		}
	}))
	defer ts.Close()

	mgr := session.NewManager(t.TempDir())
	svc := NewService(mgr, ts.URL)

	mode = "logged_out"
	if svc.IsSessionAlive(context.Background()) {
		t.Fatalf("expected NOT alive when userno is empty even though productData.html returns public JSON")
	}

	mode = "index_ok"
	if !svc.IsSessionAlive(context.Background()) {
		t.Fatalf("expected alive when index has userno")
	}

	mode = "no_userno_field_but_orders_ok"
	if !svc.IsSessionAlive(context.Background()) {
		t.Fatalf("expected alive via authenticated searchorder.html JSON fallback")
	}

	mode = "expired"
	if svc.IsSessionAlive(context.Background()) {
		t.Fatalf("expected not alive on /web/login/pre.html redirect")
	}
}

func TestPostCASRaw_SafetyVerifyAndAccountChoiceNotSwallowedAsCaptcha(t *testing.T) {
	pubPEM := testRSAPubPEM(t)
	postMode := "safety"

	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/oauth/authorize":
			http.Redirect(w, r, ts.URL+"/cas/login?login.xjtu.edu.cn=1", http.StatusFound)
		case r.URL.Path == "/cas/login" && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(`<form id="fm1"><input name="execution" value="exec-init-1"/></form>`))
		case r.URL.Path == "/cas/jwt/publicKey":
			_, _ = w.Write([]byte(pubPEM))
		case r.URL.Path == "/cas/mfa/detect":
			_, _ = w.Write([]byte(`{"code":0,"data":{"need":false,"state":"st-0"}}`))
		case r.URL.Path == "/cas/login" && r.Method == http.MethodPost:
			if postMode == "safety" {
				// Real CAS Safety Verify page also uses <form id="fm1"> + execution + no el-alert!
				_, _ = w.Write([]byte(`<html><head><title>Safety Verify</title></head><body>
					<form id="fm1" method="post">
						<input type="hidden" name="secState" value="sec-987"/>
						<input type="hidden" name="execution" value="exec-sec-2"/>
						<input type="hidden" name="_eventId" value="submit"/>
						<input type="hidden" name="submit" value="Login1"/>
					</form>
				</body></html>`))
				return
			}
			if postMode == "choice" {
				_, _ = w.Write([]byte(`<html><body>
					<form id="fm1" method="post">
						<div class="account-wrap"><span class="name">研究生</span><el-radio label="2213000001"></el-radio></div>
						<div class="account-wrap"><span class="name">本科生</span><el-radio label="2190000001"></el-radio></div>
						<input type="hidden" name="execution" value="exec-choice-3"/>
					</form>
				</body></html>`))
				return
			}
		}
	}))
	defer ts.Close()

	mgr := session.NewManager(t.TempDir())
	svc := NewService(mgr, ts.URL)
	svc.casBaseURL = ts.URL
	svc.oauthURL = ts.URL + "/oauth/authorize"

	postMode = "safety"
	err := svc.Login(context.Background(), "2213000001", "pass123", "")
	var mfaErr *MFANeededError
	if !errors.As(err, &mfaErr) || !mfaErr.IsSafetyVerify || mfaErr.State != "sec-987" {
		t.Fatalf("expected SafetyVerify MFANeededError(sec-987), got %T: %v", err, err)
	}

	postMode = "choice"
	err = svc.Login(context.Background(), "2213000001", "pass123", "")
	var choiceErr *AccountChoiceNeededError
	if !errors.As(err, &choiceErr) || len(choiceErr.Choices) != 2 {
		t.Fatalf("expected AccountChoiceNeededError with 2 choices, got %T: %v", err, err)
	}
}

func TestLogin_InitialSafetyVerifyAndMFADetectFlow(t *testing.T) {
	pubPEM := testRSAPubPEM(t)
	oauthLanding := "initial_safety"
	var oauthGetCount int
	var postedExecution, postedMFAState, postedTrustAgent string

	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/oauth/authorize":
			oauthGetCount++
			http.Redirect(w, r, ts.URL+"/cas/login?login.xjtu.edu.cn=1", http.StatusFound)
		case r.URL.Path == "/cas/login" && r.Method == http.MethodGet:
			if oauthLanding == "initial_safety" {
				_, _ = w.Write([]byte(`<html><head><title>Safety Verify</title></head><body>
					<form id="fm1" method="post">
						<input type="hidden" name="secState" value="sec-init-55"/>
						<input type="hidden" name="execution" value="exec-init-55"/>
						<input type="hidden" name="_eventId" value="submit"/>
					</form>
				</body></html>`))
				return
			}
			_, _ = w.Write([]byte(`<form id="fm1"><input name="execution" value="exec-mfa-1"/></form>`))
		case r.URL.Path == "/cas/jwt/publicKey":
			_, _ = w.Write([]byte(pubPEM))
		case r.URL.Path == "/cas/mfa/detect":
			_, _ = w.Write([]byte(`{"code":0,"data":{"need":true,"state":"mfa-st-77"}}`))
		case r.URL.Path == "/cas/mfa/initByType/securephone":
			_, _ = w.Write([]byte(`{"code":0,"data":{"gid":"gid-77","attestServerUrl":"` + ts.URL + `","securePhone":"131****6682"}}`))
		case r.URL.Path == "/api/guard/securephone/valid":
			_, _ = w.Write([]byte(`{"code":0,"data":{"status":2}}`))
		case r.URL.Path == "/cas/login" && r.Method == http.MethodPost:
			_ = r.ParseForm()
			postedExecution = r.FormValue("execution")
			postedMFAState = r.FormValue("mfaState")
			postedTrustAgent = r.FormValue("trustAgent")
			http.SetCookie(w, &http.Cookie{Name: "JSESSIONID", Value: "web-sess-77", Path: "/web"})
			http.Redirect(w, r, ts.URL+"/web/index.html", http.StatusFound)
		case r.URL.Path == "/web/index.html":
			if c, err := r.Cookie("JSESSIONID"); err == nil && c.Value == "web-sess-77" {
				_, _ = w.Write([]byte(`<input type="hidden" id="userno" value="000100000001"/>`))
			} else {
				_, _ = w.Write([]byte(`<input type="hidden" id="userno" value=""/>`))
			}
		}
	}))
	defer ts.Close()

	dir := t.TempDir()
	mgr := session.NewManager(dir)
	svc := NewService(mgr, ts.URL)
	svc.casBaseURL = ts.URL
	svc.oauthURL = ts.URL + "/oauth/authorize"

	// 1. Initial OAuth landing directly on Safety Verify page
	err := svc.Login(context.Background(), "2213000001", "pass123", "")
	var mfaErr *MFANeededError
	if !errors.As(err, &mfaErr) || !mfaErr.IsSafetyVerify || mfaErr.State != "sec-init-55" {
		t.Fatalf("expected initial SafetyVerify MFANeededError, got %T: %v", err, err)
	}

	// 2. Normal login hitting detectMFA(need=true) -> InitMFA -> VerifyMFACode(trustDevice=true)
	oauthLanding = "normal"
	oauthGetCount = 0
	err = svc.Login(context.Background(), "2213000001", "pass123", "")
	if !errors.As(err, &mfaErr) || mfaErr.IsSafetyVerify || mfaErr.State != "mfa-st-77" {
		t.Fatalf("expected MFAFlowMFA MFANeededError(mfa-st-77), got %T: %v", err, err)
	}
	if _, err := svc.InitMFA(context.Background(), "securephone"); err != nil {
		t.Fatalf("InitMFA: %v", err)
	}
	if err := svc.VerifyMFACode(context.Background(), "123456", true); err != nil {
		t.Fatalf("VerifyMFACode: %v", err)
	}
	if oauthGetCount != 1 {
		t.Fatalf("expected MFA completion to reuse initial CAS execution without re-opening oauthURL, oauthGetCount=%d", oauthGetCount)
	}
	if postedExecution != "exec-mfa-1" || postedMFAState != "mfa-st-77" || postedTrustAgent != "true" {
		t.Fatalf("unexpected CAS POST after MFA: exec=%q state=%q trustAgent=%q", postedExecution, postedMFAState, postedTrustAgent)
	}

	// Reload cookies into fresh session.Manager and verify IsSessionAlive stays true!
	reloadedMgr := session.NewManager(dir)
	if err := reloadedMgr.LoadCookies(); err != nil {
		t.Fatalf("LoadCookies: %v", err)
	}
	reloadedSvc := NewService(reloadedMgr, ts.URL)
	if !reloadedSvc.IsSessionAlive(context.Background()) {
		t.Fatalf("expected reloaded manager to preserve /web JSESSIONID and keep session alive")
	}
}

func TestSilentRelogin_UsesCASTGCCookieWithoutMemoryPassword(t *testing.T) {
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/web/index.html":
			if c, err := r.Cookie("SESSION"); err == nil && c.Value == "fresh-venue-sess" {
				_, _ = w.Write([]byte(`<input type="hidden" id="userno" value="000100000001"/>`))
				return
			}
			_, _ = w.Write([]byte(`<input type="hidden" id="userno" value=""/>`))
		case "/web/yyuser/searchorder.html":
			if c, err := r.Cookie("SESSION"); err == nil && c.Value == "fresh-venue-sess" {
				_, _ = w.Write([]byte(`[]`))
				return
			}
			http.Redirect(w, r, "/web/login/pre.html", http.StatusFound)
		case "/web/login/pre.html":
			_, _ = w.Write([]byte(`<title>登录</title>`))
		case "/oauth/authorize":
			http.Redirect(w, r, ts.URL+"/cas/login?service=venue", http.StatusFound)
		case "/cas/login":
			if c, err := r.Cookie("TGC"); err == nil && c.Value == "valid-tgc" {
				http.Redirect(w, r, ts.URL+"/web/cas/oauth2url.html?code=ok", http.StatusFound)
				return
			}
			_, _ = w.Write([]byte(`<form id="fm1"><input name="execution" value="e1"/></form>`))
		case "/web/cas/oauth2url.html":
			http.SetCookie(w, &http.Cookie{Name: "SESSION", Value: "fresh-venue-sess", Path: "/web/"})
			http.Redirect(w, r, ts.URL+"/web/index.html", http.StatusFound)
		}
	}))
	defer ts.Close()

	mgr := session.NewManager(t.TempDir())
	casURL, _ := http.NewRequest(http.MethodGet, ts.URL+"/cas/login", nil)
	mgr.Client().GetClient().Jar.SetCookies(casURL.URL, []*http.Cookie{
		{Name: "TGC", Value: "valid-tgc", Path: "/cas"},
	})

	svc := NewService(mgr, ts.URL)
	svc.casBaseURL = ts.URL
	svc.oauthURL = ts.URL + "/oauth/authorize"

	if mgr.HasMemoryPassword() {
		t.Fatal("precondition: must not have memory password")
	}
	if err := svc.SilentRelogin(context.Background()); err != nil {
		t.Fatalf("expected SilentRelogin via CAS TGC to succeed without memory password, got: %v", err)
	}
	if !mgr.IsLoggedIn() || !svc.IsSessionAlive(context.Background()) {
		t.Fatalf("expected session alive and loggedIn=true after TGC SSO relogin")
	}
}

func TestSafetyVerifySubmitTargetsOriginalURL(t *testing.T) {
	var postedPath string
	var postedSecState string
	var postedExec string
	var validCalled bool

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/guard/securephone/valid":
			validCalled = true
			_, _ = w.Write([]byte(`{"code":0,"data":{"status":2}}`))
		case r.URL.Path == "/cas/safety-trigger" && r.Method == http.MethodPost:
			_ = r.ParseForm()
			postedPath = r.URL.Path
			postedSecState = r.FormValue("secState")
			postedExec = r.FormValue("execution")
			http.Redirect(w, r, "/web/index.html", http.StatusFound)
		case r.URL.Path == "/web/index.html":
			_, _ = w.Write([]byte(`<input name="userno" value="2213000001">`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ts.Close()

	mgr := session.NewManager(t.TempDir())
	svc := NewService(mgr, ts.URL)
	svc.setSafetyStateForTest(&MFAInfo{
		Type:            "securephone",
		State:           "sec-state-xyz",
		GID:             "gid-123",
		AttestServerURL: ts.URL,
		Flow:            MFAFlowSec,
	}, ts.URL+"/cas/safety-trigger", "exec-999", "sec-state-xyz")

	if err := svc.VerifyMFACode(context.Background(), "123456", false); err != nil {
		t.Fatalf("VerifyMFACode failed: %v", err)
	}
	if !validCalled {
		t.Fatalf("expected /api/guard/securephone/valid to be called")
	}
	if postedPath != "/cas/safety-trigger" || postedSecState != "sec-state-xyz" || !strings.EqualFold(postedExec, "exec-999") {
		t.Fatalf("unexpected safety POST: path=%q secState=%q exec=%q", postedPath, postedSecState, postedExec)
	}
}

func TestSilentRelogin_ConcurrentSingleflightCallsSSOOnce(t *testing.T) {
	var oauthHits atomic.Int32
	var alive atomic.Int32

	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/web/index.html":
			if alive.Load() == 1 {
				_, _ = w.Write([]byte(`<input id="userno" value="2213000001"/>`))
			} else {
				_, _ = w.Write([]byte(`<input id="userno" value=""/>`))
			}
		case "/web/yyuser/searchorder.html":
			if alive.Load() == 1 {
				_, _ = w.Write([]byte(`[]`))
			} else {
				http.Redirect(w, r, "/web/login/pre.html", http.StatusFound)
			}
		case "/oauth":
			oauthHits.Add(1)
			alive.Store(1)
			http.Redirect(w, r, ts.URL+"/web/index.html", http.StatusFound)
		}
	}))
	defer ts.Close()

	mgr := session.NewManager(t.TempDir())
	casU, _ := url.Parse(ts.URL + "/cas/login")
	mgr.Client().GetClient().Jar.SetCookies(casU, []*http.Cookie{{Name: "TGC", Value: "valid-tgc", Path: "/cas"}})

	svc := NewService(mgr, ts.URL)
	svc.casBaseURL = ts.URL
	svc.oauthURL = ts.URL + "/oauth"

	errCh := make(chan error, 6)
	for i := 0; i < 6; i++ {
		go func() {
			errCh <- svc.SilentRelogin(context.Background())
		}()
	}
	for i := 0; i < 6; i++ {
		if err := <-errCh; err != nil {
			t.Fatalf("SilentRelogin failed: %v", err)
		}
	}
	if oauthHits.Load() != 1 {
		t.Fatalf("expected singleflight SilentRelogin to hit /oauth once, got %d", oauthHits.Load())
	}
}

func TestCompleteLoginAfterMFA_FailureClearsConsumedMFAState(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer ts.Close()

	mgr := session.NewManager(t.TempDir())
	mgr.SetCredentials("2213000001", "pwd")
	svc := NewService(mgr, ts.URL)
	svc.casBaseURL = ts.URL
	svc.mu.Lock()
	svc.captchaCASURL = ts.URL + "/cas/login"
	svc.captchaExecution = "exec-1"
	svc.currentMFA = &MFAInfo{State: "single-use-mfa-state", GID: "gid-1", Flow: MFAFlowMFA}
	svc.pendingMFAState = "single-use-mfa-state"
	svc.mu.Unlock()

	// Preload dummy RSA pubkey check bypass or let publicKey endpoint return invalid -> even if publicKey or postCASRaw fails, consumed MFA state must be cleared!
	_ = svc.completeLoginAfterMFA(context.Background())

	svc.mu.Lock()
	remCur := svc.currentMFA
	remPend := svc.pendingMFAState
	svc.mu.Unlock()
	if remCur != nil || remPend != "" {
		t.Fatalf("consumed single-use MFA state must be cleared on post-MFA failure, got cur=%+v pend=%q", remCur, remPend)
	}
}

func TestIsSessionAlive_RetriesTransientConnectionDrop(t *testing.T) {
	var hits atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if n == 1 {
			if hj, ok := w.(http.Hijacker); ok {
				conn, _, err := hj.Hijack()
				if err == nil {
					_ = conn.Close()
					return
				}
			}
		}
		_, _ = w.Write([]byte(`<input type="hidden" id="userno" value="000100000001"/>`))
	}))
	defer ts.Close()

	mgr := session.NewManager(t.TempDir())
	svc := NewService(mgr, ts.URL)
	if !svc.IsSessionAlive(context.Background()) {
		t.Fatalf("expected IsSessionAlive to recover from transient connection drop (hits=%d)", hits.Load())
	}
	if hits.Load() != 2 {
		t.Fatalf("expected 2 hits, got %d", hits.Load())
	}
}

func TestLogin_StaleOAuthLandingResetsCookiesAndReachesCAS(t *testing.T) {
	var oauthHits atomic.Int32
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/oauth":
			oauthHits.Add(1)
			if c, err := r.Cookie("STALE_OAUTH"); err == nil && c.Value == "1" {
				// Simulate stale OAuth cookie bouncing straight to oauth2url.html without establishing venue session
				http.Redirect(w, r, ts.URL+"/web/cas/oauth2url.html?code=STALE", http.StatusFound)
				return
			}
			// After cookie reset, redirect to CAS login page (using login.xjtu.edu.cn query marker or cas path)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<form id="fm1"><input type="hidden" name="execution" value="e1s1"/></form>`))
		case "/web/cas/oauth2url.html":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`<html>stale code</html>`))
		case "/web/index.html", "/web/yyuser/searchorder.html":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`<input id="userno" value=""/>`))
		}
	}))
	defer ts.Close()

	mgr := session.NewManager(t.TempDir())
	u, _ := url.Parse(ts.URL + "/oauth")
	mgr.Client().GetClient().Jar.SetCookies(u, []*http.Cookie{{Name: "STALE_OAUTH", Value: "1", Path: "/"}})

	svc := NewService(mgr, ts.URL)
	svc.casBaseURL = ts.URL
	svc.oauthURL = ts.URL + "/oauth"

	err := svc.Login(context.Background(), "2213000001", "pwd", "")
	// Once it resets cookies and reaches CAS form, it will try /cas/jwt/publicKey (which 404s on this stub) — NOT "未跳转到CAS登录页"!
	if err != nil && strings.Contains(err.Error(), "未跳转到CAS登录页") {
		t.Fatalf("expected Login to reset stale OAuth cookies and reach CAS form instead of failing with %v", err)
	}
	if oauthHits.Load() < 2 {
		t.Fatalf("expected /oauth to be retried after resetting stale cookies, got hits=%d", oauthHits.Load())
	}
}

func TestPostCASRaw_RecognizesUserNoFromRedirectBodyAndDetectsRateLimit(t *testing.T) {
	var indexGetCount atomic.Int32
	rateLimited := false
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cas/login":
			http.Redirect(w, r, ts.URL+"/web/cas/oauth2url.html?code=OK", http.StatusFound)
		case "/web/cas/oauth2url.html":
			if rateLimited {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("请求频繁，稍后重试"))
				return
			}
			http.Redirect(w, r, ts.URL+"/web/index.html", http.StatusFound)
		case "/web/index.html":
			n := indexGetCount.Add(1)
			if n > 1 {
				// Simulate WhiteHorse per-session burst throttle if a 2nd GET /web/index.html fires 1ms later!
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("请求频繁，稍后重试"))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`<input type="hidden" id="userno" value="000100000001"/>`))
		}
	}))
	defer ts.Close()

	mgr := session.NewManager(t.TempDir())
	svc := NewService(mgr, ts.URL)
	if err := svc.postCASRaw(context.Background(), ts.URL+"/cas/login", "2213000001", "enc", "e1s1", "", "fp", "", "true"); err != nil {
		t.Fatalf("expected postCASRaw to succeed directly from redirect landing userno without redundant GET, got err: %v", err)
	}
	if indexGetCount.Load() != 1 {
		t.Fatalf("expected exactly 1 GET /web/index.html (from 302 redirect), got %d", indexGetCount.Load())
	}

	rateLimited = true
	err := svc.postCASRaw(context.Background(), ts.URL+"/cas/login", "2213000001", "enc", "e1s1", "", "fp", "", "true")
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("expected ErrRateLimited when WhiteHorse returns 请求频繁，稍后重试, got: %v", err)
	}
}


