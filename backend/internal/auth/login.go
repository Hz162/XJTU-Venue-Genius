package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	stdlog "log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"xjtu-venue-genius/internal/session"
)

const (
	defaultCASBaseURL   = "https://login.xjtu.edu.cn"
	defaultOAuthBaseURL = "https://org.xjtu.edu.cn/openplatform/oauth/authorize"
	oauthAppID          = "1659"
	oauthScope          = "user_info"
	oauthState          = "1"
)

var (
	ErrNoMemoryPassword = errors.New("当前会话无内存密码，无法静默重登")
	ErrRateLimited      = errors.New("场馆网关提示请求频繁，请稍候几秒再试")
)

type MFANeededError struct {
	State          string `json:"state"`
	Reason         string `json:"reason"`
	IsSafetyVerify bool   `json:"isSafetyVerify"`
}

func (e *MFANeededError) Error() string { return e.Reason }

type CaptchaNeededError struct {
	Message string `json:"message"`
}

func (e *CaptchaNeededError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return "需要验证码"
}

type AccountChoice struct {
	Name  string `json:"name"`
	Label string `json:"label"`
}

type AccountChoiceNeededError struct {
	Choices []AccountChoice `json:"choices"`
}

func (e *AccountChoiceNeededError) Error() string { return "需要选择账户身份" }

type Service struct {
	mu           sync.Mutex
	reloginMu    sync.Mutex
	gate         *casGate
	mgr          *session.Manager
	venueBaseURL string
	casBaseURL   string
	oauthURL     string

	failCount        int
	captchaCASURL    string
	captchaExecution string
	captchaMFAState  string
	captchaFpID      string

	accountChoiceExecution string
	accountChoices         []AccountChoice

	currentMFA            *MFAInfo
	pendingMFAState       string
	safetyVerifyURL       string
	safetyVerifyExecution string
	safetyVerifySecState  string
	safetyEventID         string
	safetySubmitValue     string
}

func NewService(mgr *session.Manager, venueBaseURL string) *Service {
	if strings.TrimSpace(venueBaseURL) == "" {
		venueBaseURL = session.VenueBaseURL
	}
	venueBaseURL = strings.TrimRight(venueBaseURL, "/")
	oauthURL := fmt.Sprintf("%s?responseType=code&scope=%s&appId=%s&state=%s&redirectUri=%s/web/cas/oauth2url.html",
		defaultOAuthBaseURL, oauthScope, oauthAppID, oauthState, venueBaseURL)

	return &Service{
		gate:         newCASGate(),
		mgr:          mgr,
		venueBaseURL: venueBaseURL,
		casBaseURL:   defaultCASBaseURL,
		oauthURL:     oauthURL,
	}
}

func (s *Service) visitorID() string {
	if s.mgr != nil {
		if id := s.mgr.FpVisitorID(); id != "" {
			return id
		}
		id := LoadOrCreateFingerprint(s.mgr.ConfigDir())
		s.mgr.SetFpVisitorID(id)
		return id
	}
	return GetFingerprint()
}

func maskAccount(acc string) string {
	acc = strings.TrimSpace(acc)
	if len(acc) <= 4 {
		return "****"
	}
	return acc[:2] + "****" + acc[len(acc)-2:]
}

func sanitizeURLForLog(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return ""
	}
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

func isRateLimitText(body string) bool {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" || len(trimmed) > 4096 {
		return false
	}
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		return false
	}
	low := strings.ToLower(trimmed)
	return strings.Contains(trimmed, "请求频繁") ||
		strings.Contains(trimmed, "操作频繁") ||
		strings.Contains(trimmed, "访问频繁") ||
		strings.Contains(low, "too many requests")
}

func (s *Service) setSafetyStateForTest(info *MFAInfo, triggerURL, execution, secState string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.currentMFA = info
	s.pendingMFAState = secState
	s.safetyVerifyURL = triggerURL
	s.safetyVerifyExecution = execution
	s.safetyVerifySecState = secState
}

func (s *Service) OAuthLoginURL() string {
	return s.oauthURL
}

func findUserNoTagValue(html string) (bool, string) {
	offset := 0
	for offset < len(html) {
		rel := strings.Index(html[offset:], "userno")
		if rel < 0 {
			return false, ""
		}
		at := offset + rel
		offset = at + len("userno")

		tagStart := strings.LastIndexByte(html[:at], '<')
		if tagStart < 0 || at-tagStart > 160 {
			continue
		}
		tagEndRel := strings.IndexByte(html[at:], '>')
		if tagEndRel < 0 || tagEndRel > 160 {
			continue
		}
		tag := html[tagStart : at+tagEndRel+1]
		lowTag := strings.ToLower(tag)
		if !strings.HasPrefix(lowTag, "<input") {
			continue
		}
		if !strings.Contains(lowTag, `id="userno"`) &&
			!strings.Contains(lowTag, `id='userno'`) &&
			!strings.Contains(lowTag, `name="userno"`) &&
			!strings.Contains(lowTag, `name='userno'`) {
			continue
		}

		for _, quote := range []byte{'"', '\''} {
			prefix := "value=" + string(quote)
			vIdx := strings.Index(lowTag, prefix)
			if vIdx < 0 {
				continue
			}
			valStart := vIdx + len(prefix)
			valEnd := strings.IndexByte(tag[valStart:], quote)
			if valEnd < 0 {
				continue
			}
			return true, strings.TrimSpace(tag[valStart : valStart+valEnd])
		}
		return true, ""
	}
	return false, ""
}

func HasUserNo(html string) bool {
	found, val := findUserNoTagValue(html)
	return found && val != ""
}

func (s *Service) getWithRetry(ctx context.Context, targetURL string, headers map[string]string) (*http.Response, []byte, string, error) {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		req := s.mgr.Client().R().SetContext(reqCtx)
		for k, v := range headers {
			req.SetHeader(k, v)
		}
		resp, err := req.Get(targetURL)
		cancel()
		if err == nil {
			finalURL := ""
			if resp.RawResponse != nil && resp.RawResponse.Request != nil && resp.RawResponse.Request.URL != nil {
				finalURL = resp.RawResponse.Request.URL.String()
			}
			return resp.RawResponse, resp.Body(), finalURL, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
	}
	return nil, nil, "", lastErr
}

func isCASLoginLanding(casURL string, body []byte) bool {
	if strings.Contains(casURL, "login.xjtu.edu.cn") {
		return true
	}
	return strings.Contains(string(body), "fm1") && extractExecution(body) != ""
}

func (s *Service) IsSessionAlive(ctx context.Context) bool {
	alive, _ := s.CheckSessionAlive(ctx)
	return alive
}

// CheckSessionAlive verifies whether the venue session is active while
// distinguishing WhiteHorse rate-limiting from genuine session expiration so
// callers never cascade a venue throttle into unnecessary CAS credential POSTs.
func (s *Service) CheckSessionAlive(ctx context.Context) (bool, error) {
	rawResp, body, finalURL, err := s.getWithRetry(ctx, s.venueBaseURL+"/web/index.html", nil)
	if err != nil {
		return false, err
	}
	if rawResp != nil && (rawResp.StatusCode == http.StatusTooManyRequests || isRateLimitText(string(body))) {
		stdlog.Printf("[auth] session check rate-limited on /web/index.html (status=%d)", rawResp.StatusCode)
		return false, ErrRateLimited
	}
	if session.IsAuthFailureResponse(finalURL, body) {
		return false, nil
	}
	if rawResp != nil && rawResp.StatusCode == http.StatusOK {
		if found, val := findUserNoTagValue(string(body)); found {
			return val != "", nil
		}
	}

	// Fallback to an authenticated endpoint (/web/yyuser/searchorder.html redirects
	// to /web/login/pre.html when logged out and returns JSON when logged in).
	// Never use /web/product/productData.html here because it is publicly accessible.
	probeURL := s.venueBaseURL + "/web/yyuser/searchorder.html?page=1&rows=1"
	pResp, pBody, pURL, err := s.getWithRetry(ctx, probeURL, map[string]string{
		"Referer":          s.venueBaseURL + "/web/yyuser/searchorder.html",
		"X-Requested-With": "XMLHttpRequest",
	})
	if err != nil || pResp == nil {
		return false, err
	}
	if pResp.StatusCode == http.StatusTooManyRequests || isRateLimitText(string(pBody)) {
		stdlog.Printf("[auth] session check rate-limited on searchorder.html (status=%d)", pResp.StatusCode)
		return false, ErrRateLimited
	}
	if session.IsAuthFailureResponse(pURL, pBody) || pResp.StatusCode != http.StatusOK {
		return false, nil
	}
	trimmed := strings.TrimSpace(string(pBody))
	return (strings.HasPrefix(trimmed, "[") || strings.HasPrefix(trimmed, "{")) && json.Valid([]byte(trimmed)), nil
}

// TrySSORelogin attempts a zero-credential OAuth->CAS->Venue redirect using an
// existing CAS cookie (such as TGC) when the venue /web/ session has expired.
// It never posts credentials or triggers SMS MFA.
func (s *Service) TrySSORelogin(ctx context.Context) bool {
	ok, _ := s.trySSORelogin(ctx)
	return ok
}

func (s *Service) trySSORelogin(ctx context.Context) (bool, bool) {
	httpClient := s.mgr.Client().GetClient()
	if httpClient == nil || httpClient.Jar == nil {
		return false, false
	}
	casLoginURL, err := url.Parse(strings.TrimRight(s.casBaseURL, "/") + "/cas/login")
	if err != nil || len(httpClient.Jar.Cookies(casLoginURL)) == 0 {
		return false, false
	}
	s.mgr.ClearVenueCookies(s.venueBaseURL)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.oauthURL, nil)
	if err != nil {
		return false, false
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		stdlog.Printf("[auth] SSO relogin request failed: %v", err)
		return false, false
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()

	finalURL := ""
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	bodyStr := string(body)
	if resp.StatusCode == http.StatusTooManyRequests || isRateLimitText(bodyStr) {
		stdlog.Printf("[auth] SSO relogin rate-limited at %s (status=%d)", sanitizeURLForLog(finalURL), resp.StatusCode)
		return false, true
	}
	if resp.StatusCode >= 400 ||
		strings.Contains(finalURL, "login.xjtu.edu.cn") ||
		isSafetyVerifyPage(body) ||
		(strings.Contains(bodyStr, "fm1") && strings.Contains(bodyStr, "execution")) {
		stdlog.Printf("[auth] SSO relogin did not establish session (status=%d final=%s)", resp.StatusCode, sanitizeURLForLog(finalURL))
		return false, false
	}
	if !HasUserNo(bodyStr) {
		alive, checkErr := s.CheckSessionAlive(ctx)
		if errors.Is(checkErr, ErrRateLimited) {
			return false, true
		}
		if !alive {
			return false, false
		}
	}
	s.markLoginSuccess()
	stdlog.Printf("[auth] SSO relogin succeeded")
	return true, false
}

func (s *Service) SilentRelogin(ctx context.Context) error {
	observedEpoch := s.mgr.LoginEpoch()
	s.reloginMu.Lock()
	defer s.reloginMu.Unlock()

	if s.mgr.LoginEpoch() != observedEpoch && s.mgr.IsLoggedIn() {
		return nil
	}
	if alive, checkErr := s.CheckSessionAlive(ctx); alive {
		s.mgr.SetLoggedIn(true)
		return nil
	} else if errors.Is(checkErr, ErrRateLimited) {
		stdlog.Printf("[auth] silent relogin deferred: venue gateway rate-limited")
		return ErrRateLimited
	}
	if ok, limited := s.trySSORelogin(ctx); ok {
		return nil
	} else if limited {
		stdlog.Printf("[auth] silent relogin deferred: SSO callback rate-limited")
		return ErrRateLimited
	}
	account, password := s.mgr.Credentials()
	if account == "" || password == "" {
		return ErrNoMemoryPassword
	}
	stdlog.Printf("[auth] silent relogin falling back to CAS credential login for %s", maskAccount(account))
	return s.Login(ctx, account, password, "")
}

func (s *Service) captureSafetyVerify(triggerURL string, body []byte) *MFANeededError {
	if !isSafetyVerifyPage(body) {
		return nil
	}
	secState := extractInputValue(body, "secState")
	secExec := extractExecution(body)
	if secState == "" || secExec == "" {
		return nil
	}
	eventID := extractInputValue(body, "_eventId")
	if eventID == "" {
		eventID = "submit"
	}
	submitVal := extractInputValue(body, "submit")
	if submitVal == "" {
		submitVal = "Login1"
	}
	s.mu.Lock()
	s.safetyVerifyURL = triggerURL
	s.safetyVerifyExecution = secExec
	s.safetyVerifySecState = secState
	s.safetyEventID = eventID
	s.safetySubmitValue = submitVal
	s.currentMFA = &MFAInfo{State: secState, Flow: MFAFlowSec}
	s.pendingMFAState = secState
	s.mu.Unlock()
	return &MFANeededError{State: secState, Reason: "需要二次安全认证", IsSafetyVerify: true}
}

func (s *Service) Login(ctx context.Context, account, password, captcha string) error {
	account = strings.TrimSpace(account)
	if account == "" || password == "" {
		return fmt.Errorf("请输入学号和密码")
	}
	s.mgr.SetCredentials(account, password)

	s.mu.Lock()
	retryCaptcha := captcha != "" && s.captchaCASURL != ""
	var casURL, execution, mfaState, fpID string
	if retryCaptcha {
		casURL = s.captchaCASURL
		execution = s.captchaExecution
		mfaState = s.captchaMFAState
		fpID = s.captchaFpID
	} else {
		s.failCount = 0
		s.captchaCASURL = ""
		s.captchaExecution = ""
		s.captchaMFAState = ""
		s.currentMFA = nil
		s.pendingMFAState = ""
	}
	s.mu.Unlock()

	var encPwd string
	var err error
	detectedInFlow := false

	if retryCaptcha {
		encPwd, err = EncryptPassword(password)
		if err != nil {
			return err
		}
		need, st, derr := s.detectMFA(ctx, account, encPwd, fpID)
		if errors.Is(derr, ErrCASThrottled) {
			return derr
		}
		if derr == nil {
			detectedInFlow = true
			if st != "" {
				mfaState = st
				if need {
					stdlog.Printf("[auth] MFA required (captcha retry) for %s", maskAccount(account))
					s.recordMFAState(st, MFAFlowMFA)
					return &MFANeededError{State: st, Reason: "需要MFA短信/邮箱验证"}
				}
			}
		}
	} else {
		fpID = s.visitorID()

		fetchOAuth := func() ([]byte, string, int, error) {
			hc := s.mgr.Client().GetClient()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.oauthURL, nil)
			if err != nil {
				return nil, "", 0, err
			}
			resp, err := hc.Do(req)
			if err != nil {
				return nil, "", 0, fmt.Errorf("访问统一认证平台失败: %w", err)
			}
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			return b, resp.Request.URL.String(), resp.StatusCode, nil
		}

		var body []byte
		var statusCode int
		body, casURL, statusCode, err = fetchOAuth()
		if err != nil {
			stdlog.Printf("[auth] OAuth entry failed: %v", err)
			return err
		}
		if mfaErr := s.captureSafetyVerify(casURL, body); mfaErr != nil {
			stdlog.Printf("[auth] Safety Verify required at OAuth entry for %s", maskAccount(account))
			return mfaErr
		}
		if !isCASLoginLanding(casURL, body) {
			if statusCode == http.StatusTooManyRequests || isRateLimitText(string(body)) {
				stdlog.Printf("[auth] OAuth landing rate-limited (status=%d final=%s), preserving cookies", statusCode, sanitizeURLForLog(casURL))
				return ErrRateLimited
			}
			if HasUserNo(string(body)) {
				s.markLoginSuccess()
				return nil
			}
			alive, checkErr := s.CheckSessionAlive(ctx)
			if errors.Is(checkErr, ErrRateLimited) {
				return ErrRateLimited
			}
			if alive {
				s.markLoginSuccess()
				return nil
			}
			s.mgr.ResetClientKeepCredentials()
			body, casURL, statusCode, err = fetchOAuth()
			if err != nil {
				stdlog.Printf("[auth] OAuth retry after cookie reset failed: %v", err)
				return err
			}
			if mfaErr := s.captureSafetyVerify(casURL, body); mfaErr != nil {
				stdlog.Printf("[auth] Safety Verify required after cookie reset for %s", maskAccount(account))
				return mfaErr
			}
			if !isCASLoginLanding(casURL, body) {
				if statusCode == http.StatusTooManyRequests || isRateLimitText(string(body)) {
					stdlog.Printf("[auth] OAuth retry rate-limited (status=%d final=%s)", statusCode, sanitizeURLForLog(casURL))
					return ErrRateLimited
				}
				if HasUserNo(string(body)) {
					s.markLoginSuccess()
					return nil
				}
				alive, checkErr := s.CheckSessionAlive(ctx)
				if errors.Is(checkErr, ErrRateLimited) {
					return ErrRateLimited
				}
				if alive {
					s.markLoginSuccess()
					return nil
				}
				stdlog.Printf("[auth] unexpected non-CAS landing (status=%d final=%s)", statusCode, sanitizeURLForLog(casURL))
				return fmt.Errorf("未跳转到CAS登录页: %s", casURL)
			}
		}

		execution = extractExecution(body)
		if execution == "" {
			return fmt.Errorf("无法获取CAS登录凭证(execution)")
		}

		pubResp, err := s.mgr.Client().R().SetContext(ctx).Get(s.casBaseURL + "/cas/jwt/publicKey")
		if err != nil {
			return fmt.Errorf("获取CAS公钥失败: %w", err)
		}
		if err := SetPubKey(string(pubResp.Body())); err != nil {
			return fmt.Errorf("解析CAS公钥失败: %w", err)
		}
		encPwd, err = EncryptPassword(password)
		if err != nil {
			return fmt.Errorf("加密密码失败: %w", err)
		}

		needMFA := false
		need, st, derr := s.detectMFA(ctx, account, encPwd, fpID)
		if errors.Is(derr, ErrCASThrottled) {
			return derr
		}
		if derr == nil {
			detectedInFlow = true
			mfaState = st
			needMFA = need
		}

		s.mu.Lock()
		s.captchaCASURL = casURL
		s.captchaExecution = execution
		s.captchaMFAState = mfaState
		s.captchaFpID = fpID
		s.mu.Unlock()

		if needMFA {
			stdlog.Printf("[auth] MFA detect triggered for %s", maskAccount(account))
			s.recordMFAState(mfaState, MFAFlowMFA)
			return &MFANeededError{State: mfaState, Reason: "需要MFA短信/邮箱验证"}
		}
	}

	s.mu.Lock()
	fc := s.failCount
	s.mu.Unlock()
	if fc >= 3 && captcha == "" {
		return &CaptchaNeededError{Message: "请输入验证码"}
	}

	return s.postCASRawWithFlow(ctx, casURL, account, encPwd, execution, mfaState, fpID, captcha, "true", detectedInFlow)
}

func (s *Service) postCASRaw(ctx context.Context, casURL, account, encPwd, execution, mfaState, fpID, captcha, trustAgent string) error {
	return s.postCASRawWithFlow(ctx, casURL, account, encPwd, execution, mfaState, fpID, captcha, trustAgent, false)
}

func (s *Service) postCASRawWithFlow(ctx context.Context, casURL, account, encPwd, execution, mfaState, fpID, captcha, trustAgent string, sameFlow bool) error {
	release, gateErr := s.gate.Acquire(ctx, sameFlow)
	if gateErr != nil {
		stdlog.Printf("[auth] CAS login blocked by gate for %s: %v", maskAccount(account), gateErr)
		return gateErr
	}
	defer release()

	s.mgr.ClearVenueCookies(s.venueBaseURL)
	s.mu.Lock()
	fc := s.failCount
	s.mu.Unlock()

	form := url.Values{
		"username":    {account},
		"password":    {encPwd},
		"captcha":     {captcha},
		"currentMenu": {"1"},
		"failN":       {fmt.Sprintf("%d", fc)},
		"mfaState":    {mfaState},
		"execution":   {execution},
		"_eventId":    {"submit"},
		"geolocation": {""},
		"fpVisitorId": {fpID},
		"trustAgent":  {trustAgent},
		"submit1":     {"Login1"},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, casURL, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("创建CAS登录请求失败: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := s.mgr.Client().GetClient().Do(req)
	if err != nil {
		stdlog.Printf("[auth] CAS POST failed for %s: %v", maskAccount(account), err)
		return fmt.Errorf("CAS登录请求失败: %w", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()

	finalURL := ""
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}

	if resp.StatusCode == http.StatusUnauthorized {
		s.mu.Lock()
		s.failCount++
		s.mu.Unlock()
		s.gate.RecordFailure()
		stdlog.Printf("[auth] CAS returned HTTP 401 for %s", maskAccount(account))
		return fmt.Errorf("登录失败：学号或密码错误")
	}

	// Must check Safety Verify and Account Choice BEFORE generic fm1/execution login
	// form handling, because CAS renders both pages inside <form id="fm1"> with
	// <input name="execution"> and no el-alert.
	if mfaErr := s.captureSafetyVerify(finalURL, body); mfaErr != nil {
		stdlog.Printf("[auth] CAS triggered Safety Verify after POST for %s", maskAccount(account))
		return mfaErr
	}

	if choices := extractAccountChoices(body); len(choices) > 0 {
		s.mu.Lock()
		s.accountChoiceExecution = extractExecution(body)
		s.accountChoices = choices
		s.mu.Unlock()
		stdlog.Printf("[auth] CAS returned %d account choices for %s", len(choices), maskAccount(account))
		return &AccountChoiceNeededError{Choices: choices}
	}

	bodyStr := string(body)
	isCASPage := strings.Contains(bodyStr, "fm1") && strings.Contains(bodyStr, "execution")
	alertMsg := extractAlertMessage(body)

	if isCASPage {
		if newExec := extractExecution(body); newExec != "" {
			s.mu.Lock()
			s.captchaExecution = newExec
			s.captchaCASURL = finalURL
			s.mu.Unlock()
		}
	}

	if isCASPage && (fc >= 3 || captcha != "" || alertMsg == "" || isCaptchaPage(body)) {
		s.mu.Lock()
		s.failCount++
		s.mu.Unlock()
		s.gate.RecordFailure()
		reason := alertMsg
		if reason == "" || strings.Contains(reason, "reCAPTCHA") {
			if captcha != "" {
				reason = "验证码错误，请重试"
			} else {
				reason = "需要输入登录验证码"
			}
		}
		stdlog.Printf("[auth] CAS returned captcha/login page for %s: %s", maskAccount(account), reason)
		return &CaptchaNeededError{Message: reason}
	}

	if alertMsg != "" {
		s.mu.Lock()
		s.failCount++
		s.mu.Unlock()
		s.gate.RecordFailure()
		stdlog.Printf("[auth] CAS alert for %s: %s", maskAccount(account), alertMsg)
		return fmt.Errorf("登录失败: %s", alertMsg)
	}

	if resp.StatusCode == http.StatusTooManyRequests || isRateLimitText(bodyStr) {
		stdlog.Printf("[auth] post-CAS landing rate-limited at %s (status=%d)", sanitizeURLForLog(finalURL), resp.StatusCode)
		return ErrRateLimited
	}

	if !HasUserNo(bodyStr) {
		alive, checkErr := s.CheckSessionAlive(ctx)
		if errors.Is(checkErr, ErrRateLimited) {
			return ErrRateLimited
		}
		if !alive {
			stdlog.Printf("[auth] post-CAS failed to establish venue session (status=%d final=%s)", resp.StatusCode, sanitizeURLForLog(finalURL))
			return fmt.Errorf("登录失败：无法建立体育场馆系统会话")
		}
	}

	s.markLoginSuccess()
	stdlog.Printf("[auth] login succeeded for %s", maskAccount(account))
	return nil
}

func (s *Service) completeLoginAfterMFA(ctx context.Context) error {
	account, password := s.mgr.Credentials()
	httpClient := s.mgr.Client().GetClient()

	s.mu.Lock()
	casURL := s.captchaCASURL
	execution := s.captchaExecution
	fpID := s.captchaFpID
	mfaState := s.pendingMFAState
	trustAgent := "true"
	if s.currentMFA != nil {
		if mfaState == "" {
			mfaState = s.currentMFA.State
		}
		if s.currentMFA.TrustAgent != "" {
			trustAgent = s.currentMFA.TrustAgent
		}
	}
	// MFA state is single-use on CAS; clear it as soon as we consume it so a
	// subsequent failure never reuses a consumed state and deadlocks retries.
	s.captchaCASURL = ""
	s.captchaExecution = ""
	s.currentMFA = nil
	s.pendingMFAState = ""
	s.mu.Unlock()

	if casURL == "" || execution == "" {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.oauthURL, nil)
		if err != nil {
			return err
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			return fmt.Errorf("MFA后访问OAuth失败: %w", err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()

		casURL = resp.Request.URL.String()
		if mfaErr := s.captureSafetyVerify(casURL, body); mfaErr != nil {
			return mfaErr
		}
		if !strings.Contains(casURL, "login.xjtu.edu.cn") {
			if s.IsSessionAlive(ctx) {
				s.markLoginSuccess()
				return nil
			}
			return fmt.Errorf("MFA后会话建立失败")
		}
		execution = extractExecution(body)
		if execution == "" {
			return fmt.Errorf("MFA后无法获取execution")
		}
	}

	encPwd, err := EncryptPassword(password)
	if err != nil {
		if pubResp, perr := s.mgr.Client().R().SetContext(ctx).Get(s.casBaseURL + "/cas/jwt/publicKey"); perr == nil {
			_ = SetPubKey(string(pubResp.Body()))
		}
		encPwd, err = EncryptPassword(password)
		if err != nil {
			return err
		}
	}

	if fpID == "" {
		fpID = s.visitorID()
	}

	return s.postCASRawWithFlow(ctx, casURL, account, encPwd, execution, mfaState, fpID, "", trustAgent, false)
}

func (s *Service) ChooseAccount(ctx context.Context, label string) error {
	s.mu.Lock()
	execVal := s.accountChoiceExecution
	choices := append([]AccountChoice(nil), s.accountChoices...)
	s.mu.Unlock()

	if execVal == "" || len(choices) == 0 {
		return fmt.Errorf("没有待处理的账户选择")
	}
	selected := strings.TrimSpace(label)
	if selected == "" {
		selected = choices[0].Label
	} else {
		for _, c := range choices {
			if c.Label == selected || strings.Contains(c.Name, selected) {
				selected = c.Label
				break
			}
		}
	}

	fpID := s.visitorID()

	form := url.Values{
		"execution":   {execVal},
		"_eventId":    {"submit"},
		"geolocation": {""},
		"fpVisitorId": {fpID},
		"trustAgent":  {"true"},
		"username":    {selected},
		"useDefault":  {"false"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.casBaseURL+"/cas/login", strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("创建账户选择请求失败: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := s.mgr.Client().GetClient().Do(req)
	if err != nil {
		return fmt.Errorf("账户选择请求失败: %w", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()

	s.mu.Lock()
	s.accountChoiceExecution = ""
	s.accountChoices = nil
	s.mu.Unlock()

	if msg := extractAlertMessage(body); msg != "" {
		return fmt.Errorf("账户选择失败: %s", msg)
	}
	if mfaErr := s.captureSafetyVerify(resp.Request.URL.String(), body); mfaErr != nil {
		return mfaErr
	}
	if s.IsSessionAlive(ctx) {
		s.markLoginSuccess()
		return nil
	}
	return s.completeLoginAfterMFA(ctx)
}

func (s *Service) FetchCaptcha(ctx context.Context) ([]byte, string, error) {
	resp, err := s.mgr.Client().R().SetContext(ctx).Get(s.casBaseURL + "/cas/captcha.jpg")
	if err != nil {
		return nil, "", fmt.Errorf("获取登录验证码失败: %w", err)
	}
	ct := resp.Header().Get("Content-Type")
	if ct == "" {
		ct = "image/jpeg"
	}
	return resp.Body(), ct, nil
}

func (s *Service) detectMFA(ctx context.Context, account, encPwd, fpID string) (bool, string, error) {
	release, gateErr := s.gate.Acquire(ctx, false)
	if gateErr != nil {
		return false, "", gateErr
	}
	defer release()

	resp, err := s.mgr.Client().R().SetContext(ctx).
		SetHeader("Content-Type", "application/x-www-form-urlencoded").
		SetFormData(map[string]string{
			"loginType":   "passwordLogin",
			"username":    account,
			"password":    encPwd,
			"fpVisitorId": fpID,
		}).
		Post(s.casBaseURL + "/cas/mfa/detect")
	if err != nil {
		return false, "", err
	}
	var j struct {
		Code int `json:"code"`
		Data struct {
			Need  bool   `json:"need"`
			State string `json:"state"`
		} `json:"data"`
	}
	if err := json.Unmarshal(resp.Body(), &j); err != nil {
		return false, "", err
	}
	return j.Data.Need, j.Data.State, nil
}

func (s *Service) recordMFAState(state string, flow MFAFlow) {
	s.mu.Lock()
	s.currentMFA = &MFAInfo{State: state, Flow: flow}
	s.pendingMFAState = state
	s.mu.Unlock()
}

func (s *Service) markLoginSuccess() {
	s.mu.Lock()
	s.failCount = 0
	s.captchaCASURL = ""
	s.captchaExecution = ""
	s.captchaMFAState = ""
	s.currentMFA = nil
	s.pendingMFAState = ""
	s.mu.Unlock()

	s.gate.RecordSuccess()
	s.mgr.SetLoggedIn(true)
	s.mgr.BumpEpoch()
	if err := s.mgr.SaveCookies(); err != nil {
		stdlog.Printf("[auth] save cookies warning: %v", err)
	}
}

func isCaptchaPage(body []byte) bool {
	s := string(body)
	if !strings.Contains(s, "fm1") || !strings.Contains(s, "execution") {
		return false
	}
	idx := strings.Index(s, "captcha.jpg")
	if idx < 0 {
		return false
	}
	start := idx - 400
	if start < 0 {
		start = 0
	}
	return !strings.Contains(s[start:idx], "display:none")
}

func isSafetyVerifyPage(htmlContent []byte) bool {
	s := string(htmlContent)
	return strings.Contains(s, "secState") &&
		strings.Contains(s, "execution") &&
		strings.Contains(s, "_eventId") &&
		(strings.Contains(s, "Safety Verify") ||
			strings.Contains(s, "/cas/sec/initByType") ||
			strings.Contains(s, `\/cas\/sec\/initByType`) ||
			strings.Contains(s, "选择安全认证") ||
			strings.Contains(s, "二次认证"))
}

func extractExecution(html []byte) string {
	return extractInputValue(html, "execution")
}

func extractInputValue(html []byte, name string) string {
	s := string(html)
	search := fmt.Sprintf(`name="%s"`, name)
	idx := strings.Index(s, search)
	if idx < 0 {
		return ""
	}
	valIdx := strings.Index(s[idx:], `value="`)
	if valIdx < 0 {
		return ""
	}
	valIdx += len(`value="`)
	end := strings.Index(s[idx+valIdx:], `"`)
	if end < 0 {
		return ""
	}
	return s[idx+valIdx : idx+valIdx+end]
}

func extractAlertMessage(htmlContent []byte) string {
	s := string(htmlContent)
	idx := strings.Index(s, "el-alert")
	if idx < 0 {
		return ""
	}
	titleIdx := strings.Index(s[idx:], `title="`)
	if titleIdx < 0 {
		return ""
	}
	titleIdx += len(`title="`)
	end := strings.Index(s[idx+titleIdx:], `"`)
	if end < 0 {
		return ""
	}
	return s[idx+titleIdx : idx+titleIdx+end]
}

func extractAccountChoices(htmlContent []byte) []AccountChoice {
	s := string(htmlContent)
	if !strings.Contains(s, "account-wrap") {
		return nil
	}
	var choices []AccountChoice
	for {
		wrapIdx := strings.Index(s, "account-wrap")
		if wrapIdx < 0 {
			break
		}
		s = s[wrapIdx:]
		nameIdx := strings.Index(s, `class="name"`)
		if nameIdx < 0 {
			break
		}
		gt := strings.Index(s[nameIdx:], ">")
		if gt < 0 {
			break
		}
		nameStart := nameIdx + gt + 1
		nameEnd := strings.Index(s[nameStart:], "<")
		if nameEnd < 0 {
			break
		}
		name := strings.TrimSpace(s[nameStart : nameStart+nameEnd])

		labelIdx := strings.Index(s, `label="`)
		if labelIdx < 0 {
			break
		}
		labelIdx += len(`label="`)
		labelEnd := strings.Index(s[labelIdx:], `"`)
		if labelEnd < 0 {
			break
		}
		label := s[labelIdx : labelIdx+labelEnd]

		choices = append(choices, AccountChoice{Name: name, Label: label})
		s = s[nameStart+nameEnd:]
		if len(s) < 60 {
			break
		}
	}
	return choices
}
