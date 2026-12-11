package venue

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"xjtu-venue-genius/internal/auth"
	"xjtu-venue-genius/internal/session"
)

// BusinessSessionProber checks an authenticated business endpoint without
// silently logging in. Callers can distinguish expiry from transport failures.
type BusinessSessionProber interface {
	ProbeBusinessSession(context.Context) error
}

func (c *Client) ProbeBusinessSession(ctx context.Context) error {
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	release, err := c.queryBudget.acquire(probeCtx)
	if err != nil {
		return err
	}
	defer release()
	endpoint := c.baseURL + "/yyuser/searchorder.html"
	resp, err := c.mgr.Client().R().SetContext(probeCtx).
		SetHeader("Referer", endpoint).
		SetHeader("X-Requested-With", "XMLHttpRequest").
		SetQueryParams(map[string]string{"page": "1", "rows": "1", "_": fmt.Sprint(time.Now().UnixMilli())}).
		Get(endpoint)
	if err != nil {
		return err
	}
	if limited := c.observeRateLimitResponse(resp); limited != nil {
		return fmt.Errorf("%w: %w", auth.ErrRateLimited, limited)
	}
	// An outage page may contain a login link. HTTP failures take precedence
	// over body markers, so a 429/5xx never starts credential recovery.
	switch resp.StatusCode() {
	case http.StatusUnauthorized, http.StatusForbidden:
		return ErrAuthExpired
	case http.StatusTooManyRequests:
		return auth.ErrRateLimited
	}
	if resp.StatusCode() < 200 || resp.StatusCode() >= 300 {
		return fmt.Errorf("会话检查失败（HTTP %d）", resp.StatusCode())
	}
	body := decodeBody(resp.Body())
	if strings.Contains(body, "请求频繁") {
		return auth.ErrRateLimited
	}
	if session.IsAuthFailureResponse(responseFinalURL(resp), resp.Body()) {
		return ErrAuthExpired
	}
	var root any
	if err := json.Unmarshal([]byte(body), &root); err != nil {
		return fmt.Errorf("会话检查返回格式异常: %w", err)
	}
	if findOrderArray(root, 0) != nil {
		c.markAuthConfirmed()
		return nil
	}
	// The venue also returns null instead of an array for an empty order list.
	if object, ok := root.(map[string]any); ok {
		if rows, present := object["rows"]; present && rows == nil {
			c.markAuthConfirmed()
			return nil
		}
	}
	return fmt.Errorf("会话检查未返回订单数据")
}
