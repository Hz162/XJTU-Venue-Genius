package venue

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const bookingLimitRetryInterval = 30 * time.Second

// Exact IDs from the v1.0.0 user manual, page 6. These values are slots per
// order, not hours. No inference is made from sport, campus or venue name.
var v1BookingLimits = map[int]int{
	41: 4, 42: 4, 43: 4, 44: 3,
	121: 1, 181: 1, 55: 2, 56: 2, 53: 1,
	301: 2, 52: 2, 54: 2, 321: 2, 341: 2,
	50: 4, 51: 2, 361: 2, 362: 2, 82: 2,
	101: 2, 103: 2, 104: 2, 102: 2, 105: 2,
}

var v1VenueNames = map[int]string{
	41: "文体中心一楼羽毛球场地", 42: "文体中心三楼羽毛球场地", 43: "文体中心二楼乒乓球台", 44: "文体中心一楼健身房",
	121: "文体中心健身房（分时段限流）", 181: "文体中心二楼滚筒自行车场地", 55: "文体中心网球馆（室内）", 56: "文体中心壁球馆", 53: "兴庆校区风雨棚网球场",
	301: "东南网球场", 52: "兴庆校区东门网球场", 54: "兴庆校区南门网球场", 321: "兴庆校区博物馆羽毛球场地", 341: "兴庆校区博物馆匹克球场地",
	50: "雁塔校区乒乓球台", 51: "雁塔校区医学网球场", 361: "雁塔校区网球场", 362: "雁塔匹克球场", 82: "创新港网球场",
	101: "创新港气膜馆羽毛球场", 103: "创新港南区羽毛球场", 104: "创新港惠风苑羽毛球场", 102: "创新港乒乓球台（一区）", 105: "创新港乒乓球台（二区）",
}

func canonicalVenueName(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsPunct(r) {
			return -1
		}
		return r
	}, name)
	name = strings.ReplaceAll(name, "校区", "")
	name = strings.TrimSuffix(name, "场地")
	name = strings.TrimSuffix(name, "场")
	return name
}
func sameVenueName(a, b string) bool { return canonicalVenueName(a) == canonicalVenueName(b) }
func HistoricalBookingLimitForVenue(venueID int, name string) BookingLimitInfo {
	info := HistoricalBookingLimit(venueID)
	if info.Limit > 0 && name != "" && !sameVenueName(name, info.HistoricalVenueName) {
		info.Limit, info.Source = 0, "unknown"
		info.Notice = fmt.Sprintf("历史场馆名称不匹配：ID %d 在 v1 中为“%s”，当前为“%s”；上限未知，暂按单段提交", venueID, info.HistoricalVenueName, name)
	}
	return info
}

func HistoricalBookingLimit(venueID int) BookingLimitInfo {
	info := BookingLimitInfo{VenueID: venueID, Limit: v1BookingLimits[venueID], Source: "unknown"}
	if info.Limit > 0 {
		info.Source = "v1_manual"
		info.HistoricalVenueName = v1VenueNames[venueID]
	}
	return info
}

func positiveBookingLimit(value any) int {
	var n int
	switch v := value.(type) {
	case float64:
		if v <= 0 || math.Trunc(v) != v || v >= float64(math.MaxInt) {
			return 0
		}
		n = int(v)
	case string:
		n, _ = strconv.Atoi(strings.TrimSpace(v))
	case int:
		n = v
	}
	return max(n, 0)
}

func (c *Client) resetBookingLimitsLocked() {
	epoch := c.mgr.LoginEpoch()
	if c.bookingLimitsEpoch != epoch {
		c.bookingLimitsEpoch = epoch
		for id, entry := range c.metadata {
			entry.live = false
			c.metadata[id] = entry
		}
		c.bookingLimitsRetryAt = time.Time{}
		c.bookingLimitsError = nil
	}
}

func (c *Client) bookingLimitLocked(venueID int, name string) BookingLimitInfo {
	observed := c.metadataNames[venueID]
	if observed != "" && name != "" && !sameVenueName(name, observed) {
		return BookingLimitInfo{VenueID: venueID, VenueName: observed, Source: "unknown", IdentityConflict: true, Notice: fmt.Sprintf("当前规则名称与接口场馆“%s”（ID %d）不一致，请重新选择场馆", observed, venueID)}
	}
	if name == "" {
		name = observed
	}
	if entry, ok := c.metadata[venueID]; ok && entry.Limit > 0 {
		if observed != "" && !sameVenueName(observed, entry.VenueName) {
			info := HistoricalBookingLimitForVenue(venueID, observed)
			info.VenueName = observed
			info.Notice = strings.TrimSpace(fmt.Sprintf("旧接口缓存属于“%s”，与当前目录“%s”不一致，未使用该缓存。 ", entry.VenueName, observed) + info.Notice)
			return info
		}
		source := "cached_live"
		if entry.live {
			source = "live"
		}
		info := BookingLimitInfo{VenueID: venueID, VenueName: entry.VenueName, Limit: entry.Limit, Source: source, UpdatedAt: entry.UpdatedAt, SourceURL: entry.SourceURL}
		observed := c.metadataNames[venueID]
		if (name != "" && !sameVenueName(name, entry.VenueName)) || (observed != "" && !sameVenueName(observed, entry.VenueName)) {
			info.IdentityConflict = true
			info.Limit, info.Source = 0, "unknown"
			info.Notice = fmt.Sprintf("场馆身份需要核对：ID %d 的接口记录为“%s”，与当前名称不一致，请重新选择场馆", venueID, entry.VenueName)
		}
		return info
	}
	if observed := c.metadataNames[venueID]; observed != "" {
		if name != "" && !sameVenueName(name, observed) {
			return BookingLimitInfo{VenueID: venueID, VenueName: observed, Source: "unknown", IdentityConflict: true, Notice: "当前场馆名称与接口记录不一致，请重新选择场馆"}
		}
		name = observed
	}
	return HistoricalBookingLimitForVenue(venueID, name)
}

// BookingLimit returns the effective known cap without making a request. Zero
// is explicitly unknown; execution uses EnsureBookingLimit instead.
func (c *Client) BookingLimit(venueID int) int {
	c.bookingLimitsMu.Lock()
	defer c.bookingLimitsMu.Unlock()
	c.resetBookingLimitsLocked()
	return c.bookingLimitLocked(venueID, "").Limit
}

func bookingLimitBlockingError(err error) bool {
	var limited *RateLimitError
	return errors.Is(err, ErrAuthExpired) || errors.Is(err, context.Canceled) ||
		errors.Is(err, context.DeadlineExceeded) || errors.As(err, &limited)
}

// FetchBookingLimit still reports a normal catalogue failure as a notice, but
// never turns expired authentication, cancellation or frequency limits into
// permission to continue booking. Successful live values last for this login.
func (c *Client) FetchBookingLimit(ctx context.Context, venueID int) (BookingLimitInfo, error) {
	return c.FetchBookingLimitForVenue(ctx, venueID, "")
}

func (c *Client) FetchBookingLimitForVenue(ctx context.Context, venueID int, name string) (BookingLimitInfo, error) {
	if err := ctx.Err(); err != nil {
		return BookingLimitInfo{}, err
	}
	c.bookingLimitsMu.Lock()
	c.resetBookingLimitsLocked()
	info := c.bookingLimitLocked(venueID, name)
	err := c.bookingLimitsError
	var expiredLimit *RateLimitError
	if errors.As(err, &expiredLimit) && !time.Now().Before(c.bookingLimitsRetryAt) {
		err = nil
		c.bookingLimitsError = nil
	}
	canReuse := time.Now().Before(c.metadataNextRefresh) || time.Now().Before(c.bookingLimitsRetryAt)
	c.bookingLimitsMu.Unlock()
	if !canReuse && c.mayRefreshMetadata() {
		_, err = c.FetchVenues(ctx)
		c.bookingLimitsMu.Lock()
		c.resetBookingLimitsLocked()
		info = c.bookingLimitLocked(venueID, name)
		c.bookingLimitsMu.Unlock()
	}
	if bookingLimitBlockingError(err) {
		return BookingLimitInfo{}, err
	}
	if err != nil {
		info.Notice = strings.TrimSpace(info.Notice + " " + err.Error())
	}
	return info, nil
}

// EnsureBookingLimit serves automatic and manual execution. Unknown metadata
// remains unknown in the UI; execution conservatively permits one slot only.
func (c *Client) EnsureBookingLimit(ctx context.Context, venueID int) (int, error) {
	return c.EnsureBookingLimitForVenue(ctx, venueID, "")
}
func (c *Client) EnsureBookingLimitForVenue(ctx context.Context, venueID int, name string) (int, error) {
	info, err := c.FetchBookingLimitForVenue(ctx, venueID, name)
	if err != nil {
		return 0, err
	}
	if info.IdentityConflict {
		return 0, fmt.Errorf("%s", info.Notice)
	}
	return max(info.Limit, 1), nil
}

// ResolveBookingLimit supports alternate API implementations without expanding
// the core API interface. Production Client uses its shared cache and budget.
func ResolveBookingLimit(ctx context.Context, api API, venueID int, names ...string) (BookingLimitInfo, error) {
	name := ""
	if len(names) > 0 {
		name = names[0]
	}
	if provider, ok := api.(interface {
		FetchBookingLimitForVenue(context.Context, int, string) (BookingLimitInfo, error)
	}); ok {
		return provider.FetchBookingLimitForVenue(ctx, venueID, name)
	}
	if provider, ok := api.(interface {
		FetchBookingLimit(context.Context, int) (BookingLimitInfo, error)
	}); ok {
		return provider.FetchBookingLimit(ctx, venueID)
	}
	if err := ctx.Err(); err != nil {
		return BookingLimitInfo{}, err
	}
	info := HistoricalBookingLimitForVenue(venueID, name)
	venues, err := api.FetchVenues(ctx)
	if bookingLimitBlockingError(err) {
		return BookingLimitInfo{}, err
	}
	if err != nil {
		info.Notice = err.Error()
		return info, nil
	}
	for _, v := range venues {
		if v.ID == venueID && v.AdvanceNum > 0 {
			info.Limit, info.Source = v.AdvanceNum, v.AdvanceNumSource
			if info.Source == "" {
				info.Source = "live"
			}
			break
		}
	}
	return info, nil
}
