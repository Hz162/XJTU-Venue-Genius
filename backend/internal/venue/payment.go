package venue

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"xjtu-venue-genius/internal/session"
)

var (
	reAttr       = regexp.MustCompile(`([a-zA-Z0-9_:-]+)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>"']+))`)
	reFormBlock  = regexp.MustCompile(`(?is)<form\b([^>]*)>(.*?)</form>`)
	reInputTag   = regexp.MustCompile(`(?is)<input\b[^>]*>`)
	reSpanTag    = regexp.MustCompile(`(?is)<span\b[^>]*>`)
	reTransAmt   = regexp.MustCompile(`(?is)<span[^>]*\bid\s*=\s*["']?transAmtInput["']?[^>]*>(.*?)</span>`)
	rePayItemDiv = regexp.MustCompile(`(?is)<div[^>]*\bclass\s*=\s*["'][^"']*\bpayitem\b[^"']*["'][^>]*>(.*?)</div>`)
	reIsKeyou    = regexp.MustCompile(`var\s+iskeyou\s*=\s*["']([^"']*)["']`)
	reScanPass   = regexp.MustCompile(`var\s+scanpass\s*=\s*["']([^"']*)["']`)
)

func parseTagAttrs(tag string) map[string]string {
	out := make(map[string]string)
	for _, m := range reAttr.FindAllStringSubmatch(tag, -1) {
		key := strings.ToLower(strings.TrimSpace(m[1]))
		val := m[2]
		if val == "" && m[3] != "" {
			val = m[3]
		} else if val == "" && m[4] != "" {
			val = m[4]
		}
		out[key] = html.UnescapeString(val)
	}
	return out
}

func isSixDigits(s string) bool {
	if len(s) != 6 {
		return false
	}
	for i := 0; i < 6; i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

type cashierSpec struct {
	createOrderURL    *url.URL
	platformOrderID   string
	isNotice          string
	transAmt          float64
	spNonPwdLimit     float64
	hasSpNonPwdLimit  bool
	scanPass          string
	isKeyou           string
	payID             string
	interName         string
	tag               string
}

func parseShowPayForm(showPayHTML, baseRoot string) (string, map[string]string, error) {
	m := reFormBlock.FindStringSubmatch(showPayHTML)
	if len(m) < 3 {
		return "", nil, fmt.Errorf("未在支付准备页找到签名表单（订单可能已支付或已取消）")
	}
	formAttrs := parseTagAttrs(m[1])
	action := strings.TrimSpace(formAttrs["action"])
	if action == "" {
		return "", nil, fmt.Errorf("支付签名表单缺少 action 地址")
	}
	if strings.HasPrefix(action, "/") {
		action = strings.TrimRight(baseRoot, "/") + action
	}
	fields := make(map[string]string)
	for _, inp := range reInputTag.FindAllString(m[2], -1) {
		attrs := parseTagAttrs(inp)
		if name := strings.TrimSpace(attrs["name"]); name != "" {
			fields[name] = attrs["value"]
		}
	}
	if fields["sign"] == "" || fields["thirdorderid"] == "" {
		return "", nil, fmt.Errorf("支付签名参数不完整")
	}
	return action, fields, nil
}

func parseCashierHTML(cashierHTML string, createOrderURL *url.URL) (*cashierSpec, error) {
	spec := &cashierSpec{
		createOrderURL: createOrderURL,
		scanPass:       "0",
		isKeyou:        "0",
	}
	if m := reIsKeyou.FindStringSubmatch(cashierHTML); len(m) > 1 {
		spec.isKeyou = strings.TrimSpace(m[1])
	}
	if m := reScanPass.FindStringSubmatch(cashierHTML); len(m) > 1 {
		spec.scanPass = strings.TrimSpace(m[1])
	}
	if m := reTransAmt.FindStringSubmatch(cashierHTML); len(m) > 1 {
		clean := strings.TrimSpace(reTags.ReplaceAllString(m[1], ""))
		if v, err := strconv.ParseFloat(clean, 64); err == nil {
			spec.transAmt = v
		}
	}

	// Parse #form1 or #txtorderid inputs
	for _, fm := range reFormBlock.FindAllStringSubmatch(cashierHTML, -1) {
		fAttrs := parseTagAttrs(fm[1])
		if strings.EqualFold(fAttrs["id"], "form1") || strings.Contains(fm[2], "txtorderid") {
			for _, inp := range reInputTag.FindAllString(fm[2], -1) {
				ia := parseTagAttrs(inp)
				name := strings.ToLower(strings.TrimSpace(ia["name"]))
				switch name {
				case "orderid":
					if spec.platformOrderID == "" {
						spec.platformOrderID = strings.TrimSpace(ia["value"])
					}
				case "isnotice":
					spec.isNotice = ia["value"]
				}
			}
		}
	}
	if spec.platformOrderID == "" {
		for _, inp := range reInputTag.FindAllString(cashierHTML, -1) {
			ia := parseTagAttrs(inp)
			if strings.EqualFold(ia["id"], "txtorderid") {
				spec.platformOrderID = strings.TrimSpace(ia["value"])
				break
			}
		}
	}
	if spec.platformOrderID == "" {
		return nil, fmt.Errorf("收银台未返回平台交易单号（%s）", extractNotice(cashierHTML))
	}

	// Parse .payitem span attributes, preferring intername="phonep"
	searchScope := cashierHTML
	if pm := rePayItemDiv.FindStringSubmatch(cashierHTML); len(pm) > 1 {
		searchScope = pm[1]
	}
	for _, sp := range reSpanTag.FindAllString(searchScope, -1) {
		sa := parseTagAttrs(sp)
		if sa["payid"] == "" && sa["intername"] == "" {
			continue
		}
		if spec.payID == "" || strings.EqualFold(sa["intername"], "phonep") {
			spec.payID = strings.TrimSpace(sa["payid"])
			spec.interName = strings.TrimSpace(sa["intername"])
			spec.tag = strings.TrimSpace(sa["tag"])
			spec.spNonPwdLimit = 0
			spec.hasSpNonPwdLimit = false
			if rawLim, ok := sa["spnonpwdlimit"]; ok && strings.TrimSpace(rawLim) != "" {
				if v, err := strconv.ParseFloat(strings.TrimSpace(rawLim), 64); err == nil {
					spec.spNonPwdLimit = v
					spec.hasSpNonPwdLimit = true
				}
			}
			if strings.EqualFold(sa["intername"], "phonep") {
				break
			}
		}
	}
	if spec.payID == "" {
		return nil, fmt.Errorf("收银台未找到可用的一卡通电子账户支付通道")
	}
	return spec, nil
}

func (c *Client) PayOrder(ctx context.Context, orderID, payPassword string) (*PayResult, error) {
	orderID = strings.TrimSpace(orderID)
	payPassword = strings.TrimSpace(payPassword)
	if orderID == "" {
		return nil, fmt.Errorf("订单号不能为空")
	}
	payURL := c.PaymentURL(orderID)
	if payPassword != "" && !isSixDigits(payPassword) {
		return &PayResult{
			Success:        false,
			OrderID:        orderID,
			PasswordNeeded: true,
			ErrorKind:      "invalid_password",
			Message:        "校园卡支付密码必须为 6 位数字",
			PaymentURL:     payURL,
		}, nil
	}

	lk := c.orderPayMutex(orderID)
	lk.Lock()
	defer lk.Unlock()

	if paid, amt := c.checkOrderPaidOnce(ctx, orderID); paid {
		log.Printf("[venue][pay] order=%s already paid/confirmed amount=%.2f", orderID, amt)
		return &PayResult{
			Success:    true,
			OrderID:    orderID,
			PaidAmount: amt,
			Message:    "订单已支付成功",
			PaymentURL: payURL,
		}, nil
	}

	res, err := c.executePayFlow(ctx, orderID, payPassword, false)
	if err != nil {
		log.Printf("[venue][pay] order=%s error: %v", orderID, err)
	} else if res != nil {
		log.Printf("[venue][pay] order=%s success=%v amount=%.2f kind=%s pwdNeeded=%v msg=%q",
			orderID, res.Success, res.PaidAmount, res.ErrorKind, res.PasswordNeeded, res.Message)
	}
	return res, err
}

func (c *Client) executePayFlow(ctx context.Context, orderID, payPassword string, forceWithPassword bool) (*PayResult, error) {
	payURL := c.PaymentURL(orderID)

	// Hop 1: GET /web/pay/paymentPlatform/showpay.html?orderid=<id>&payid=6
	showPayURL := fmt.Sprintf("%s/pay/paymentPlatform/showpay.html?orderid=%s&payid=6",
		c.baseURL, url.QueryEscape(orderID))
	showPayReferer := fmt.Sprintf("%s/pay/show.html?id=%s&type=sport",
		c.baseURL, url.QueryEscape(orderID))

	showPayBody, err := c.fetchShowPayHTML(ctx, showPayURL, showPayReferer)
	if errors.Is(err, ErrAuthExpired) && c.authSvc != nil {
		if rerr := c.authSvc.SilentRelogin(ctx); rerr == nil {
			showPayBody, err = c.fetchShowPayHTML(ctx, showPayURL, showPayReferer)
		}
	}
	if err != nil {
		return nil, err
	}

	actionURL, signedFields, err := parseShowPayForm(showPayBody, c.rootURL)
	if err != nil {
		// Check if order is already paid or is a 0-yuan free venue order settled by /web/pay/show.html.
		if paid, amt := c.checkOrderPaidOnce(ctx, orderID); paid {
			return &PayResult{
				Success:    true,
				OrderID:    orderID,
				PaidAmount: amt,
				Message:    "订单已支付成功",
				PaymentURL: payURL,
			}, nil
		}
		_, _ = c.mgr.Client().R().
			SetContext(ctx).
			SetHeader("Referer", c.baseURL+"/order/showOrderlist.html").
			Get(showPayReferer)
		if paid, amt := c.checkOrderPaidOnce(ctx, orderID); paid {
			return &PayResult{
				Success:    true,
				OrderID:    orderID,
				PaidAmount: amt,
				Message:    "订单已确认成功",
				PaymentURL: payURL,
			}, nil
		}
		return &PayResult{
			Success:    false,
			OrderID:    orderID,
			ErrorKind:  "showpay_parse_failed",
			Message:    err.Error(),
			PaymentURL: payURL,
		}, nil
	}

	// Hop 2: POST CreateOrder on XJTU payment gateway (202.117.1.244:9001)
	parsedAction, err := url.Parse(actionURL)
	if err != nil {
		return nil, fmt.Errorf("无效的支付平台地址: %w", err)
	}
	createResp, err := c.mgr.Client().R().
		SetContext(ctx).
		SetHeader("Referer", c.rootURL+"/").
		SetFormData(signedFields).
		Post(actionURL)
	if err != nil {
		return nil, fmt.Errorf("连接学校支付平台失败: %w", err)
	}
	if createResp.StatusCode() < 200 || createResp.StatusCode() >= 300 {
		return &PayResult{
			Success:    false,
			OrderID:    orderID,
			ErrorKind:  "gateway_http_error",
			Message:    fmt.Sprintf("学校支付平台返回 HTTP %d", createResp.StatusCode()),
			PaymentURL: payURL,
		}, nil
	}

	cashierURL := parsedAction
	if finalU := responseFinalURL(createResp); finalU != "" {
		if u, uerr := url.Parse(finalU); uerr == nil {
			cashierURL = u
		}
	}
	spec, err := parseCashierHTML(decodeBody(createResp.Body()), cashierURL)
	if err != nil {
		return &PayResult{
			Success:    false,
			OrderID:    orderID,
			ErrorKind:  "cashier_parse_failed",
			Message:    err.Error(),
			PaymentURL: payURL,
		}, nil
	}

	// Dynamic non-password limit rule from live cashier HTML:
	// - Never hardcode 30 yuan; always honor live scanPass + spNonPwdLimit.
	// - Fail-safe to requiring password if spnonpwdlimit is absent or <= 0.
	requiresPwd := forceWithPassword ||
		spec.scanPass != "0" ||
		!spec.hasSpNonPwdLimit ||
		spec.spNonPwdLimit <= 0 ||
		spec.transAmt >= spec.spNonPwdLimit
	if requiresPwd && spec.isKeyou == "1" {
		return &PayResult{
			Success:         false,
			OrderID:         orderID,
			PlatformOrderID: spec.platformOrderID,
			PaidAmount:      spec.transAmt,
			ErrorKind:       "unsupported_keyboard",
			Message:         "支付网关要求加密软键盘输入，请在浏览器打开支付页完成付款",
			PaymentURL:      payURL,
		}, nil
	}
	if requiresPwd && !isSixDigits(payPassword) {
		return &PayResult{
			Success:         false,
			OrderID:         orderID,
			PlatformOrderID: spec.platformOrderID,
			PaidAmount:      spec.transAmt,
			PasswordNeeded:  true,
			ErrorKind:       "password_needed",
			Message:         fmt.Sprintf("订单金额 ¥%.2f 需输入 6 位一卡通支付密码", spec.transAmt),
			PaymentURL:      payURL,
		}, nil
	}

	passwdToSend := ""
	if requiresPwd {
		passwdToSend = payPassword
	}

	// Hop 3: POST /Pay/CommonMobilePay
	commonPayURL := cashierURL.ResolveReference(&url.URL{Path: "/Pay/CommonMobilePay"}).String()
	cashierOrigin := fmt.Sprintf("%s://%s", cashierURL.Scheme, cashierURL.Host)
	payResp, err := c.mgr.Client().R().
		SetContext(ctx).
		SetHeader("Referer", cashierURL.String()).
		SetHeader("Origin", cashierOrigin).
		SetFormData(map[string]string{
			"orderid":  spec.platformOrderID,
			"payid":    spec.payID,
			"param1":   spec.tag,
			"passwd":   passwdToSend,
			"paytype":  spec.interName,
			"isnotice": spec.isNotice,
		}).
		Post(commonPayURL)
	if err != nil {
		return nil, fmt.Errorf("提交支付扣款请求失败: %w", err)
	}

	payHTML := decodeBody(payResp.Body())
	plainPay := strings.TrimSpace(html.UnescapeString(reTags.ReplaceAllString(payHTML, " ")))
	plainPay = strings.Join(strings.Fields(plainPay), " ")

	// Check if daily cumulative non-password quota was exhausted when we tried passwd="".
	if !requiresPwd && containsAny(plainPay, "密码不能为空", "请输入支付密码", "请输入6位密码") {
		if isSixDigits(payPassword) {
			return c.executePayFlow(ctx, orderID, payPassword, true)
		}
		return &PayResult{
			Success:         false,
			OrderID:         orderID,
			PlatformOrderID: spec.platformOrderID,
			PaidAmount:      spec.transAmt,
			PasswordNeeded:  true,
			ErrorKind:       "password_needed",
			Message:         "今日免密额度已满，请输入 6 位一卡通支付密码",
			PaymentURL:      payURL,
		}, nil
	}

	// Wrong password: NEVER retry automatically so we never lock the user's campus card!
	if containsAny(plainPay, "支付密码错误", "支付密码验证出错", "密码错误") {
		return &PayResult{
			Success:         false,
			OrderID:         orderID,
			PlatformOrderID: spec.platformOrderID,
			PaidAmount:      spec.transAmt,
			PasswordNeeded:  true,
			ErrorKind:       "wrong_password",
			Message:         "一卡通支付密码错误，请核对后重试",
			PaymentURL:      payURL,
		}, nil
	}

	for _, kw := range []string{"余额不足", "已经挂失", "已经冻结", "已过有效期", "卡片状态不正常", "一卡通入账失败", "已经被退款"} {
		if strings.Contains(plainPay, kw) {
			return &PayResult{
				Success:         false,
				OrderID:         orderID,
				PlatformOrderID: spec.platformOrderID,
				PaidAmount:      spec.transAmt,
				ErrorKind:       "payment_rejected",
				Message:         "支付未通过：" + kw,
				PaymentURL:      payURL,
			}, nil
		}
	}

	explicitSuccess := containsAny(plainPay, "支付成功", "交易成功", "订单已经支付成功")

	// Safety net: if we sent passwd="" (!requiresPwd) and the gateway did NOT report
	// explicit success, check order status once immediately; if still unpaid, retry
	// once WITH the 6-digit password (if available) or prompt PasswordNeeded so a
	// transaction that actually required a PIN on the server never gets stuck failing!
	if !requiresPwd && !explicitSuccess {
		if paid, amt := c.checkOrderPaidOnce(ctx, orderID); paid {
			if amt <= 0 {
				amt = spec.transAmt
			}
			return &PayResult{
				Success:         true,
				OrderID:         orderID,
				PlatformOrderID: spec.platformOrderID,
				PaidAmount:      amt,
				Message:         "一卡通自动支付成功",
				PaymentURL:      payURL,
			}, nil
		}
		if isSixDigits(payPassword) {
			return c.executePayFlow(ctx, orderID, payPassword, true)
		}
		return &PayResult{
			Success:         false,
			OrderID:         orderID,
			PlatformOrderID: spec.platformOrderID,
			PaidAmount:      spec.transAmt,
			PasswordNeeded:  true,
			ErrorKind:       "password_needed",
			Message:         "免密支付未通过，请输入 6 位一卡通支付密码",
			PaymentURL:      payURL,
		}, nil
	}

	// Poll FetchOrders to verify venue order transitioned to status == 1 ("预订成功").
	delays := []time.Duration{80 * time.Millisecond, 250 * time.Millisecond, 500 * time.Millisecond, 800 * time.Millisecond, 1100 * time.Millisecond}
pollLoop:
	for _, d := range delays {
		if paid, amt := c.checkOrderPaidOnce(ctx, orderID); paid {
			if amt <= 0 {
				amt = spec.transAmt
			}
			return &PayResult{
				Success:         true,
				OrderID:         orderID,
				PlatformOrderID: spec.platformOrderID,
				PaidAmount:      amt,
				Message:         "一卡通自动支付成功",
				PaymentURL:      payURL,
			}, nil
		}
		select {
		case <-ctx.Done():
			break pollLoop
		case <-time.After(d):
		}
	}

	if explicitSuccess {
		return &PayResult{
			Success:         true,
			OrderID:         orderID,
			PlatformOrderID: spec.platformOrderID,
			PaidAmount:      spec.transAmt,
			Message:         "一卡通支付成功（订单状态同步中）",
			PaymentURL:      payURL,
		}, nil
	}

	msg := extractNotice(payHTML)
	if msg == "" {
		msg = "支付结果未确认，请在我的订单页刷新查看"
	}
	return &PayResult{
		Success:         false,
		OrderID:         orderID,
		PlatformOrderID: spec.platformOrderID,
		PaidAmount:      spec.transAmt,
		ErrorKind:       "payment_unconfirmed",
		Message:         msg,
		PaymentURL:      payURL,
	}, nil
}

func (c *Client) fetchShowPayHTML(ctx context.Context, showPayURL, referer string) (string, error) {
	resp, err := c.mgr.Client().R().
		SetContext(ctx).
		SetHeader("Referer", referer).
		SetHeader("X-Requested-With", "XMLHttpRequest").
		Get(showPayURL)
	if err != nil {
		return "", err
	}
	if session.IsAuthFailureResponse(responseFinalURL(resp), resp.Body()) {
		return "", ErrAuthExpired
	}
	if resp.StatusCode() < 200 || resp.StatusCode() >= 300 {
		return "", fmt.Errorf("加载支付准备页失败（HTTP %d）", resp.StatusCode())
	}
	return decodeBody(resp.Body()), nil
}

func (c *Client) checkOrderPaidOnce(ctx context.Context, orderID string) (bool, float64) {
	page, err := c.FetchOrders(ctx, 1, 20)
	if err != nil || page == nil {
		return false, 0
	}
	for _, o := range page.Orders {
		if o.OrderID == orderID && o.Status == 1 {
			return true, o.Price
		}
	}
	return false, 0
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}
