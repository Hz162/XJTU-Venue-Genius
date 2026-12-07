package session

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsAuthFailureResponse(t *testing.T) {
	cases := []struct {
		name     string
		finalURL string
		body     string
		want     bool
	}{
		{
			name:     "venue pre login redirect",
			finalURL: "http://202.117.17.144:8080/web/login/pre.html?continueurl=http://202.117.17.144:8080/web/yyuser/searchorder.html",
			body:     "<title>登录</title>",
			want:     true,
		},
		{
			name:     "cas login url",
			finalURL: "https://login.xjtu.edu.cn/cas/login?service=foo",
			body:     "<html>CAS</html>",
			want:     true,
		},
		{
			name:     "cas login embedded in body",
			finalURL: "http://202.117.17.144:8080/web/index.html",
			body:     `<script>location.href="https://login.xjtu.edu.cn/cas/login"</script>`,
			want:     true,
		},
		{
			name:     "normal orders json",
			finalURL: "http://202.117.17.144:8080/web/yyuser/searchorder.html?page=1",
			body:     `[{"orderid":"1"}]`,
			want:     false,
		},
		{
			name:     "normal orderlist html",
			finalURL: "http://202.117.17.144:8080/web/order/orderlist.html",
			body:     "<title>订单</title>",
			want:     false,
		},
		{
			name:     "tobook USERNOTLOGINYET body",
			finalURL: "http://202.117.17.144:8080/web/order/tobook.html",
			body:     `{"result":"1","message":"USERNOTLOGINYET"}`,
			want:     true,
		},
		{
			name:     "venue login subpath",
			finalURL: "http://202.117.17.144:8080/web/login/index.html",
			body:     "<html>login</html>",
			want:     true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsAuthFailureResponse(tc.finalURL, []byte(tc.body)); got != tc.want {
				t.Fatalf("IsAuthFailureResponse(%q) = %v, want %v", tc.finalURL, got, tc.want)
			}
		})
	}
}

func TestCookiesRoundTripNoPasswordSaved(t *testing.T) {
	dir := t.TempDir()
	mgr := NewManager(dir)
	mgr.SetCredentials("2213000001", "SuperSecretPassword!")
	if !mgr.HasMemoryPassword() {
		t.Fatalf("expected HasMemoryPassword() = true")
	}

	u, _ := url.Parse(VenueBaseURL)
	mgr.Client().GetClient().Jar.SetCookies(u, []*http.Cookie{
		{Name: "SESSION", Value: "abc-session-123", Path: "/"},
	})
	if err := mgr.SaveCookies(); err != nil {
		t.Fatalf("SaveCookies failed: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "cookies.json"))
	if err != nil {
		t.Fatalf("read cookies.json failed: %v", err)
	}
	if strings.Contains(string(raw), "SuperSecretPassword!") {
		t.Fatalf("cookies.json leaked password")
	}

	reloaded := NewManager(dir)
	if err := reloaded.LoadCookies(); err != nil {
		t.Fatalf("LoadCookies failed: %v", err)
	}
	if reloaded.HasMemoryPassword() {
		t.Fatalf("reloaded manager must NOT have memory password")
	}
	cookies := reloaded.Client().GetClient().Jar.Cookies(u)
	found := false
	for _, c := range cookies {
		if c.Name == "SESSION" && c.Value == "abc-session-123" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected SESSION cookie restored, got %+v", cookies)
	}
}

func TestCookiesRoundTripPreservesSubpathCookies(t *testing.T) {
	dir := t.TempDir()
	mgr := NewManager(dir)

	venueWebURL, _ := url.Parse("http://202.117.17.144:8080/web/cas/oauth2url.html?code=secret-code")
	casLoginURL, _ := url.Parse("https://login.xjtu.edu.cn/cas/login?service=foo")
	oauthURL, _ := url.Parse("https://org.xjtu.edu.cn/openplatform/oauth/authorize")

	mgr.Client().GetClient().Jar.SetCookies(venueWebURL, []*http.Cookie{
		{Name: "JSESSIONID", Value: "venue-web-jsess", Path: "/web", HttpOnly: true},
	})
	mgr.Client().GetClient().Jar.SetCookies(casLoginURL, []*http.Cookie{
		{Name: "TGC", Value: "cas-tgc-token", Path: "/cas", Secure: true, HttpOnly: true},
	})
	mgr.Client().GetClient().Jar.SetCookies(oauthURL, []*http.Cookie{
		{Name: "JSESSIONID", Value: "oauth-jsess", Path: "/openplatform"},
	})

	if err := mgr.SaveCookies(); err != nil {
		t.Fatalf("SaveCookies failed: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "cookies.json"))
	if err != nil {
		t.Fatalf("read cookies.json: %v", err)
	}
	if strings.Contains(string(raw), "secret-code") {
		t.Fatalf("cookies.json should not persist query parameters: %s", string(raw))
	}

	reloaded := NewManager(dir)
	if err := reloaded.LoadCookies(); err != nil {
		t.Fatalf("LoadCookies failed: %v", err)
	}

	tobookURL, _ := url.Parse("http://202.117.17.144:8080/web/order/tobook.html")
	gotVenue := reloaded.Client().GetClient().Jar.Cookies(tobookURL)
	if len(gotVenue) != 1 || gotVenue[0].Value != "venue-web-jsess" {
		t.Fatalf("expected /web JSESSIONID restored for tobook.html, got %+v", gotVenue)
	}

	// Path=/web cookie must NOT leak to root /gen if server scoped it to /web
	rootGenURL, _ := url.Parse("http://202.117.17.144:8080/gen")
	if gotRoot := reloaded.Client().GetClient().Jar.Cookies(rootGenURL); len(gotRoot) != 0 {
		t.Fatalf("expected /web cookie not sent to /gen, got %+v", gotRoot)
	}

	casCheckURL, _ := url.Parse("https://login.xjtu.edu.cn/cas/oauth2.0/authorize")
	gotCAS := reloaded.Client().GetClient().Jar.Cookies(casCheckURL)
	if len(gotCAS) != 1 || gotCAS[0].Value != "cas-tgc-token" {
		t.Fatalf("expected /cas TGC restored, got %+v", gotCAS)
	}
}

func TestLoginEpochMonotonic(t *testing.T) {
	mgr := NewManager(t.TempDir())
	e0 := mgr.LoginEpoch()
	e1 := mgr.BumpEpoch()
	e2 := mgr.BumpEpoch()
	if !(e0 < e1 && e1 < e2) {
		t.Fatalf("epochs not monotonic: %d, %d, %d", e0, e1, e2)
	}
}

func TestClearSwapsClientSafelyUnderConcurrency(t *testing.T) {
	mgr := NewManager(t.TempDir())
	oldClient := mgr.Client()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 50; i++ {
			c := mgr.Client()
			_ = c.GetClient().Jar
		}
	}()
	for i := 0; i < 20; i++ {
		mgr.Clear()
	}
	<-done
	if mgr.Client() == oldClient {
		t.Fatalf("Clear() must swap to a fresh resty.Client instance instead of mutating shared Jar")
	}
}

func TestClearSwapsClientSafelyUnderConcurrentReads(t *testing.T) {
	mgr := NewManager(t.TempDir())
	oldClient := mgr.Client()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 50; i++ {
			_ = mgr.Client().GetClient().Jar
		}
	}()
	mgr.Clear()
	<-done
	if mgr.Client() == oldClient {
		t.Fatalf("Clear() must swap in a fresh *resty.Client instead of mutating shared Jar")
	}
}

func TestCampusProxyBypassIgnoresEnvHTTPProxyForXJTUAndLoopback(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	t.Setenv("NO_PROXY", "")

	for _, directTarget := range []string{
		"http://202.117.17.144:8080/web/index.html",
		"http://202.117.1.244:9001/Order/CreateOrder",
		"https://login.xjtu.edu.cn/cas/login",
		"https://org.xjtu.edu.cn/openplatform/oauth/authorize",
		"http://127.0.0.1:18722/api/health",
	} {
		req, _ := http.NewRequest(http.MethodGet, directTarget, nil)
		proxyURL, err := campusAwareProxy(req)
		if err != nil || proxyURL != nil {
			t.Fatalf("campus/loopback URL %s must bypass env HTTP_PROXY, got (%v, %v)", directTarget, proxyURL, err)
		}
	}
}
