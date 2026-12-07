package main

import (
	"context"
	"fmt"
	"io"

	"xjtu-venue-genius/internal/session"
)

// reloginSilent 工具侧的静默重登：与 dzhz SiteSession.executeWithReAuth 的
// 重认证+重放一次同构。场馆站的 USERNOTLOGINYET 是认证失效信号
// （探活 /index.html 能过但 tobook 会话已换）。登录凭据从会话内存取。
func reloginSilent(ctx context.Context, opts *options, w io.Writer) error {
	mgr := session.NewManager(opts.configDir)
	if err := mgr.LoadCookies(); err != nil {
		return fmt.Errorf("重登读 cookie 失败: %w", err)
	}
	authSvc := newAuthService(mgr, opts.baseURL)
	if err := authSvc.SilentRelogin(ctx); err != nil {
		return fmt.Errorf("静默重登失败: %w（请重新运行 -mode mfa）", err)
	}
	if err := mgr.SaveCookies(); err != nil {
		return fmt.Errorf("重登后保存 cookie 失败: %w", err)
	}
	fmt.Fprintln(w, "✓ 静默重登成功，cookie 已更新")
	return nil
}
