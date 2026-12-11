package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"xjtu-venue-genius/internal/auth"
	"xjtu-venue-genius/internal/vault"
)

const maxAutoLoginFailures = 3

func (s *Server) autoLoginRetryDelay() time.Duration {
	if s.deps.MockMode {
		return 10 * time.Millisecond
	}
	return 1500 * time.Millisecond
}

func isNonRetryableLoginError(err error) bool {
	if err == nil {
		return false
	}
	var mfaErr *auth.MFANeededError
	var capErr *auth.CaptchaNeededError
	var choiceErr *auth.AccountChoiceNeededError
	if errors.As(err, &mfaErr) || errors.As(err, &capErr) || errors.As(err, &choiceErr) {
		return true
	}
	msg := err.Error()
	for _, kw := range []string{"密码", "锁定", "冻结", "不存在", "停用", "验证码"} {
		if strings.Contains(msg, kw) {
			return true
		}
	}
	return false
}

func (s *Server) persistSessionAuthToVault() {
	acc, pwd := s.deps.Session.Credentials()
	acc = strings.TrimSpace(acc)
	if acc != "" {
		_ = s.deps.Store.SetAccount(acc)
	}
	if s.deps.Vault != nil && acc != "" && pwd != "" {
		_ = s.deps.Vault.SaveAuth(acc, pwd)
	}
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	cfg := s.deps.Store.Get()
	probe := r.URL.Query().Get("probe") == "1" || r.URL.Query().Get("probe") == "true"

	var creds vault.Credentials
	if s.deps.Vault != nil {
		creds, _ = s.deps.Vault.Load()
		if !s.deps.Session.HasMemoryPassword() && creds.Account != "" && creds.LoginPassword != "" {
			s.deps.Session.SetCredentials(creds.Account, creds.LoginPassword)
		}
	}

	loggedIn := s.deps.Session.IsLoggedIn()
	sessionAlive := loggedIn
	autoLoginFallback := false
	autoLoginError := ""

	if probe || !loggedIn {
		alive := false
		probeRateLimited := false
		if s.deps.Auth != nil {
			if checker, ok := s.deps.Auth.(interface {
				CheckSessionAlive(context.Context) (bool, error)
			}); ok {
				var checkErr error
				alive, checkErr = checker.CheckSessionAlive(r.Context())
				if errors.Is(checkErr, auth.ErrRateLimited) {
					probeRateLimited = true
					autoLoginError = checkErr.Error()
					log.Printf("[api][auth] status probe rate-limited by venue gateway; skipping auto-login")
				}
			} else {
				alive = s.deps.Auth.IsSessionAlive(r.Context())
			}
			if !alive && !probeRateLimited && probe {
				if sso, ok := s.deps.Auth.(interface{ TrySSORelogin(context.Context) bool }); ok {
					alive = sso.TrySSORelogin(r.Context())
				}
			}
		}

		// Automatic credential login with 3-strike circuit breaker when cookies/SSO expired.
		if !alive && !probeRateLimited && probe && cfg.Settings.AutoLogin && s.deps.Vault != nil && s.deps.Auth != nil &&
			strings.TrimSpace(creds.Account) != "" && creds.LoginPassword != "" {
			if creds.AutoLoginFailCount >= maxAutoLoginFailures {
				autoLoginFallback = true
				autoLoginError = "自动登录连续失败已达上限，已切换为手动登录"
				log.Printf("[api][auth] auto-login circuit breaker open (failCount=%d)", creds.AutoLoginFailCount)
			} else {
				failCount := creds.AutoLoginFailCount
				rateLimited := false
				attempt := 0
				for failCount < maxAutoLoginFailures {
					if attempt > 0 {
						timer := time.NewTimer(s.autoLoginRetryDelay())
						select {
						case <-r.Context().Done():
							timer.Stop()
							rateLimited = true
							autoLoginError = r.Context().Err().Error()
						case <-timer.C:
						}
						if rateLimited {
							break
						}
					}
					attempt++
					lerr := s.deps.Auth.Login(r.Context(), creds.Account, creds.LoginPassword, "")
					if lerr == nil {
						_ = s.deps.Vault.ResetAutoLoginFail()
						_ = s.deps.Store.SetAccount(creds.Account)
						alive = true
						autoLoginFallback = false
						autoLoginError = ""
						log.Printf("[api][auth] auto-login succeeded on attempt %d", attempt)
						break
					}
					if errors.Is(lerr, auth.ErrRateLimited) || errors.Is(lerr, auth.ErrCASThrottled) {
						rateLimited = true
						autoLoginError = lerr.Error()
						log.Printf("[api][auth] auto-login paused without incrementing failCount: %v", lerr)
						break
					}
					failCount, _ = s.deps.Vault.IncrementAutoLoginFail()
					autoLoginError = lerr.Error()
					log.Printf("[api][auth] auto-login attempt %d failed (failCount=%d/%d): %v", attempt, failCount, maxAutoLoginFailures, lerr)
					if isNonRetryableLoginError(lerr) {
						for failCount < maxAutoLoginFailures {
							failCount, _ = s.deps.Vault.IncrementAutoLoginFail()
						}
						break
					}
				}
				if !alive && !rateLimited {
					autoLoginFallback = true
				}
			}
		}

		if alive {
			sessionAlive = true
			loggedIn = true
			s.deps.Session.SetLoggedIn(true)
			if s.deps.Vault != nil {
				_ = s.deps.Vault.ResetAutoLoginFail()
			}
			if s.deps.Session.Account() == "" {
				if cfg.RememberedAccount != "" {
					s.deps.Session.SetAccount(cfg.RememberedAccount)
				} else if creds.Account != "" {
					s.deps.Session.SetAccount(creds.Account)
				}
			}
		} else if probe && !probeRateLimited {
			sessionAlive = false
			loggedIn = false
			s.deps.Session.SetLoggedIn(false)
		}
	}

	var vst vault.Status
	if s.deps.Vault != nil {
		vst = s.deps.Vault.Status()
	}
	remAcc := cfg.RememberedAccount
	if remAcc == "" && creds.Account != "" {
		remAcc = creds.Account
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"loggedIn":            loggedIn,
		"account":             s.deps.Session.Account(),
		"rememberedAccount":   remAcc,
		"hasMemoryPassword":   s.deps.Session.HasMemoryPassword(),
		"hasSavedCredentials": vst.HasLoginCredentials,
		"hasPayPassword":      vst.HasPayPassword,
		"autoLoginFailCount":  vst.AutoLoginFailCount,
		"autoLoginFallback":   autoLoginFallback,
		"autoLoginError":      autoLoginError,
		"sessionAlive":        sessionAlive,
		"oauthLoginUrl":       s.deps.Venue.OAuthLoginURL(),
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Account  string `json:"account"`
		Password string `json:"password"`
		Captcha  string `json:"captcha"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的请求体")
		return
	}

	err := s.deps.Auth.Login(r.Context(), req.Account, req.Password, req.Captcha)
	if err == nil {
		s.deps.Session.SetCredentials(req.Account, req.Password)
		s.persistSessionAuthToVault()
		log.Printf("[api][auth] manual login succeeded")
		writeJSON(w, http.StatusOK, map[string]any{
			"status":            "ok",
			"account":           s.deps.Session.Account(),
			"hasMemoryPassword": s.deps.Session.HasMemoryPassword(),
		})
		return
	}

	var mfaErr *auth.MFANeededError
	if errors.As(err, &mfaErr) {
		log.Printf("[api][auth] manual login requires MFA (safety=%v): %s", mfaErr.IsSafetyVerify, mfaErr.Reason)
		writeJSON(w, http.StatusOK, map[string]any{
			"status":         "mfa_needed",
			"state":          mfaErr.State,
			"reason":         mfaErr.Reason,
			"isSafetyVerify": mfaErr.IsSafetyVerify,
		})
		return
	}

	var capErr *auth.CaptchaNeededError
	if errors.As(err, &capErr) {
		log.Printf("[api][auth] manual login requires captcha: %s", capErr.Message)
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  "captcha_needed",
			"message": capErr.Message,
		})
		return
	}

	var choiceErr *auth.AccountChoiceNeededError
	if errors.As(err, &choiceErr) {
		log.Printf("[api][auth] manual login requires account choice (%d options)", len(choiceErr.Choices))
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  "account_choice_needed",
			"choices": choiceErr.Choices,
		})
		return
	}

	log.Printf("[api][auth] manual login failed: %v", err)
	if errors.Is(err, auth.ErrRateLimited) || errors.Is(err, auth.ErrCASThrottled) {
		writeError(w, http.StatusTooManyRequests, err.Error())
		return
	}
	writeError(w, http.StatusUnauthorized, err.Error())
}

func (s *Server) handleAuthCaptcha(w http.ResponseWriter, r *http.Request) {
	data, ct, err := s.deps.Auth.FetchCaptcha(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleMFAInit(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Type string `json:"type"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	res, err := s.deps.Auth.InitMFA(r.Context(), req.Type)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleMFASend(w http.ResponseWriter, r *http.Request) {
	if err := s.deps.Auth.SendMFACode(r.Context()); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMFAVerify(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code        string `json:"code"`
		TrustDevice bool   `json:"trustDevice"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的请求体")
		return
	}
	if err := s.deps.Auth.VerifyMFACode(r.Context(), req.Code, req.TrustDevice); err != nil {
		var choiceErr *auth.AccountChoiceNeededError
		if errors.As(err, &choiceErr) {
			writeJSON(w, http.StatusOK, map[string]any{
				"status":  "account_choice_needed",
				"choices": choiceErr.Choices,
			})
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.persistSessionAuthToVault()
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) handleAccountChoice(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Label string `json:"label"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的请求体")
		return
	}
	if err := s.deps.Auth.ChooseAccount(r.Context(), req.Label); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.persistSessionAuthToVault()
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.deps.Engine.Stop()
	s.deps.Session.Clear()
	_ = s.deps.Store.SetAccount("")
	if s.deps.Vault != nil {
		if err := s.deps.Vault.ClearAll(); err != nil {
			writeError(w, http.StatusInternalServerError, "清理本地加密凭据失败: "+err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleVaultStatus(w http.ResponseWriter, r *http.Request) {
	var st vault.Status
	if s.deps.Vault != nil {
		st = s.deps.Vault.Status()
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleSetPayPassword(w http.ResponseWriter, r *http.Request) {
	if s.deps.Vault == nil {
		writeError(w, http.StatusInternalServerError, "凭据保险箱未初始化")
		return
	}
	var req struct {
		PayPassword string `json:"payPassword"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "无效的请求体")
		return
	}
	if err := s.deps.Vault.SetPayPassword(req.PayPassword); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	st := s.deps.Vault.Status()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"hasPayPassword": st.HasPayPassword,
	})
}
