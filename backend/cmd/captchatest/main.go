// captchatest 是滑动验证码解题效果的真实服务器测试工具。
//
// 业务逻辑（登录、验证码获取、提交）全部复用 backend/internal 既有实现，
// 本工具不修改它们；解题与轨迹算法从 frontend/lib/services/slider_solver.dart
// 逐行移植（solver.go / track.go）。
//
// 用法示例（账号密码经环境变量或旗标传入，不落盘）：
//
//	go run ./cmd/captchatest -mode images -n 40
//	go run ./cmd/captchatest -mode probe -n 40 -offset auto
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"xjtu-venue-genius/internal/auth"
	"xjtu-venue-genius/internal/session"
	"xjtu-venue-genius/internal/venue"
)

type options struct {
	mode        string // images | probe
	n           int
	outDir      string
	account     string
	password    string
	configDir   string
	venueID     int
	date        string
	intervalMS  int
	offset      string // raw | margin | auto
	baseURL     string
	force       bool
	code        string // mfa 模式：直接给定验证码
	codeFile    string // mfa 模式：轮询此文件取验证码（无人值守场景）
}

func envOr(k, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return fallback
}

func main() {
	opts := &options{}
	flag.StringVar(&opts.mode, "mode", "images", "测试模式：images（拉图+对照页）或 probe（满时段闭环探测）")
	flag.IntVar(&opts.n, "n", 20, "尝试次数")
	flag.StringVar(&opts.outDir, "out", "", "输出目录（默认 .captchatest/<时间戳>）")
	flag.StringVar(&opts.account, "account", envOr("XJTU_CAPTCHA_ACCOUNT", ""), "校园卡账号（学号/手机号）")
	flag.StringVar(&opts.password, "password", envOr("XJTU_CAPTCHA_PASSWORD", ""), "校园卡密码")
	flag.StringVar(&opts.configDir, "config-dir", envOr("XJTU_CAPTCHA_CONFIG_DIR", ".captchatest-config"), "cookie 落盘目录（与正式 App 配置隔离）")
	flag.IntVar(&opts.venueID, "venue-id", 0, "probe 模式：目标场馆 ID（0=自动挑第一个）")
	flag.StringVar(&opts.date, "date", "", "probe 模式：目标日期 YYYY-MM-DD（0=今天）")
	flag.IntVar(&opts.intervalMS, "interval-ms", 1200, "两次尝试间隔毫秒（对服务器友好）")
	flag.StringVar(&opts.offset, "offset", "auto", "位移口径：raw（缺口左缘直映射）| margin（减滑块 alpha 边距）| auto（交替）")
	flag.StringVar(&opts.baseURL, "base-url", session.VenueBaseURL, "服务器根地址（默认真实服务器；可指向本地 mock 冒烟）")
	flag.BoolVar(&opts.force, "force", false, "mfa 模式：强制清 cookie 走完整登录链路（probe 报 USERNOTLOGINYET 时用）")
	flag.StringVar(&opts.code, "code", envOr("XJTU_CAPTCHA_MFA_CODE", ""), "mfa 模式：直接给定短信验证码（发一条短信后立即校验，不再重发）")
	flag.StringVar(&opts.codeFile, "code-file", "", "mfa 模式：发短信后轮询此文件取验证码（无人值守：Claude 把码写进文件，同进程完成校验）")
	flag.Parse()

	if err := run(opts, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "错误:", err)
		os.Exit(exitCodeOf(err))
	}
}

func exitCodeOf(err error) int {
	var mfa *auth.MFANeededError
	var capErr *auth.CaptchaNeededError
	switch {
	case errors.As(err, &mfa), errors.As(err, &capErr):
		return 2
	}
	return 1
}

func run(opts *options, w io.Writer) error {
	if opts.account == "" || opts.password == "" {
		return fmt.Errorf("缺少账号或密码：请用 -account/-password 或环境变量 XJTU_CAPTCHA_ACCOUNT / XJTU_CAPTCHA_PASSWORD 传入")
	}
	if opts.mode != "images" && opts.mode != "probe" && opts.mode != "mfa" {
		return fmt.Errorf("未知模式 %q（可选 images / probe / mfa）", opts.mode)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	if opts.mode == "mfa" {
		return runMFAMode(ctx, opts, opts.force, w)
	}

	client, mgr, err := newSession(ctx, opts)
	if err != nil {
		return err
	}
	defer func() { _ = mgr.SaveCookies() }()

	switch opts.mode {
	case "images":
		return runImages(ctx, client, opts, w)
	case "probe":
		_, err := runProbe(ctx, client, opts, w)
		return err
	}
	return fmt.Errorf("unreachable")
}

// newManagerFor / newAuthService 是会话构造的公共入口（mfa 模式与 newSession 共用）。
func newManagerFor(opts *options) *session.Manager {
	return session.NewManager(opts.configDir)
}

func newAuthService(mgr *session.Manager, baseURL string) *auth.Service {
	return auth.NewService(mgr, baseURL)
}

// newSession 建立已登录的会话：先尝试恢复 cookie，不活则登录。
// 测试目录没有活会话时，若正式 App 配置目录有 cookies.json 则复制一份兜底
// （只读复制，绝不回写 App 目录）。
// 返回 warmClientAdapter（透传全部 venue.Client 方法并补 show.html 预热）。
func newSession(ctx context.Context, opts *options) (fullClient, *session.Manager, error) {
	mgr := newManagerFor(opts)
	if err := mgr.LoadCookies(); err != nil {
		return nil, nil, fmt.Errorf("读取 cookie 失败: %w", err)
	}
	authSvc := newAuthService(mgr, opts.baseURL)
	client := venue.NewClient(mgr, authSvc, opts.baseURL)

	if !authSvc.IsSessionAlive(ctx) {
		// 兜底：借用正式 App 配置目录里的 cookie（只读复制）
		if borrowed := borrowAppCookies(opts.configDir); borrowed {
			_ = mgr.LoadCookies()
		}
	}
	if !authSvc.IsSessionAlive(ctx) {
		if err := authSvc.Login(ctx, opts.account, opts.password, ""); err != nil {
			var mfa *auth.MFANeededError
			var capErr *auth.CaptchaNeededError
			var choice *auth.AccountChoiceNeededError
			switch {
			case errors.As(err, &mfa):
				if mfa.IsSafetyVerify {
					return nil, nil, fmt.Errorf("登录需要二次安全认证（%s）——请先用 App 正常登录一次以建立受信会话，或把 App 的 cookies.json 复制到 %s", mfa.Reason, opts.configDir)
				}
				return nil, nil, fmt.Errorf("登录需要 MFA 短信/邮箱验证（%s）——本工具无法完成 MFA；请先用 App 登录后把其 cookies.json 复制到 %s", mfa.Reason, opts.configDir)
			case errors.As(err, &capErr):
				return nil, nil, fmt.Errorf("登录需要图片验证码（%s）——多次失败后触发；稍后再试或先用 App 登录一次", capErr.Message)
			case errors.As(err, &choice):
				return nil, nil, fmt.Errorf("登录需要选择账户身份（%d 个候选）——请先用 App 登录一次", len(choice.Choices))
			}
			return nil, nil, fmt.Errorf("登录失败: %w", err)
		}
	}
	return &warmClientAdapter{inner: client, mgr: mgr, base: strings.TrimRight(opts.baseURL, "/")}, mgr, nil
}

// borrowAppCookies 把正式 App 配置目录的 cookies.json 复制到测试目录（只读借用）。
func borrowAppCookies(destDir string) bool {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		return false
	}
	src := filepath.Join(appData, "xjtu-venue-genius", "cookies.json")
	data, err := os.ReadFile(src)
	if err != nil || len(data) == 0 {
		return false
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return false
	}
	return os.WriteFile(filepath.Join(destDir, "cookies.json"), data, 0o600) == nil
}
