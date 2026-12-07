package venue

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"xjtu-venue-genius/internal/session"
)

type fakePayEnv struct {
	venueSrv        *httptest.Server
	cashierSrv      *httptest.Server
	transAmtYuan    string
	spNonPwdLimit   string
	scanPass        string
	isKeyou         string
	quotaExhausted  bool
	expectedPwd     string
	paid            atomic.Bool
	commonPayCalls  atomic.Int32
	lastReceivedPwd atomic.Value
}

func newFakePayEnv(t *testing.T, transAmtYuan, spNonPwdLimit, scanPass, expectedPwd string, quotaExhausted bool) *fakePayEnv {
	t.Helper()
	env := &fakePayEnv{
		transAmtYuan:   transAmtYuan,
		spNonPwdLimit:  spNonPwdLimit,
		scanPass:       scanPass,
		isKeyou:        "0",
		quotaExhausted: quotaExhausted,
		expectedPwd:    expectedPwd,
	}

	cashierMux := http.NewServeMux()
	cashierMux.HandleFunc("/Order/CreateOrder", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		if r.FormValue("sign") != "RSA-SIGN-OK" || r.FormValue("thirdorderid") == "" {
			http.Error(w, "bad sign", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!DOCTYPE html><html><head><script type="text/javascript">
var iskeyou = %q;
var scanpass = %q;
</script></head><body>
<span id="transAmtInput">%s</span>
<form method="POST" id="form1">
  <input type="hidden" id="txtorderid" name="orderid" value="M20261207000104" />
  <input type="hidden" name="payid" id="payid" />
  <input type="hidden" name="param1" id="param1" />
  <input type="hidden" name="passwd" id="txtpass" />
  <input type="hidden" name="paytype" id="paytype" />
  <input type="hidden" name="isnotice" value="1" />
</form>
<div class="payitem" style="display:none;">
  <li><span spsinglelimit="400" spnonpwdlimit="%s" intername="phonep" tag="000" payid="1">电子账户(电子钱包)</span></li>
</div>
</body></html>`, env.isKeyou, env.scanPass, env.transAmtYuan, env.spNonPwdLimit)
	})

	cashierMux.HandleFunc("/Pay/CommonMobilePay", func(w http.ResponseWriter, r *http.Request) {
		env.commonPayCalls.Add(1)
		_ = r.ParseForm()
		pwd := r.FormValue("passwd")
		env.lastReceivedPwd.Store(pwd)
		if r.FormValue("orderid") != "M20261207000104" || r.FormValue("payid") != "1" || r.FormValue("param1") != "000" || r.FormValue("paytype") != "phonep" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte("invalid form1 params"))
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if env.quotaExhausted && pwd == "" {
			_, _ = w.Write([]byte(`<html><body>支付失败密码不能为空</body></html>`))
			return
		}
		if env.expectedPwd != "" && pwd != env.expectedPwd {
			_, _ = w.Write([]byte(`<html><body>支付密码错误</body></html>`))
			return
		}
		env.paid.Store(true)
		_, _ = w.Write([]byte(`<html><body>支付成功！交易成功</body></html>`))
	})
	env.cashierSrv = httptest.NewServer(cashierMux)
	t.Cleanup(env.cashierSrv.Close)

	venueMux := http.NewServeMux()
	venueMux.HandleFunc("/web/pay/paymentPlatform/showpay.html", func(w http.ResponseWriter, r *http.Request) {
		oid := r.URL.Query().Get("orderid")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<input type="hidden" id="userno" value="000100000001"/>
<form id="form" action="%s/Order/CreateOrder" method="post">
  <input type="hidden" name="tranamt" value="199.9800"/>
  <input type="hidden" name="account" value="255774"/>
  <input type="hidden" name="sno" value="2233710045"/>
  <input type="hidden" name="toaccount" value="1001116"/>
  <input type="hidden" name="thirdsystem" value="changguanyuding"/>
  <input type="hidden" name="thirdorderid" value="%s"/>
  <input type="hidden" name="ordertype" value="phone"/>
  <input type="hidden" name="sign" value="RSA-SIGN-OK"/>
  <input type="hidden" name="orderdesc" value="ydfwpt"/>
  <input type="hidden" name="praram1" value=""/>
  <input type="hidden" name="thirdurl" value=""/>
</form>`, env.cashierSrv.URL, oid)
	})
	venueMux.HandleFunc("/web/yyuser/searchorder.html", func(w http.ResponseWriter, r *http.Request) {
		status := 0
		if env.paid.Load() {
			status = 1
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		fmt.Fprintf(w, `[{"orderid":"1796618539592770","status":%d,"price":%s,"createdate":"2026-12-07 12:00:00","orderdetail":[{"stock":{"s_date":"2026-12-07","time_no":"18:00-19:00"},"stockdetail":{"sname":"场地1"},"service":{"name":"健身房"}}]}]`, status, env.transAmtYuan)
	})
	env.venueSrv = httptest.NewServer(venueMux)
	t.Cleanup(env.venueSrv.Close)
	return env
}

func TestPayOrder_ExemptBelowLimitNoPasswordNeeded(t *testing.T) {
	env := newFakePayEnv(t, "1.9998", "30", "0", "", false)
	mgr := session.NewManager(t.TempDir())
	cli := NewClient(mgr, nil, env.venueSrv.URL)

	res, err := cli.PayOrder(context.Background(), "1796618539592770", "")
	if err != nil {
		t.Fatalf("PayOrder error: %v", err)
	}
	if !res.Success || res.PasswordNeeded {
		t.Fatalf("expected exempt payment success, got %+v", res)
	}
	if gotPwd, _ := env.lastReceivedPwd.Load().(string); gotPwd != "" {
		t.Fatalf("expected empty passwd for exempt order, got %q", gotPwd)
	}
}

func TestPayOrder_AboveLimitRequiresSixDigitPassword(t *testing.T) {
	env := newFakePayEnv(t, "40.00", "30", "0", "123456", false)
	mgr := session.NewManager(t.TempDir())
	cli := NewClient(mgr, nil, env.venueSrv.URL)

	// Missing password -> returns PasswordNeeded without hitting CommonMobilePay.
	resMissing, err := cli.PayOrder(context.Background(), "1796618539592770", "")
	if err != nil {
		t.Fatalf("PayOrder error: %v", err)
	}
	if resMissing.Success || !resMissing.PasswordNeeded || resMissing.ErrorKind != "password_needed" {
		t.Fatalf("expected PasswordNeeded, got %+v", resMissing)
	}
	if env.commonPayCalls.Load() != 0 {
		t.Fatalf("expected 0 CommonMobilePay calls when password missing, got %d", env.commonPayCalls.Load())
	}

	// Valid 6-digit password -> succeeds.
	resOK, err := cli.PayOrder(context.Background(), "1796618539592770", "123456")
	if err != nil {
		t.Fatalf("PayOrder with password error: %v", err)
	}
	if !resOK.Success || resOK.PlatformOrderID != "M20261207000104" {
		t.Fatalf("expected payment success with PIN, got %+v", resOK)
	}
}

func TestPayOrder_DailyQuotaExhaustedRetriesOnceWithSavedPassword(t *testing.T) {
	env := newFakePayEnv(t, "1.9998", "30", "0", "654321", true)
	mgr := session.NewManager(t.TempDir())
	cli := NewClient(mgr, nil, env.venueSrv.URL)

	res, err := cli.PayOrder(context.Background(), "1796618539592770", "654321")
	if err != nil {
		t.Fatalf("PayOrder error: %v", err)
	}
	if !res.Success {
		t.Fatalf("expected automatic retry with password to succeed, got %+v", res)
	}
	if env.commonPayCalls.Load() != 2 {
		t.Fatalf("expected 2 CommonMobilePay calls (exempt attempt + password retry), got %d", env.commonPayCalls.Load())
	}
}

func TestPayOrder_WrongPasswordStopsImmediatelyWithoutLockingCard(t *testing.T) {
	env := newFakePayEnv(t, "40.00", "30", "0", "123456", false)
	mgr := session.NewManager(t.TempDir())
	cli := NewClient(mgr, nil, env.venueSrv.URL)

	res, err := cli.PayOrder(context.Background(), "1796618539592770", "000000")
	if err != nil {
		t.Fatalf("PayOrder error: %v", err)
	}
	if res.Success || !res.PasswordNeeded || res.ErrorKind != "wrong_password" {
		t.Fatalf("expected wrong_password failure, got %+v", res)
	}
	if env.commonPayCalls.Load() != 1 {
		t.Fatalf("must not retry wrong password (got %d CommonMobilePay calls)", env.commonPayCalls.Load())
	}
}

func TestPayOrder_DynamicLimit50AndUnconfirmedEmptyPasswordRetriesWithPIN(t *testing.T) {
	// Proves 30 is NOT hardcoded: spnonpwdlimit="50" treats 40.00 as below limit initially,
	// AND if the server leaves order unpaid on passwd="" (even with a generic non-standard message),
	// PayOrder automatically retries once with the 6-digit password!
	var commonCalls atomic.Int32
	var paid atomic.Bool

	cashierSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Order/CreateOrder":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<html><head><script>var iskeyou="0";var scanpass="0";</script></head><body>
<span id="transAmtInput">40.00</span>
<form method="POST" id="form1">
  <input type="hidden" id="txtorderid" name="orderid" value="M20261207555" />
  <input type="hidden" name="isnotice" value="1" />
</form>
<div class="payitem"><li><span spsinglelimit="400" spnonpwdlimit="50" intername="phonep" tag="000" payid="1">电子钱包</span></li></div>
</body></html>`))
		case "/Pay/CommonMobilePay":
			commonCalls.Add(1)
			_ = r.ParseForm()
			if r.FormValue("passwd") == "" {
				// Generic rejection message without "密码不能为空" wording, leaving status=0!
				_, _ = w.Write([]byte(`<html><body>交易未完成，请核验交易凭证</body></html>`))
				return
			}
			if r.FormValue("passwd") == "654321" {
				paid.Store(true)
				_, _ = w.Write([]byte(`<html><body>支付成功</body></html>`))
				return
			}
			_, _ = w.Write([]byte(`<html><body>支付密码错误</body></html>`))
		}
	}))
	defer cashierSrv.Close()

	venueSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/web/pay/paymentPlatform/showpay.html":
			fmt.Fprintf(w, `<input type="hidden" id="userno" value="001"/><form action="%s/Order/CreateOrder" method="post"><input name="thirdorderid" value="ORD-50"/><input name="sign" value="OK"/></form>`, cashierSrv.URL)
		case "/web/yyuser/searchorder.html":
			st := 0
			if paid.Load() {
				st = 1
			}
			fmt.Fprintf(w, `[{"orderid":"ORD-50","status":%d,"price":40,"createdate":"2026-12-07 12:00:00","orderdetail":[]}]`, st)
		}
	}))
	defer venueSrv.Close()

	cli := NewClient(session.NewManager(t.TempDir()), nil, venueSrv.URL)
	res, err := cli.PayOrder(context.Background(), "ORD-50", "654321")
	if err != nil {
		t.Fatalf("PayOrder error: %v", err)
	}
	if !res.Success || commonCalls.Load() != 2 {
		t.Fatalf("expected auto-retry with PIN to succeed in 2 calls, got res=%+v calls=%d", res, commonCalls.Load())
	}
}

func TestPayOrder_MissingSpNonPwdLimitRequiresPasswordFailSafe(t *testing.T) {
	var commonCalls atomic.Int32
	cashierSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/Order/CreateOrder" {
			// Note: spnonpwdlimit attribute intentionally omitted!
			_, _ = w.Write([]byte(`<html><head><script>var iskeyou="0";var scanpass="0";</script></head><body>
<span id="transAmtInput">5.00</span>
<form method="POST" id="form1"><input type="hidden" id="txtorderid" name="orderid" value="M999" /></form>
<div class="payitem"><li><span intername="phonep" tag="000" payid="1">电子钱包</span></li></div>
</body></html>`))
			return
		}
		commonCalls.Add(1)
	}))
	defer cashierSrv.Close()

	venueSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `<input type="hidden" id="userno" value="001"/><form action="%s/Order/CreateOrder" method="post"><input name="thirdorderid" value="ORD-MISS"/><input name="sign" value="OK"/></form>`, cashierSrv.URL)
	}))
	defer venueSrv.Close()

	cli := NewClient(session.NewManager(t.TempDir()), nil, venueSrv.URL)
	res, err := cli.PayOrder(context.Background(), "ORD-MISS", "")
	if err != nil {
		t.Fatalf("PayOrder error: %v", err)
	}
	if res.Success || !res.PasswordNeeded || commonCalls.Load() != 0 {
		t.Fatalf("missing spnonpwdlimit must fail-safe to PasswordNeeded without calling CommonMobilePay, got res=%+v calls=%d", res, commonCalls.Load())
	}
}

func TestPayOrder_ZeroYuanFreeVenueSettlesViaPayShowPage(t *testing.T) {
	var settled atomic.Bool
	venueSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/web/pay/paymentPlatform/showpay.html":
			// 0-yuan venue order has no gateway form on showpay.html
			_, _ = w.Write([]byte(`<input type="hidden" id="userno" value="001"/><html><body>无需支付平台</body></html>`))
		case "/web/pay/show.html":
			settled.Store(true)
			_, _ = w.Write([]byte(`<html><title>下单成功</title></html>`))
		case "/web/yyuser/searchorder.html":
			st := 0
			if settled.Load() {
				st = 1
			}
			fmt.Fprintf(w, `[{"orderid":"ORD-FREE","status":%d,"price":0,"createdate":"2026-12-07 12:00:00","orderdetail":[]}]`, st)
		}
	}))
	defer venueSrv.Close()

	cli := NewClient(session.NewManager(t.TempDir()), nil, venueSrv.URL)
	res, err := cli.PayOrder(context.Background(), "ORD-FREE", "")
	if err != nil {
		t.Fatalf("PayOrder free venue error: %v", err)
	}
	if !res.Success {
		t.Fatalf("expected 0-yuan free order to settle cleanly, got %+v", res)
	}
}

func TestPayOrder_ConcurrentSameOrderIdIsSerializedAndIdempotent(t *testing.T) {
	env := newFakePayEnv(t, "1.9998", "30", "0", "", false)
	// Add a tiny delay inside CommonMobilePay via wrapper or run 5 goroutines simultaneously:
	cli := NewClient(session.NewManager(t.TempDir()), nil, env.venueSrv.URL)

	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := cli.PayOrder(context.Background(), "1796618539592770", "")
			if err != nil || !res.Success {
				t.Errorf("concurrent PayOrder failed: res=%+v err=%v", res, err)
			}
			time.Sleep(5 * time.Millisecond)
		}()
	}
	wg.Wait()
	if calls := env.commonPayCalls.Load(); calls != 1 {
		t.Fatalf("expected exactly 1 CommonMobilePay call across 5 concurrent PayOrder calls, got %d", calls)
	}
}
