package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"xjtu-venue-genius/internal/auth"
)

// mfaCapable 是 MFA 流需要的 auth.Service 方法子集。
type mfaCapable interface {
	Login(ctx context.Context, account, password, captcha string) error
	InitMFA(ctx context.Context, mfaType string) (*auth.MFAInitResult, error)
	SendMFACode(ctx context.Context) error
	VerifyMFACode(ctx context.Context, code string, trustDevice bool) error
	IsSessionAlive(ctx context.Context) bool
}

// runMFAFlow 编排一次 MFA 登录：Login（触发 MFA 状态）→ InitMFA → SendMFACode
// → codeInput 读验证码 → VerifyMFACode。登录成功后 cookie 由调用方 SaveCookies 落盘。
func runMFAFlow(ctx context.Context, svc mfaCapable, account, password string, codeInput func() (string, error)) error {
	if err := svc.Login(ctx, account, password, ""); err == nil {
		return nil
	} else {
		var mfa *auth.MFANeededError
		if !errors.As(err, &mfa) {
			return fmt.Errorf("登录失败: %w", err)
		}
	}
	if _, err := svc.InitMFA(ctx, "securephone"); err != nil {
		return fmt.Errorf("MFA 初始化失败: %w", err)
	}
	if err := svc.SendMFACode(ctx); err != nil {
		return fmt.Errorf("发送验证码失败: %w", err)
	}
	code, err := codeInput()
	if err != nil {
		return err
	}
	if strings.TrimSpace(code) == "" {
		return fmt.Errorf("验证码为空")
	}
	if err := svc.VerifyMFACode(ctx, code, true); err != nil {
		return fmt.Errorf("MFA 验证失败: %w", err)
	}
	return nil
}

// runMFAMode 是 CLI 的 mfa 模式：交互式完成 MFA 登录并保存 cookie，
// 之后 images/probe 模式即可凭 cookie 免登录。
// force=true 时跳过探活短路，强制走完整 OAuth→CAS→MFA 链路
// （半登录态的探活会通过但 tobook 会报 USERNOTLOGINYET，必须强制重登）。
func runMFAMode(ctx context.Context, opts *options, force bool, w io.Writer) error {
	mgr := newManagerFor(opts)
	if !force {
		_ = mgr.LoadCookies()
	}
	authSvc := newAuthService(mgr, opts.baseURL)

	if !force && authSvc.IsSessionAlive(ctx) {
		fmt.Fprintln(w, "已有活会话（cookie 有效），无需重新登录。")
		_ = mgr.SaveCookies()
		return nil
	}
	if force {
		fmt.Fprintln(w, "强制重登：清空现有 cookie 走完整登录链路…")
		mgr.Clear()
	}

	reader := bufio.NewReader(os.Stdin)
	fmt.Fprintf(w, "账号 %s 发起 MFA 登录：短信验证码将发送到绑定手机。\n", maskAccount(opts.account))

	// 验证码来源三选一（优先级从高到低）：
	//  1. -code 旗标/环境变量：进程先发短信，然后用给定的码直接校验（不等待）
	//  2. -code-file 指定的文件：发短信后轮询该文件，出现内容即读作验证码
	//     —— 适配无人值守：短信发出后进程驻留，用户把码告诉 Claude，
	//     Claude 写入该文件，同一进程完成校验，不再触发新短信。
	//  3. stdin 交互输入（人工直接跑命令时）
	codeFile := strings.TrimSpace(opts.codeFile)
	var codeInput func() (string, error)
	switch {
	case strings.TrimSpace(opts.code) != "":
		code := strings.TrimSpace(opts.code)
		codeInput = func() (string, error) { return code, nil }
	case codeFile != "":
		fmt.Fprintf(w, "等待验证码写入文件 %s （10 分钟超时）…\n", codeFile)
		_ = os.Remove(codeFile)
		codeInput = func() (string, error) {
			deadline := time.Now().Add(10 * time.Minute)
			for time.Now().Before(deadline) {
				select {
				case <-ctx.Done():
					return "", ctx.Err()
				default:
				}
				raw, err := os.ReadFile(codeFile)
				if err == nil && len(strings.TrimSpace(string(raw))) > 0 {
					return strings.TrimSpace(string(raw)), nil
				}
				time.Sleep(2 * time.Second)
			}
			return "", fmt.Errorf("等待验证码超时（%s）", codeFile)
		}
	default:
		codeInput = func() (string, error) {
			fmt.Fprint(w, "请输入收到的验证码: ")
			line, rerr := reader.ReadString('\n')
			if rerr != nil && line == "" {
				return "", fmt.Errorf("读取验证码失败: %w", rerr)
			}
			return strings.TrimSpace(line), nil
		}
	}

	err := runMFAFlow(ctx, authSvc, opts.account, opts.password, codeInput)
	if err != nil {
		return err
	}
	if !authSvc.IsSessionAlive(ctx) {
		return fmt.Errorf("MFA 通过但会话未建立")
	}
	if err := mgr.SaveCookies(); err != nil {
		return fmt.Errorf("保存 cookie 失败: %w", err)
	}
	fmt.Fprintf(w, "✓ MFA 登录成功，cookie 已存到 %s —— 后续 images/probe 模式可直接运行。\n", opts.configDir)
	return nil
}

func maskAccount(a string) string {
	r := []rune(strings.TrimSpace(a))
	if len(r) <= 4 {
		return "***"
	}
	return string(r[:3]) + "****" + string(r[len(r)-2:])
}
