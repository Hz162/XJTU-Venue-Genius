package main

import (
	"context"
	"fmt"

	"xjtu-venue-genius/internal/session"
	"xjtu-venue-genius/internal/venue"
)

// warmClientAdapter 给 venue.Client 补一次浏览器动线预热（show.html GET），
// 其余方法原样透传。业务请求语义不变——预热只是一次普通页面访问。
type warmClientAdapter struct {
	inner *venue.Client
	mgr   *session.Manager
	base  string
}

func (w *warmClientAdapter) GenerateCaptcha(ctx context.Context, serviceID int) (*venue.CaptchaData, error) {
	return w.inner.GenerateCaptcha(ctx, serviceID)
}
func (w *warmClientAdapter) FetchVenues(ctx context.Context) ([]venue.Venue, error) {
	return w.inner.FetchVenues(ctx)
}
func (w *warmClientAdapter) FetchSlots(ctx context.Context, serviceID int, date string, includeLocked bool) ([]venue.AreaSlot, error) {
	return w.inner.FetchSlots(ctx, serviceID, date, includeLocked)
}
func (w *warmClientAdapter) SubmitBooking(ctx context.Context, serviceID int, slots []venue.AreaSlot, captchaID string, slider venue.SliderResult) (*venue.BookingResult, error) {
	return w.inner.SubmitBooking(ctx, serviceID, slots, captchaID, slider)
}
func (w *warmClientAdapter) CancelOrder(ctx context.Context, orderID string) (*venue.OrderActionResult, error) {
	return w.inner.CancelOrder(ctx, orderID)
}

// WarmShowPage 访问场馆详情页（真实浏览器在 tobook 前必经的页面）。
func (w *warmClientAdapter) WarmShowPage(ctx context.Context, serviceID int) error {
	resp, err := w.mgr.Client().R().SetContext(ctx).
		SetHeader("Referer", w.base+"/web/index.html").
		Get(fmt.Sprintf("%s/web/product/show.html?id=%d", w.base, serviceID))
	if err != nil {
		return err
	}
	if resp.StatusCode() < 200 || resp.StatusCode() >= 400 {
		return fmt.Errorf("HTTP %d", resp.StatusCode())
	}
	return nil
}
