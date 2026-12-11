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
	"time"
)

type MFAFlow string

const (
	MFAFlowMFA MFAFlow = "mfa"
	MFAFlowSec MFAFlow = "sec"
)

type MFAInfo struct {
	Type            string  `json:"type"`
	State           string  `json:"state"`
	GID             string  `json:"gid"`
	AttestServerURL string  `json:"attestServerUrl"`
	SecurePhone     string  `json:"securePhone,omitempty"`
	SecureEmail     string  `json:"secureEmail,omitempty"`
	Flow            MFAFlow `json:"flow"`
	TrustAgent      string  `json:"trustAgent"`
}

type MFAInitResult struct {
	Target         string `json:"target"`
	Type           string `json:"type"`
	IsSafetyVerify bool   `json:"isSafetyVerify"`
}

func (s *Service) InitMFA(ctx context.Context, mfaType string) (*MFAInitResult, error) {
	if mfaType != "securephone" && mfaType != "secureemail" {
		mfaType = "securephone"
	}

	s.mu.Lock()
	mfaState := s.pendingMFAState
	flow := MFAFlowMFA
	if s.currentMFA != nil {
		if mfaState == "" {
			mfaState = s.currentMFA.State
		}
		if s.currentMFA.Flow == MFAFlowSec {
			flow = MFAFlowSec
		}
	}
	s.mu.Unlock()

	if mfaState == "" {
		return nil, fmt.Errorf("没有可用的MFA状态，请先登录")
	}

	reqURL := fmt.Sprintf("%s/cas/%s/initByType/%s?state=%s", s.casBaseURL, flow, mfaType, mfaState)
	resp, err := s.mgr.Client().R().SetContext(ctx).Get(reqURL)
	if err != nil {
		return nil, fmt.Errorf("MFA初始化失败: %w", err)
	}

	var j struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			GID             string `json:"gid"`
			AttestServerURL string `json:"attestServerUrl"`
			SecurePhone     string `json:"securePhone"`
			SecureEmail     string `json:"secureEmail"`
		} `json:"data"`
	}
	if err := json.Unmarshal(resp.Body(), &j); err != nil {
		return nil, fmt.Errorf("解析MFA初始化响应失败: %w", err)
	}
	if j.Code != 0 {
		msg := j.Message
		if msg == "" {
			msg = fmt.Sprintf("code=%d", j.Code)
		}
		stdlog.Printf("[auth][mfa] init failed (flow=%s type=%s): %s", flow, mfaType, msg)
		return nil, fmt.Errorf("MFA初始化失败: %s", msg)
	}

	attestURL := strings.TrimRight(j.Data.AttestServerURL, "/")
	if attestURL == "" {
		attestURL = s.casBaseURL + "/attest"
	}

	info := &MFAInfo{
		Type:            mfaType,
		State:           mfaState,
		GID:             j.Data.GID,
		AttestServerURL: attestURL,
		SecurePhone:     j.Data.SecurePhone,
		SecureEmail:     j.Data.SecureEmail,
		Flow:            flow,
	}
	s.mu.Lock()
	s.currentMFA = info
	s.mu.Unlock()

	target := j.Data.SecurePhone
	if mfaType == "secureemail" {
		target = j.Data.SecureEmail
	}
	return &MFAInitResult{
		Target:         target,
		Type:           mfaType,
		IsSafetyVerify: flow == MFAFlowSec,
	}, nil
}

func (s *Service) SendMFACode(ctx context.Context) error {
	return s.sendMFACodeAttempt(ctx, 0)
}

func (s *Service) sendMFACodeAttempt(ctx context.Context, depth int) error {
	s.mu.Lock()
	info := s.currentMFA
	s.mu.Unlock()
	if info == nil || info.GID == "" {
		return fmt.Errorf("MFA未初始化")
	}

	reqURL := fmt.Sprintf("%s/api/guard/%s/send", info.AttestServerURL, info.Type)
	resp, err := s.mgr.Client().R().SetContext(ctx).
		SetBody(map[string]string{"gid": info.GID}).
		Post(reqURL)
	if err != nil {
		return fmt.Errorf("发送验证码失败: %w", err)
	}

	var j struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Result string `json:"result"`
		} `json:"data"`
	}
	_ = json.Unmarshal(resp.Body(), &j)
	if j.Code != 0 {
		if j.Data.Result == "expired" && depth == 0 {
			timer := time.NewTimer(500 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
			if _, err := s.InitMFA(ctx, info.Type); err != nil {
				return err
			}
			return s.sendMFACodeAttempt(ctx, depth+1)
		}
		if j.Message != "" {
			return fmt.Errorf("发送验证码失败: %s", j.Message)
		}
		return fmt.Errorf("发送验证码失败")
	}
	return nil
}

func (s *Service) VerifyMFACode(ctx context.Context, code string, trustDevice bool) error {
	s.mu.Lock()
	info := s.currentMFA
	s.mu.Unlock()
	if info == nil || info.GID == "" {
		return fmt.Errorf("MFA未初始化")
	}

	reqURL := fmt.Sprintf("%s/api/guard/%s/valid", info.AttestServerURL, info.Type)
	resp, err := s.mgr.Client().R().SetContext(ctx).
		SetBody(map[string]string{"gid": info.GID, "code": strings.TrimSpace(code)}).
		Post(reqURL)
	if err != nil {
		return fmt.Errorf("验证码校验失败: %w", err)
	}

	var j struct {
		Code int `json:"code"`
		Data struct {
			Status any `json:"status"`
		} `json:"data"`
	}
	if err := json.Unmarshal(resp.Body(), &j); err != nil {
		return fmt.Errorf("解析验证响应失败: %w", err)
	}

	statusOK := false
	switch v := j.Data.Status.(type) {
	case float64:
		statusOK = v == 2
	case string:
		statusOK = v == "2"
	}
	if j.Code != 0 || !statusOK {
		stdlog.Printf("[auth][mfa] verify rejected (flow=%s type=%s code=%d)", info.Flow, info.Type, j.Code)
		return fmt.Errorf("验证码错误")
	}
	stdlog.Printf("[auth][mfa] code verified (flow=%s type=%s trustDevice=%v)", info.Flow, info.Type, trustDevice)

	s.mu.Lock()
	if s.currentMFA != nil {
		if trustDevice {
			s.currentMFA.TrustAgent = "true"
		} else {
			s.currentMFA.TrustAgent = "false"
		}
	}
	s.mu.Unlock()

	if info.Flow == MFAFlowSec {
		return s.finishSafetyVerify(ctx)
	}
	return s.completeLoginAfterMFA(ctx)
}

func (s *Service) finishSafetyVerify(ctx context.Context) error {
	s.mu.Lock()
	targetURL := s.safetyVerifyURL
	secExec := s.safetyVerifyExecution
	secState := s.safetyVerifySecState
	eventID := s.safetyEventID
	if eventID == "" {
		eventID = "submit"
	}
	submitVal := s.safetySubmitValue
	if submitVal == "" {
		submitVal = "Login1"
	}
	s.mu.Unlock()

	if targetURL == "" {
		return fmt.Errorf("没有待处理的Safety Verify")
	}

	fpID := s.visitorID()

	form := url.Values{
		"secState":    {secState},
		"execution":   {secExec},
		"_eventId":    {eventID},
		"geolocation": {""},
		"fpVisitorId": {fpID},
		"submit":      {submitVal},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("创建Safety Verify提交请求失败: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", targetURL)

	resp, err := s.mgr.Client().GetClient().Do(req)
	if err != nil {
		return fmt.Errorf("Safety Verify提交失败: %w", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()

	s.mu.Lock()
	s.safetyVerifyURL = ""
	s.safetyVerifyExecution = ""
	s.safetyVerifySecState = ""
	s.currentMFA = nil
	s.pendingMFAState = ""
	s.mu.Unlock()

	if resp.StatusCode == http.StatusUnauthorized {
		stdlog.Printf("[auth][mfa] safety verify returned HTTP 401")
		return fmt.Errorf("二次认证失败")
	}
	if isSafetyVerifyPage(body) {
		stdlog.Printf("[auth][mfa] safety verify returned safety page again")
		return fmt.Errorf("二次认证未通过，请重试")
	}
	if msg := extractAlertMessage(body); msg != "" {
		stdlog.Printf("[auth][mfa] safety verify alert: %s", msg)
		return fmt.Errorf("二次认证失败: %s", msg)
	}
	if choices := extractAccountChoices(body); len(choices) > 0 {
		s.mu.Lock()
		s.accountChoiceExecution = extractExecution(body)
		s.accountChoices = choices
		s.mu.Unlock()
		return &AccountChoiceNeededError{Choices: choices}
	}
	if resp.StatusCode == http.StatusTooManyRequests || isRateLimitText(string(body)) {
		stdlog.Printf("[auth][mfa] safety verify landing rate-limited")
		return ErrRateLimited
	}

	if HasUserNo(string(body)) {
		s.markLoginSuccess()
		return nil
	}
	if alive, checkErr := s.CheckSessionAlive(ctx); alive {
		s.markLoginSuccess()
		return nil
	} else if errors.Is(checkErr, ErrRateLimited) {
		return ErrRateLimited
	}
	if s.mgr.HasMemoryPassword() {
		return s.completeLoginAfterMFA(ctx)
	}
	stdlog.Printf("[auth][mfa] safety verify passed but venue session not established")
	return fmt.Errorf("二次认证通过但未能建立场馆系统会话")
}
