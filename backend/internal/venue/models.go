package venue

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"xjtu-venue-genius/internal/config"
)

var ErrAuthExpired = errors.New("体育场馆登录态已失效")

type NoticeError struct {
	Message string
}

func (e *NoticeError) Error() string {
	return e.Message
}

type Venue struct {
	ID                  int       `json:"id"`
	Name                string    `json:"name"`
	Address             string    `json:"address,omitempty"`
	IconType            string    `json:"iconType,omitempty"`
	AdvanceDay          int       `json:"advanceDay"`
	AdvanceNum          int       `json:"advanceNum"`
	AdvanceNumSource    string    `json:"advanceNumSource"`
	UpdatedAt           time.Time `json:"updatedAt,omitempty"`
	HistoricalVenueName string    `json:"historicalVenueName,omitempty"`
	Favorite            bool      `json:"favorite,omitempty"`
}

type BookingLimitInfo struct {
	VenueID             int       `json:"venueId"`
	Limit               int       `json:"limit"`
	Source              string    `json:"source"`
	Notice              string    `json:"notice,omitempty"`
	VenueName           string    `json:"venueName,omitempty"`
	HistoricalVenueName string    `json:"historicalVenueName,omitempty"`
	UpdatedAt           time.Time `json:"updatedAt,omitempty"`
	SourceURL           string    `json:"sourceUrl,omitempty"`
	IdentityConflict    bool      `json:"identityConflict,omitempty"`
}

type AreaSlot struct {
	AreaDetailID int64   `json:"areaDetailId"`
	AreaName     string  `json:"areaName"`
	StockID      int64   `json:"stockId"`
	TimeSlot     string  `json:"timeSlot"`
	Price        float64 `json:"price"`
	Date         string  `json:"date"`
	AllCount     int     `json:"allCount"`
	UsingNum     int     `json:"usingNum"`
	Surplus      int     `json:"surplus"`
	ServiceID    string  `json:"serviceId"`
}

func (s AreaSlot) IsAvailable() bool {
	return s.Surplus > 0
}

func (s AreaSlot) HasEnded(now time.Time) bool {
	nowBJ := now.In(config.BeijingLoc)
	day, err := time.ParseInLocation("2006-01-02", s.Date, config.BeijingLoc)
	if err != nil {
		return false
	}
	today := time.Date(nowBJ.Year(), nowBJ.Month(), nowBJ.Day(), 0, 0, 0, 0, config.BeijingLoc)
	if day.Before(today) {
		return true
	}
	if day.After(today) {
		return false
	}
	parts := strings.Split(s.TimeSlot, "-")
	if len(parts) < 2 {
		return false
	}
	endParts := strings.Split(strings.TrimSpace(parts[1]), ":")
	if len(endParts) < 2 {
		return false
	}
	h, err1 := strconv.Atoi(strings.TrimSpace(endParts[0]))
	mStr := strings.TrimSpace(endParts[1])
	if len(mStr) > 2 {
		mStr = mStr[:2]
	}
	m, err2 := strconv.Atoi(mStr)
	if err1 != nil || err2 != nil {
		return false
	}
	return h*60+m <= nowBJ.Hour()*60+nowBJ.Minute()
}

type CaptchaData struct {
	ID              string `json:"id"`
	BackgroundImage string `json:"backgroundImage"`
	SliderImage     string `json:"sliderImage"`
	BgWidth         int    `json:"bgWidth"`
	BgHeight        int    `json:"bgHeight"`
	SliderWidth     int    `json:"sliderWidth"`
	SliderHeight    int    `json:"sliderHeight"`
}

type TrackPoint struct {
	X    int    `json:"x"`
	Y    int    `json:"y"`
	Type string `json:"type"`
	T    int64  `json:"t"`
}

type SliderResult struct {
	BgImageWidth      int          `json:"bgImageWidth"`
	BgImageHeight     int          `json:"bgImageHeight"`
	SliderImageWidth  int          `json:"sliderImageWidth"`
	SliderImageHeight int          `json:"sliderImageHeight"`
	StartSlidingTime  string       `json:"startSlidingTime"`
	EntSlidingTime    string       `json:"entSlidingTime"`
	TrackList         []TrackPoint `json:"trackList"`
}

func (r SliderResult) ToJSON() (string, error) {
	b, err := json.Marshal(r)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

type BookingErrorKind string

const (
	ErrKindNone         BookingErrorKind = ""
	ErrKindCaptcha      BookingErrorKind = "captcha"
	ErrKindSlotTaken    BookingErrorKind = "slot_taken"
	ErrKindAccountBlock BookingErrorKind = "account_block"
	ErrKindUnknown      BookingErrorKind = "unknown"
)

type BookingResult struct {
	Success    bool             `json:"success"`
	OrderID    string           `json:"orderId,omitempty"`
	Price      float64          `json:"price"`
	Message    string           `json:"message"`
	ErrorKind  BookingErrorKind `json:"errorKind,omitempty"`
	PaymentURL string           `json:"paymentUrl,omitempty"`
}

type OrderDetail struct {
	Date        string  `json:"date"`
	TimeSlot    string  `json:"timeSlot"`
	AreaName    string  `json:"areaName"`
	Price       float64 `json:"price"`
	ServiceID   string  `json:"serviceId"`
	ServiceName string  `json:"serviceName"`
}

type OrderInfo struct {
	OrderID    string        `json:"orderId"`
	Status     int           `json:"status"`
	StatusText string        `json:"statusText"`
	VenueName  string        `json:"venueName"`
	CreatedAt  string        `json:"createdAt"`
	Price      float64       `json:"price"`
	Details    []OrderDetail `json:"details"`
	CanPay     bool          `json:"canPay"`
	CanCancel  bool          `json:"canCancel"`
	HasStarted bool          `json:"hasStarted"`
	PaymentURL string        `json:"paymentUrl,omitempty"`
}

func (o *OrderInfo) ComputeDerived(now time.Time, paymentURL string) {
	switch o.Status {
	case 0:
		o.StatusText = "预订中"
	case 1:
		o.StatusText = "预订成功"
	case 2:
		o.StatusText = "预订取消"
	default:
		o.StatusText = "未知状态"
	}
	for _, d := range o.Details {
		if strings.TrimSpace(d.ServiceName) != "" {
			o.VenueName = d.ServiceName
			break
		}
	}
	o.HasStarted = orderHasStarted(o.Details, now)
	o.CanPay = o.Status == 0
	o.CanCancel = (o.Status == 0 || o.Status == 1) && !o.HasStarted
	if o.CanPay && o.OrderID != "" {
		o.PaymentURL = paymentURL
	}
}

func orderHasStarted(details []OrderDetail, now time.Time) bool {
	nowBJ := now.In(config.BeijingLoc)
	var earliest *time.Time
	for _, d := range details {
		day, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(d.Date), config.BeijingLoc)
		if err != nil {
			continue
		}
		startStr := strings.TrimSpace(strings.Split(d.TimeSlot, "-")[0])
		hm := strings.Split(startStr, ":")
		if len(hm) < 2 {
			continue
		}
		h, err1 := strconv.Atoi(strings.TrimSpace(hm[0]))
		mStr := strings.TrimSpace(hm[1])
		if len(mStr) > 2 {
			mStr = mStr[:2]
		}
		m, err2 := strconv.Atoi(mStr)
		if err1 != nil || err2 != nil {
			continue
		}
		t := time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, config.BeijingLoc)
		if earliest == nil || t.Before(*earliest) {
			cp := t
			earliest = &cp
		}
	}
	if earliest == nil {
		return false
	}
	return !nowBJ.Before(*earliest)
}

type OrderPage struct {
	Orders        []OrderInfo `json:"orders"`
	Page          int         `json:"page"`
	PageSize      int         `json:"pageSize"`
	Total         *int        `json:"total,omitempty"`
	HasMore       bool        `json:"hasMore"`
	OAuthLoginURL string      `json:"oauthLoginUrl,omitempty"`
}

type OrderActionResult struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
}

type PayResult struct {
	Success         bool    `json:"success"`
	OrderID         string  `json:"orderId"`
	PlatformOrderID string  `json:"platformOrderId,omitempty"`
	PaidAmount      float64 `json:"paidAmount,omitempty"`
	PasswordNeeded  bool    `json:"passwordNeeded,omitempty"`
	ErrorKind       string  `json:"errorKind,omitempty"`
	Message         string  `json:"message"`
	PaymentURL      string  `json:"paymentUrl,omitempty"`
}

type API interface {
	FetchVenues(ctx context.Context) ([]Venue, error)
	FetchSlots(ctx context.Context, serviceID int, date string, includeLocked bool) ([]AreaSlot, error)
	GenerateCaptcha(ctx context.Context, serviceID int) (*CaptchaData, error)
	SubmitBooking(ctx context.Context, serviceID int, slots []AreaSlot, captchaID string, slider SliderResult) (*BookingResult, error)
	FetchOrders(ctx context.Context, page, pageSize int) (*OrderPage, error)
	CancelOrder(ctx context.Context, orderID string) (*OrderActionResult, error)
	PayOrder(ctx context.Context, orderID, payPassword string) (*PayResult, error)
	ProbeClockOffset(ctx context.Context) (time.Duration, error)
	PaymentURL(orderID string) string
	OAuthLoginURL() string
}
