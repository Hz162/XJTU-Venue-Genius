package engine

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
	"xjtu-venue-genius/internal/auth"
	"xjtu-venue-genius/internal/config"
	"xjtu-venue-genius/internal/venue"
)

// SessionReadiness describes the most recent business-session verification,
// not merely the locally remembered login state.
type SessionReadiness struct {
	State     string    `json:"state"`
	Stage     string    `json:"stage"`
	CheckedAt time.Time `json:"checkedAt"`
	Message   string    `json:"message"`
}

type sessionReadinessFlight struct {
	group singleflight.Group
	mu    sync.Mutex
	last  SessionReadiness
}

func (e *Engine) checkSessionReady(ctx context.Context, rule config.WatchRule, stage string) {
	if ctx.Err() != nil {
		return
	}
	e.setSessionReadiness(rule.ID, SessionReadiness{
		State: "probing", Stage: stage, CheckedAt: e.nowFn(), Message: "正在检查场馆业务会话",
	})
	timeout := 20 * time.Second
	if stage == "late" {
		timeout = 6 * time.Second
	}
	callerCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var checked SessionReadiness
	for {
		resultCh := e.readinessFlight.group.DoChan("business-session", func() (any, error) {
			// Same-stage rules share a recent successful observation. A late
			// caller joining an early flight rechecks after it completes.
			e.readinessFlight.mu.Lock()
			last := e.readinessFlight.last
			e.readinessFlight.mu.Unlock()
			if last.Stage == stage && !last.CheckedAt.IsZero() && e.nowFn().Sub(last.CheckedAt) >= 0 && e.nowFn().Sub(last.CheckedAt) < time.Second {
				return last, nil
			}
			result := e.verifyBusinessSession(callerCtx)
			result.Stage, result.CheckedAt = stage, e.nowFn()
			e.readinessFlight.mu.Lock()
			e.readinessFlight.last = result
			e.readinessFlight.mu.Unlock()
			return result, nil
		})
		select {
		case <-callerCtx.Done():
			if ctx.Err() == nil {
				e.setSessionReadiness(rule.ID, SessionReadiness{State: "unavailable", Stage: stage, CheckedAt: e.nowFn(), Message: "场馆会话检查超时，登录就绪状态未确认"})
			}
			return
		case result := <-resultCh:
			checked = result.Val.(SessionReadiness)
		}
		if ctx.Err() != nil && checked.State != "manual_required" {
			return
		}
		if stage != "late" || checked.Stage == "late" || checked.State == "manual_required" {
			break
		}
		// DoChan removes the completed flight before delivering its result.
		// Rejoin with the remaining caller deadline for a true late-stage probe.
	}

	e.setSessionReadiness(rule.ID, checked)
	if checked.State == "manual_required" {
		e.Stop()
	}
}

func (e *Engine) setSessionReadiness(ruleID string, status SessionReadiness) {
	e.mu.Lock()
	if e.warmupStatus == nil {
		e.warmupStatus = make(map[string]SessionReadiness)
	}
	previous := e.warmupStatus[ruleID]
	// A slower early probe must not overwrite a late-stage result.
	if previous.Stage == "late" && status.Stage == "early" {
		e.mu.Unlock()
		return
	}
	e.warmupStatus[ruleID] = status
	e.mu.Unlock()
	e.publishStatus()
}

func (e *Engine) probeBusinessSession(ctx context.Context) error {
	if prober, ok := e.api.(venue.BusinessSessionProber); ok {
		return prober.ProbeBusinessSession(ctx)
	}
	_, err := e.api.FetchOrders(ctx, 1, 1)
	return err
}

func (e *Engine) verifyBusinessSession(ctx context.Context) SessionReadiness {
	err := e.probeBusinessSession(ctx)
	if err == nil {
		return SessionReadiness{State: "ready", Message: "场馆业务会话已验证，等待放号"}
	}
	if !errors.Is(err, venue.ErrAuthExpired) {
		return SessionReadiness{State: "unavailable", Message: fmt.Sprintf("暂时无法验证场馆会话：%v", err)}
	}
	if e.authSvc == nil || e.mgr == nil {
		return e.readinessManualRequired("场馆登录已失效，请重新登录", nil)
	}
	if !e.mgr.HasMemoryPassword() {
		e.mu.Lock()
		vs := e.vault
		e.mu.Unlock()
		if vs != nil {
			if creds, loadErr := vs.Load(); loadErr == nil && creds.Account != "" && creds.LoginPassword != "" {
				e.mgr.SetCredentials(creds.Account, creds.LoginPassword)
			}
		}
	}
	if err = e.authSvc.SilentRelogin(ctx); err != nil {
		var mfaErr *auth.MFANeededError
		if errors.As(err, &mfaErr) {
			return e.readinessManualRequired("需要短信或邮箱验证，请完成登录后再检查", mfaErr)
		}
		var captchaErr *auth.CaptchaNeededError
		var accountErr *auth.AccountChoiceNeededError
		if errors.Is(err, auth.ErrNoMemoryPassword) || errors.As(err, &captchaErr) || errors.As(err, &accountErr) {
			return e.readinessManualRequired(err.Error(), nil)
		}
		var netErr net.Error
		if errors.Is(err, auth.ErrRateLimited) || errors.Is(err, auth.ErrCASThrottled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) || errors.As(err, &netErr) {
			return SessionReadiness{State: "unavailable", Message: fmt.Sprintf("登录恢复暂不可用：%v", err)}
		}
		return SessionReadiness{State: "failed", Message: fmt.Sprintf("登录恢复失败：%v", err)}
	}
	// OAuth/CAS success is insufficient: the actual venue business session may
	// still be absent, so no ready state is emitted until this probe succeeds.
	if err = e.probeBusinessSession(ctx); err != nil {
		if errors.Is(err, venue.ErrAuthExpired) {
			return SessionReadiness{State: "failed", Message: "静默登录后场馆业务会话仍未建立，请重新登录"}
		}
		return SessionReadiness{State: "unavailable", Message: fmt.Sprintf("登录后暂时无法验证场馆会话：%v", err)}
	}
	e.appendLog("success", "冲刺预热：已恢复并验证场馆业务会话")
	return SessionReadiness{State: "ready", Message: "场馆业务会话已恢复并验证，等待放号"}
}

func (e *Engine) readinessManualRequired(message string, mfa *auth.MFANeededError) SessionReadiness {
	e.appendLog("warn", "冲刺预热："+message)
	if mfa != nil {
		e.broadcaster.Publish(Event{Type: "auth_mfa_required", Data: mfa})
	} else {
		e.broadcaster.Publish(Event{Type: "auth_expired", Data: map[string]string{"message": message}})
	}
	return SessionReadiness{State: "manual_required", Message: message}
}
