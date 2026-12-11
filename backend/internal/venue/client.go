package venue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/go-resty/resty/v2"
	"golang.org/x/text/encoding/simplifiedchinese"

	"xjtu-venue-genius/internal/auth"
	"xjtu-venue-genius/internal/config"
	"xjtu-venue-genius/internal/session"
)

const (
	venuePageSize   = 50
	yzmSignEndpoint = "http://202.117.17.144:8071"
)

var (
	reTitle = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	reTags  = regexp.MustCompile(`(?s)<[^>]*>`)
)

type Client struct {
	mgr                    *session.Manager
	authSvc                *auth.Service
	rootURL                string
	baseURL                string
	epochMu                sync.Mutex
	captchaEpochs          map[string]int64
	authConfirmMu          sync.Mutex
	lastAuthConfirmedAt    time.Time
	lastAuthConfirmedEpoch int64
	payMu                  sync.Mutex
	payLocks               map[string]*sync.Mutex
	queryBudget            queryBudget
	bookingLimitsMu        sync.RWMutex
	metadata               map[int]metadataEntry
	metadataNames          map[int]string
	metadataPath           string
	metadataNextRefresh    time.Time
	metadataAllowed        func() bool
	bookingLimitsEpoch     int64
	bookingLimitsRetryAt   time.Time
	bookingLimitsError     error
	bookingFlight          *catalogueFlight
}

func (c *Client) markAuthConfirmed() {
	epoch := int64(0)
	if c.mgr != nil {
		epoch = c.mgr.LoginEpoch()
	}
	c.authConfirmMu.Lock()
	c.lastAuthConfirmedAt = time.Now()
	c.lastAuthConfirmedEpoch = epoch
	c.authConfirmMu.Unlock()
}

func (c *Client) hasRecentAuthConfirmation(window time.Duration) bool {
	epoch := int64(0)
	if c.mgr != nil {
		epoch = c.mgr.LoginEpoch()
	}
	c.authConfirmMu.Lock()
	defer c.authConfirmMu.Unlock()
	if c.lastAuthConfirmedAt.IsZero() || c.lastAuthConfirmedEpoch != epoch {
		return false
	}
	return time.Since(c.lastAuthConfirmedAt) <= window
}

func NewClient(mgr *session.Manager, authSvc *auth.Service, rootURL string) *Client {
	if strings.TrimSpace(rootURL) == "" {
		rootURL = session.VenueBaseURL
	}
	rootURL = strings.TrimRight(rootURL, "/")
	return &Client{
		mgr:           mgr,
		authSvc:       authSvc,
		rootURL:       rootURL,
		baseURL:       rootURL + "/web",
		captchaEpochs: make(map[string]int64),
		payLocks:      make(map[string]*sync.Mutex),
	}
}

func (c *Client) orderPayMutex(orderID string) *sync.Mutex {
	c.payMu.Lock()
	defer c.payMu.Unlock()
	if len(c.payLocks) > 256 {
		c.payLocks = make(map[string]*sync.Mutex)
	}
	lk, ok := c.payLocks[orderID]
	if !ok {
		lk = &sync.Mutex{}
		c.payLocks[orderID] = lk
	}
	return lk
}

func (c *Client) PaymentURL(orderID string) string {
	return fmt.Sprintf("%s/pay/show.html?id=%s", c.baseURL, url.QueryEscape(orderID))
}

func (c *Client) OAuthLoginURL() string {
	if c.authSvc != nil {
		return c.authSvc.OAuthLoginURL()
	}
	return session.VenueOAuthURL
}

func decodeBody(raw []byte) string {
	if utf8.Valid(raw) {
		return fixLatin1GBK(string(raw))
	}
	if decoded, err := simplifiedchinese.GBK.NewDecoder().Bytes(raw); err == nil && utf8.Valid(decoded) {
		return string(decoded)
	}
	return string(raw)
}

func fixLatin1GBK(s string) string {
	if s == "" {
		return s
	}
	hasHighLatin := false
	for _, r := range s {
		if r > 0xFF {
			return s
		}
		if r >= 0x80 && r <= 0xFF {
			hasHighLatin = true
		}
	}
	if !hasHighLatin {
		return s
	}
	raw := make([]byte, 0, len(s))
	for _, r := range s {
		raw = append(raw, byte(r))
	}
	if decoded, err := simplifiedchinese.GBK.NewDecoder().Bytes(raw); err == nil && utf8.Valid(decoded) && !strings.ContainsRune(string(decoded), '�') {
		return string(decoded)
	}
	return s
}

func extractNotice(htmlText string) string {
	if m := reTitle.FindStringSubmatch(htmlText); len(m) > 1 {
		t := strings.TrimSpace(html.UnescapeString(m[1]))
		if t != "" {
			return t
		}
	}
	plain := strings.TrimSpace(html.UnescapeString(reTags.ReplaceAllString(htmlText, " ")))
	plain = strings.Join(strings.Fields(plain), " ")
	runes := []rune(plain)
	if len(runes) > 80 {
		return string(runes[:80])
	}
	if plain == "" {
		return "服务暂时不可用"
	}
	return plain
}

func responseFinalURL(resp *resty.Response) string {
	if resp != nil && resp.RawResponse != nil && resp.RawResponse.Request != nil && resp.RawResponse.Request.URL != nil {
		return resp.RawResponse.Request.URL.String()
	}
	return ""
}

func (c *Client) doAjaxGet(ctx context.Context, targetURL, referer string) (string, error) {
	var resp *resty.Response
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		release, budgetErr := c.queryBudget.acquire(ctx)
		if budgetErr != nil {
			return "", budgetErr
		}
		reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		resp, err = c.mgr.Client().R().
			SetContext(reqCtx).
			SetHeader("Referer", referer).
			SetHeader("X-Requested-With", "XMLHttpRequest").
			Get(targetURL)
		cancel()
		limited := c.observeRateLimitResponse(resp)
		release()
		if limited != nil {
			return "", limited
		}
		if err == nil || ctx.Err() != nil {
			break
		}
	}
	if err != nil {
		return "", err
	}
	raw := resp.Body()
	finalURL := responseFinalURL(resp)
	if resp.StatusCode() == http.StatusUnauthorized || resp.StatusCode() == http.StatusForbidden {
		log.Printf("[venue][http] auth rejected status=%d target=%s final=%s", resp.StatusCode(), redactURLForLog(targetURL), redactURLForLog(finalURL))
		return "", ErrAuthExpired
	}
	if session.IsAuthFailureResponse(finalURL, raw) {
		log.Printf("[venue][http] auth redirect/marker target=%s final=%s", redactURLForLog(targetURL), redactURLForLog(finalURL))
		return "", ErrAuthExpired
	}
	if resp.StatusCode() < 200 || resp.StatusCode() >= 300 {
		log.Printf("[venue][http] unexpected status=%d target=%s", resp.StatusCode(), redactURLForLog(targetURL))
		return "", fmt.Errorf("请求失败（HTTP %d）", resp.StatusCode())
	}
	text := decodeBody(raw)
	ct := strings.ToLower(resp.Header().Get("Content-Type"))
	trimmed := strings.TrimSpace(text)
	looksJSON := strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")
	if strings.HasPrefix(trimmed, "<") || (strings.Contains(ct, "html") && !looksJSON) {
		notice := extractNotice(text)
		log.Printf("[venue][notice] target=%s notice=%q", redactURLForLog(targetURL), notice)
		return "", &NoticeError{Message: notice}
	}
	return text, nil
}

func (c *Client) FetchVenues(ctx context.Context) ([]Venue, error) {
	// One catalogue request is shared by all rules and metadata readers. Waiting
	// callers remain cancellable and cannot form a 100 ms retry storm.
	c.bookingLimitsMu.Lock()
	c.resetBookingLimitsLocked()
	if flight := c.bookingFlight; flight != nil {
		c.bookingLimitsMu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-flight.done:
			if flight.epoch != c.mgr.LoginEpoch() {
				return c.FetchVenues(ctx)
			}
			return append([]Venue(nil), flight.venues...), flight.err
		}
	}
	flight := &catalogueFlight{done: make(chan struct{}), epoch: c.bookingLimitsEpoch}
	c.bookingFlight = flight
	epoch := c.bookingLimitsEpoch
	c.bookingLimitsMu.Unlock()

	venues, err := c.fetchVenues(ctx)
	c.bookingLimitsMu.Lock()
	defer c.bookingLimitsMu.Unlock()
	c.resetBookingLimitsLocked()
	if epoch != c.bookingLimitsEpoch {
		// A login changed while this response was in flight: never attach its
		// limits to the replacement session.
		flight.err = ErrAuthExpired
		c.bookingFlight = nil
		close(flight.done)
		return nil, ErrAuthExpired
	}
	previousRefresh := c.metadataNextRefresh
	if err == nil {
		c.mergeMetadataLocked(venues, time.Now())
		for i := range venues {
			info := c.bookingLimitLocked(venues[i].ID, venues[i].Name)
			venues[i].AdvanceNum, venues[i].AdvanceNumSource = info.Limit, info.Source
			venues[i].UpdatedAt, venues[i].HistoricalVenueName = info.UpdatedAt, info.HistoricalVenueName
		}
	} else {
		c.metadataNextRefresh = time.Now().Add(metadataRetryAfter)
		for id, entry := range c.metadata {
			entry.live = false
			c.metadata[id] = entry
		}
	}
	c.bookingLimitsError = err
	c.bookingLimitsRetryAt = time.Now().Add(bookingLimitRetryInterval)
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		c.bookingLimitsRetryAt = time.Time{}
		c.metadataNextRefresh = previousRefresh
		// A caller's timeout is not a failure of the replacement caller/session.
		c.bookingLimitsError = nil
	}
	var limited *RateLimitError
	if errors.As(err, &limited) {
		c.bookingLimitsRetryAt = time.Now().Add(max(minimumRateCooldown, limited.RetryAfter))
		c.metadataNextRefresh = time.Now().Add(max(metadataRetryAfter, limited.RetryAfter))
	}
	flight.venues, flight.err = append([]Venue(nil), venues...), err
	c.bookingFlight = nil
	close(flight.done)
	return venues, err
}

func (c *Client) fetchVenues(ctx context.Context) ([]Venue, error) {
	venues := make([]Venue, 0, 16)
	for page := 1; page <= 20; page++ {
		u := fmt.Sprintf("%s/product/productData.html?page=%d&rows=%d&merccode=100001&remark=defaultProList",
			c.baseURL, page, venuePageSize)
		body, err := c.doAjaxGet(ctx, u, c.baseURL+"/index.html")
		if err != nil {
			return nil, err
		}
		var items []map[string]any
		if err := json.Unmarshal([]byte(body), &items); err != nil {
			return nil, fmt.Errorf("解析场馆列表失败: %w", err)
		}
		if len(items) == 0 {
			break
		}
		for _, item := range items {
			id := readInt(item, "id")
			if id <= 0 {
				continue
			}
			advDay := readInt(item, "advanceday")
			if advDay <= 0 {
				advDay = 7
			}
			advNum := positiveBookingLimit(item["advancenum"])
			venues = append(venues, Venue{
				ID:         id,
				Name:       fixLatin1GBK(readString(item, "name")),
				Address:    fixLatin1GBK(readString(item, "address")),
				IconType:   readString(item, "icon"),
				AdvanceDay: advDay,
				AdvanceNum: advNum,
			})
		}
		if len(items) < venuePageSize {
			break
		}
		if page == 20 {
			return nil, fmt.Errorf("场馆目录超过分页保护上限，本次参数未更新")
		}
	}
	return venues, nil
}

func (c *Client) FetchSlots(ctx context.Context, serviceID int, date string, includeLocked bool) ([]AreaSlot, error) {
	okSlots, err := c.fetchSlotAction(ctx, "findOkArea", serviceID, date)
	if err != nil {
		return nil, err
	}
	all := okSlots
	if includeLocked {
		lockCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		locked, lerr := c.fetchSlotAction(lockCtx, "findLockArea", serviceID, date)
		cancel()
		if lerr == nil {
			all = append(all, locked...)
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].TimeSlot != all[j].TimeSlot {
			return all[i].TimeSlot < all[j].TimeSlot
		}
		return all[i].AreaName < all[j].AreaName
	})
	return all, nil
}

func (c *Client) fetchSlotAction(ctx context.Context, action string, serviceID int, date string) ([]AreaSlot, error) {
	u := fmt.Sprintf("%s/product/%s.html?s_date=%s&serviceid=%d", c.baseURL, action, url.QueryEscape(date), serviceID)
	referer := fmt.Sprintf("%s/product/show.html?id=%d", c.baseURL, serviceID)
	body, err := c.doAjaxGet(ctx, u, referer)
	if errors.Is(err, ErrAuthExpired) && c.authSvc != nil {
		if rerr := c.authSvc.SilentRelogin(ctx); rerr == nil {
			body, err = c.doAjaxGet(ctx, u, referer)
		}
	}
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(body) == "" {
		return []AreaSlot{}, nil
	}
	var root map[string]any
	if err := json.Unmarshal([]byte(body), &root); err != nil {
		return nil, fmt.Errorf("解析场馆时段失败: %w", err)
	}
	rawArr, ok := root["object"].([]any)
	if !ok {
		return []AreaSlot{}, nil
	}
	slots := make([]AreaSlot, 0, len(rawArr))
	for _, elem := range rawArr {
		item, ok := elem.(map[string]any)
		if !ok {
			continue
		}
		stock, _ := item["stock"].(map[string]any)
		allCount := readInt(stock, "all_count")
		usingNum := readInt(stock, "using_num")
		status := readInt(item, "status")
		surplus := 0
		if status == 1 {
			surplus = allCount - usingNum
			if surplus < 1 {
				surplus = 1
			}
		}
		areaName := strings.TrimSpace(fixLatin1GBK(readString(item, "sname")))
		if areaName == "" {
			areaName = "预订"
		}
		slots = append(slots, AreaSlot{
			AreaDetailID: int64(readInt(item, "id")),
			AreaName:     areaName,
			StockID:      int64(readInt(item, "stockid")),
			TimeSlot:     readString(stock, "time_no"),
			Price:        readFloat(stock, "price"),
			Date:         date,
			AllCount:     allCount,
			UsingNum:     usingNum,
			Surplus:      surplus,
			ServiceID:    strconv.Itoa(serviceID),
		})
	}
	return slots, nil
}

func (c *Client) GenerateCaptcha(ctx context.Context, serviceID int) (*CaptchaData, error) {
	// Skip redundant session pre-probe when an authenticated business request
	// (such as T-10s sprint readiness check or FetchOrders) just succeeded.
	if !c.hasRecentAuthConfirmation(30 * time.Second) {
		probeURL := fmt.Sprintf("%s/yyuser/searchorder.html?page=1&rows=1", c.baseURL)
		var probeResp *resty.Response
		var err error
		for attempt := 0; attempt < 2; attempt++ {
			release, budgetErr := c.queryBudget.acquire(ctx)
			if budgetErr != nil {
				return nil, budgetErr
			}
			probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			probeResp, err = c.mgr.Client().R().
				SetContext(probeCtx).
				SetHeader("Referer", c.baseURL+"/yyuser/searchorder.html").
				SetHeader("X-Requested-With", "XMLHttpRequest").
				Get(probeURL)
			cancel()
			limited := c.observeRateLimitResponse(probeResp)
			release()
			if limited != nil {
				return nil, limited
			}
			if err == nil || ctx.Err() != nil {
				break
			}
		}
		if err != nil {
			return nil, err
		}
		if probeResp.StatusCode() == http.StatusUnauthorized ||
			probeResp.StatusCode() == http.StatusForbidden ||
			session.IsAuthFailureResponse(responseFinalURL(probeResp), probeResp.Body()) {
			if c.authSvc != nil {
				if rerr := c.authSvc.SilentRelogin(ctx); rerr != nil {
					if errors.Is(rerr, auth.ErrRateLimited) || errors.Is(rerr, auth.ErrCASThrottled) {
						return nil, rerr
					}
					return nil, fmt.Errorf("%w: %v", ErrAuthExpired, rerr)
				}
				c.markAuthConfirmed()
			} else {
				return nil, ErrAuthExpired
			}
		} else if probeResp.StatusCode() >= 200 && probeResp.StatusCode() < 300 {
			trimmed := strings.TrimSpace(decodeBody(probeResp.Body()))
			if strings.HasPrefix(trimmed, "[") || strings.HasPrefix(trimmed, "{") {
				c.markAuthConfirmed()
			}
		}
	}

	body, err := c.doAjaxGet(ctx, c.rootURL+"/gen", fmt.Sprintf("%s/product/show.html?id=%d", c.baseURL, serviceID))
	if err != nil {
		return nil, err
	}
	var parsed struct {
		ID      string `json:"id"`
		Captcha struct {
			BackgroundImage       string `json:"backgroundImage"`
			SliderImage           string `json:"sliderImage"`
			BackgroundImageWidth  int    `json:"backgroundImageWidth"`
			BackgroundImageHeight int    `json:"backgroundImageHeight"`
			SliderImageWidth      int    `json:"sliderImageWidth"`
			SliderImageHeight     int    `json:"sliderImageHeight"`
		} `json:"captcha"`
	}
	if err := json.Unmarshal([]byte(body), &parsed); err != nil {
		return nil, fmt.Errorf("解析验证码数据失败: %w", err)
	}
	if parsed.ID == "" {
		return nil, fmt.Errorf("验证码响应缺少 id")
	}
	c.epochMu.Lock()
	if len(c.captchaEpochs) > 128 {
		c.captchaEpochs = make(map[string]int64)
	}
	c.captchaEpochs[parsed.ID] = c.mgr.LoginEpoch()
	c.epochMu.Unlock()
	return &CaptchaData{
		ID:              parsed.ID,
		BackgroundImage: parsed.Captcha.BackgroundImage,
		SliderImage:     parsed.Captcha.SliderImage,
		BgWidth:         parsed.Captcha.BackgroundImageWidth,
		BgHeight:        parsed.Captcha.BackgroundImageHeight,
		SliderWidth:     parsed.Captcha.SliderImageWidth,
		SliderHeight:    parsed.Captcha.SliderImageHeight,
	}, nil
}

func BuildBookingParam(serviceID int, slots []AreaSlot) (string, error) {
	if len(slots) == 0 {
		return "", fmt.Errorf("请先选择时段")
	}
	if len(slots) > 1 {
		ordered := append([]AreaSlot(nil), slots...)
		sort.Slice(ordered, func(i, j int) bool {
			a, _, _ := config.ParseSlotRange(ordered[i].TimeSlot)
			b, _, _ := config.ParseSlotRange(ordered[j].TimeSlot)
			return a < b
		})
		lastEnd := -1
		for _, slot := range ordered {
			if slot.AreaName != ordered[0].AreaName || slot.Date != ordered[0].Date {
				return "", fmt.Errorf("单笔订单只支持同一日期、同一场地，请按规则分单预约")
			}
			start, end, ok := config.ParseSlotRange(slot.TimeSlot)
			if !ok || (lastEnd >= 0 && (start < lastEnd || start-lastEnd > 1)) {
				return "", fmt.Errorf("单笔订单只支持连续时段，请按规则分单预约")
			}
			lastEnd = end
		}
	}
	stockDetail := make(map[string]string, len(slots))
	for _, slot := range slots {
		key := strconv.FormatInt(slot.StockID, 10)
		area := strconv.FormatInt(slot.AreaDetailID, 10)
		if existing, ok := stockDetail[key]; ok {
			stockDetail[key] = existing + "," + area
		} else {
			stockDetail[key] = area
		}
	}
	payload := struct {
		StockDetail map[string]string `json:"stockdetail"`
		VenueReason string            `json:"venueReason"`
		FileURL     string            `json:"fileUrl"`
		Address     string            `json:"address"`
	}{
		StockDetail: stockDetail,
		VenueReason: "",
		FileURL:     "",
		Address:     strconv.Itoa(serviceID),
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func ClassifyBookingError(result, message string) BookingErrorKind {
	msg := strings.TrimSpace(message)
	if strings.Contains(msg, "验证码") {
		return ErrKindCaptcha
	}
	for _, kw := range []string{"未支付", "待支付", "上限", "超过", "次数", "黑名单", "冲突", "重复", "限制"} {
		if strings.Contains(msg, kw) {
			return ErrKindAccountBlock
		}
	}
	for _, kw := range []string{"已被预订", "已被占用", "已满", "库存不足", "已锁定", "不可预订", "已过期", "已售罄", "已被订", "数据有误", "重新预订"} {
		if strings.Contains(msg, kw) {
			return ErrKindSlotTaken
		}
	}
	return ErrKindUnknown
}

func (c *Client) SubmitBooking(ctx context.Context, serviceID int, slots []AreaSlot, captchaID string, slider SliderResult) (*BookingResult, error) {
	paramJSON, err := BuildBookingParam(serviceID, slots)
	if err != nil {
		return nil, err
	}
	sliderJSON, err := slider.ToJSON()
	if err != nil {
		return nil, err
	}
	yzm := fmt.Sprintf("%ssynjones%ssynjones%s", sliderJSON, captchaID, yzmSignEndpoint)
	referer := fmt.Sprintf("%s/product/show.html?id=%d", c.baseURL, serviceID)
	epoch := c.mgr.LoginEpoch()

	c.epochMu.Lock()
	createdEpoch, hasEpoch := c.captchaEpochs[captchaID]
	c.epochMu.Unlock()
	if hasEpoch && createdEpoch != epoch {
		return &BookingResult{
			Success:   false,
			Message:   "登录态已更新，当前验证码已失效，请点击「换一张」重新验证",
			ErrorKind: ErrKindCaptcha,
		}, nil
	}

	lastMessage := "预订失败"
	lastKind := ErrKindUnknown

	for attempt := 0; attempt < 3; attempt++ {
		resp, err := c.mgr.Client().R().
			SetContext(ctx).
			SetHeader("Referer", referer).
			SetHeader("Origin", c.rootURL).
			SetHeader("X-Requested-With", "XMLHttpRequest").
			SetFormData(map[string]string{
				"param": paramJSON,
				"yzm":   yzm,
				"json":  "true",
			}).
			Post(c.baseURL + "/order/tobook.html")
		if err != nil {
			log.Printf("[venue][book] service=%d request error: %v", serviceID, err)
			return nil, err
		}
		if limited := c.observeRateLimitResponse(resp); limited != nil {
			return nil, limited
		}
		if session.IsAuthFailureResponse(responseFinalURL(resp), resp.Body()) {
			log.Printf("[venue][book] service=%d auth expired at %s", serviceID, redactURLForLog(responseFinalURL(resp)))
			return nil, ErrAuthExpired
		}
		if resp.StatusCode() == http.StatusNotFound {
			lastMessage = "预订请求返回 HTTP 404"
			log.Printf("[venue][book] service=%d attempt=%d HTTP 404", serviceID, attempt+1)
			if c.mgr.LoginEpoch() != epoch {
				return &BookingResult{Success: false, Message: "登录态刚已更新，请重新滑动验证码", ErrorKind: ErrKindCaptcha}, nil
			}
			continue
		}
		if resp.StatusCode() < 200 || resp.StatusCode() >= 300 {
			log.Printf("[venue][book] service=%d HTTP %d", serviceID, resp.StatusCode())
			return &BookingResult{
				Success:   false,
				Message:   fmt.Sprintf("预订请求返回 HTTP %d", resp.StatusCode()),
				ErrorKind: ErrKindUnknown,
			}, nil
		}

		text := decodeBody(resp.Body())
		var obj map[string]any
		if err := json.Unmarshal([]byte(text), &obj); err != nil {
			notice := extractNotice(text)
			log.Printf("[venue][book] service=%d non-JSON response: %q", serviceID, notice)
			return &BookingResult{Success: false, Message: notice, ErrorKind: ErrKindUnknown}, nil
		}

		result := readString(obj, "result")
		message := fixLatin1GBK(readString(obj, "message"))
		orderObj, _ := obj["object"].(map[string]any)
		orderID := readString(orderObj, "orderid")
		orderStatus := ""
		if nestedOrder, ok := orderObj["order"].(map[string]any); ok {
			orderStatus = readString(nestedOrder, "status")
		}

		if orderID != "" || result == "2" {
			msg := message
			if msg == "" {
				msg = "预订成功"
			}
			price := readFloat(orderObj, "price")
			log.Printf("[venue][book] service=%d SUCCESS result=%q orderId=%s price=%.2f orderStatus=%q msg=%q",
				serviceID, result, orderID, price, orderStatus, msg)
			return &BookingResult{
				Success:    true,
				OrderID:    orderID,
				Price:      price,
				Message:    msg,
				ErrorKind:  ErrKindNone,
				PaymentURL: c.PaymentURL(orderID),
			}, nil
		}

		if c.mgr.LoginEpoch() != epoch {
			return &BookingResult{Success: false, Message: "登录刚过期，请重新滑动验证码", ErrorKind: ErrKindCaptcha}, nil
		}

		lastMessage = message
		if lastMessage == "" {
			lastMessage = fmt.Sprintf("预订失败（%s）", result)
		}
		lastKind = ClassifyBookingError(result, lastMessage)
		log.Printf("[venue][book] service=%d attempt=%d rejected result=%q kind=%s msg=%q",
			serviceID, attempt+1, result, lastKind, lastMessage)

		if result == "100" && lastKind == ErrKindCaptcha {
			continue
		}
		return &BookingResult{
			Success:   false,
			Message:   lastMessage,
			ErrorKind: lastKind,
		}, nil
	}

	return &BookingResult{
		Success:   false,
		Message:   lastMessage,
		ErrorKind: lastKind,
	}, nil
}

func (c *Client) FetchOrders(ctx context.Context, page, pageSize int) (*OrderPage, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	u := fmt.Sprintf("%s/yyuser/searchorder.html?page=%d&rows=%d&status=&iscomment=&stockSDate=&stockEDate=&_=%d",
		c.baseURL, page, pageSize, time.Now().UnixMilli())
	body, err := c.doAjaxGet(ctx, u, c.baseURL+"/yyuser/searchorder.html")
	if errors.Is(err, ErrAuthExpired) && c.authSvc != nil {
		if rerr := c.authSvc.SilentRelogin(ctx); rerr == nil {
			body, err = c.doAjaxGet(ctx, u, c.baseURL+"/yyuser/searchorder.html")
		}
	}
	if err != nil {
		var notice *NoticeError
		if errors.As(err, &notice) {
			return nil, fmt.Errorf("订单接口返回了网页（%s）", notice.Message)
		}
		return nil, err
	}
	if strings.TrimSpace(body) == "" {
		return &OrderPage{Orders: []OrderInfo{}, Page: page, PageSize: pageSize, OAuthLoginURL: c.OAuthLoginURL()}, nil
	}

	var root any
	if err := json.Unmarshal([]byte(body), &root); err != nil {
		return nil, fmt.Errorf("订单接口返回格式异常: %w", err)
	}

	arr := findOrderArray(root, 0)
	if arr == nil {
		if m, ok := root.(map[string]any); ok {
			allNil := true
			for _, v := range m {
				if v != nil {
					allNil = false
					break
				}
			}
			if allNil {
				zero := 0
				return &OrderPage{Orders: []OrderInfo{}, Page: page, PageSize: pageSize, Total: &zero, OAuthLoginURL: c.OAuthLoginURL()}, nil
			}
		}
		return nil, fmt.Errorf("订单接口返回格式异常")
	}

	now := time.Now()
	orders := make([]OrderInfo, 0, len(arr))
	for _, elem := range arr {
		m, ok := elem.(map[string]any)
		if !ok {
			continue
		}
		o := parseOrder(m)
		if o.OrderID == "" {
			continue
		}
		o.ComputeDerived(now, c.PaymentURL(o.OrderID))
		orders = append(orders, o)
	}

	total := findTotal(root)
	hasMore := len(orders) >= pageSize
	if total != nil {
		hasMore = page*pageSize < *total
	}
	c.markAuthConfirmed()
	return &OrderPage{
		Orders:        orders,
		Page:          page,
		PageSize:      pageSize,
		Total:         total,
		HasMore:       hasMore,
		OAuthLoginURL: c.OAuthLoginURL(),
	}, nil
}

func (c *Client) CancelOrder(ctx context.Context, orderID string) (*OrderActionResult, error) {
	if strings.TrimSpace(orderID) == "" {
		return &OrderActionResult{Success: false, Message: "订单号不能为空"}, nil
	}
	doCancel := func() (*resty.Response, error) {
		return c.mgr.Client().R().
			SetContext(ctx).
			SetHeader("Referer", c.baseURL+"/yyuser/searchorder.html").
			SetHeader("X-Requested-With", "XMLHttpRequest").
			SetFormData(map[string]string{
				"orderid": orderID,
				"json":    "true",
			}).
			Post(c.baseURL + "/order/delorder.html")
	}
	resp, err := doCancel()
	if err != nil {
		return nil, err
	}
	if limited := c.observeRateLimitResponse(resp); limited != nil {
		return nil, limited
	}
	if session.IsAuthFailureResponse(responseFinalURL(resp), resp.Body()) {
		if c.authSvc != nil {
			if rerr := c.authSvc.SilentRelogin(ctx); rerr == nil {
				resp, err = doCancel()
				if err != nil {
					return nil, err
				}
			}
		}
		if session.IsAuthFailureResponse(responseFinalURL(resp), resp.Body()) {
			return nil, ErrAuthExpired
		}
	}
	if resp.StatusCode() < 200 || resp.StatusCode() >= 300 {
		return &OrderActionResult{Success: false, Message: fmt.Sprintf("取消订单失败（HTTP %d）", resp.StatusCode())}, nil
	}
	text := decodeBody(resp.Body())
	var obj map[string]any
	_ = json.Unmarshal([]byte(text), &obj)

	res := strings.ToLower(firstString(obj, "result", "code", "success"))
	msg := fixLatin1GBK(firstString(obj, "message", "msg", "notice"))
	ok := res == "1" || res == "true" || res == "success" || res == "ok" || (res == "100" && strings.Contains(msg, "成功"))
	if msg == "" {
		if ok {
			msg = "取消成功"
		} else {
			msg = "取消失败"
		}
	}
	return &OrderActionResult{Success: ok, Message: msg}, nil
}

func (c *Client) ProbeClockOffset(ctx context.Context) (time.Duration, error) {
	estimate, err := c.ProbeClockEstimate(ctx)
	if err != nil {
		return 0, err
	}
	return time.Duration(estimate.OffsetMs) * time.Millisecond, nil
}

func parseOrder(item map[string]any) OrderInfo {
	details := make([]OrderDetail, 0)
	var detailElems []any
	for _, key := range []string{"orderdetail", "orderDetail", "details", "items"} {
		if v, ok := item[key]; ok && v != nil {
			switch vv := v.(type) {
			case []any:
				detailElems = vv
			case map[string]any:
				detailElems = []any{vv}
			}
			break
		}
	}
	for _, elem := range detailElems {
		d, ok := elem.(map[string]any)
		if !ok {
			continue
		}
		stock, _ := d["stock"].(map[string]any)
		sd, _ := firstMap(d, "stockdetail", "stockDetail")
		svc, _ := firstMap(d, "service", "venue", "product")
		details = append(details, OrderDetail{
			Date:        firstString(stock, "s_date", "sDate", "date", "stockSDate"),
			TimeSlot:    firstString(stock, "time_no", "timeNo", "time", "timeSlot"),
			AreaName:    fixLatin1GBK(firstString(sd, "sname", "name", "areaName", "area")),
			Price:       firstFloat(d, "price", "amount", "money"),
			ServiceID:   firstString(d, "serviceid", "serviceId", "id"),
			ServiceName: fixLatin1GBK(firstString(svc, "name", "serviceName", "servicename")),
		})
	}
	return OrderInfo{
		OrderID:   firstString(item, "orderid", "orderId", "id"),
		Status:    firstInt(item, "status", "orderStatus", "state"),
		CreatedAt: firstString(item, "createdate", "createDate", "created_at", "orderDate"),
		Price:     firstFloat(item, "price", "amount", "money"),
		Details:   details,
	}
}

func findOrderArray(elem any, depth int) []any {
	if elem == nil || depth > 4 {
		return nil
	}
	switch v := elem.(type) {
	case []any:
		return v
	case map[string]any:
		for _, k := range []string{"rows", "object", "data", "list", "orders", "result"} {
			if sub, ok := v[k]; ok && sub != nil {
				if arr := findOrderArray(sub, depth+1); arr != nil {
					return arr
				}
			}
		}
	}
	return nil
}

func findTotal(elem any) *int {
	m, ok := elem.(map[string]any)
	if !ok {
		return nil
	}
	for _, k := range []string{"total", "totalCount", "records", "count"} {
		if v, exists := m[k]; exists && v != nil {
			n := toInt(v)
			return &n
		}
	}
	return nil
}

func firstMap(m map[string]any, keys ...string) (map[string]any, bool) {
	if m == nil {
		return nil, false
	}
	for _, k := range keys {
		if sub, ok := m[k].(map[string]any); ok {
			return sub, true
		}
	}
	return nil, false
}

func readString(m map[string]any, key string) string {
	return firstString(m, key)
}

func firstString(m map[string]any, keys ...string) string {
	if m == nil {
		return ""
	}
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch vv := v.(type) {
		case string:
			return vv
		case float64:
			if vv == float64(int64(vv)) {
				return strconv.FormatInt(int64(vv), 10)
			}
			return strconv.FormatFloat(vv, 'f', -1, 64)
		case bool:
			return strconv.FormatBool(vv)
		}
	}
	return ""
}

func readInt(m map[string]any, key string) int {
	return firstInt(m, key)
}

func firstInt(m map[string]any, keys ...string) int {
	if m == nil {
		return 0
	}
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			return toInt(v)
		}
	}
	return 0
}

func toInt(v any) int {
	switch vv := v.(type) {
	case float64:
		return int(vv)
	case int:
		return vv
	case int64:
		return int(vv)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(vv))
		return n
	}
	return 0
}

func readFloat(m map[string]any, key string) float64 {
	return firstFloat(m, key)
}

func firstFloat(m map[string]any, keys ...string) float64 {
	if m == nil {
		return 0
	}
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch vv := v.(type) {
		case float64:
			return vv
		case int:
			return float64(vv)
		case string:
			f, _ := strconv.ParseFloat(strings.TrimSpace(vv), 64)
			return f
		}
	}
	return 0
}
