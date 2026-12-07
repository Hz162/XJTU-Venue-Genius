package main

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"xjtu-venue-genius/internal/auth"
)

// fakeMFAService 记录 MFA 编排调用。
type fakeMFAService struct {
	initCalls   int
	sendCalls   int
	verifyCodes []string
	verifyErr   error
	verifyTrust []bool

	loginCalls int
	loginErr   error
	alive      bool
}

func (f *fakeMFAService) IsSessionAlive(ctx context.Context) bool { return f.alive }
func (f *fakeMFAService) Login(ctx context.Context, account, password, captcha string) error {
	f.loginCalls++
	return f.loginErr
}
func (f *fakeMFAService) InitMFA(ctx context.Context, mfaType string) (*auth.MFAInitResult, error) {
	f.initCalls++
	return &auth.MFAInitResult{Target: "138****0000", Type: mfaType}, nil
}
func (f *fakeMFAService) SendMFACode(ctx context.Context) error {
	f.sendCalls++
	return nil
}
func (f *fakeMFAService) VerifyMFACode(ctx context.Context, code string, trustDevice bool) error {
	f.verifyCodes = append(f.verifyCodes, code)
	f.verifyTrust = append(f.verifyTrust, trustDevice)
	return f.verifyErr
}

func TestRunMFAFlow(t *testing.T) {
	mfaNeeded := &auth.MFANeededError{State: "st-1", Reason: "need mfa"}

	t.Run("direct login success skips mfa sms", func(t *testing.T) {
		fake := &fakeMFAService{loginErr: nil}
		err := runMFAFlow(context.Background(), fake, "acc", "pwd", func() (string, error) {
			t.Fatalf("codeInput must not be called when login succeeds without MFA")
			return "", nil
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if fake.initCalls != 0 || fake.sendCalls != 0 {
			t.Fatalf("expected 0 init/send calls, got init=%d send=%d", fake.initCalls, fake.sendCalls)
		}
	})

	t.Run("full flow with valid code", func(t *testing.T) {
		fake := &fakeMFAService{loginErr: mfaNeeded}
		err := runMFAFlow(context.Background(), fake, "acc", "pwd", func() (string, error) {
			return "123456", nil
		})
		if err != nil {
			t.Fatalf("flow failed: %v", err)
		}
		if fake.loginCalls != 1 || fake.initCalls != 1 || fake.sendCalls != 1 {
			t.Fatalf("calls: login=%d init=%d send=%d", fake.loginCalls, fake.initCalls, fake.sendCalls)
		}
		if len(fake.verifyCodes) != 1 || fake.verifyCodes[0] != "123456" || !fake.verifyTrust[0] {
			t.Fatalf("verify codes=%v trust=%v", fake.verifyCodes, fake.verifyTrust)
		}
	})

	t.Run("verify failure propagates", func(t *testing.T) {
		fake := &fakeMFAService{loginErr: mfaNeeded, verifyErr: fmt.Errorf("验证码错误")}
		err := runMFAFlow(context.Background(), fake, "acc", "pwd", func() (string, error) {
			return "000000", nil
		})
		if err == nil || !strings.Contains(err.Error(), "MFA 验证失败") {
			t.Fatalf("expected verify error, got: %v", err)
		}
	})

	t.Run("empty code rejected", func(t *testing.T) {
		fake := &fakeMFAService{loginErr: mfaNeeded}
		err := runMFAFlow(context.Background(), fake, "acc", "pwd", func() (string, error) {
			return "  ", nil
		})
		if err == nil || !strings.Contains(err.Error(), "验证码为空") {
			t.Fatalf("expected empty-code error, got: %v", err)
		}
	})
}
