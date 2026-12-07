package main

import (
	"context"

	"xjtu-venue-genius/internal/venue"
)

// 接口定义在这里集中声明：Task 4/5 的实现与测试共用。
// imageClient 是 images 模式需要的 venue.Client 方法子集。
type imageClient interface {
	GenerateCaptcha(ctx context.Context, serviceID int) (*venue.CaptchaData, error)
}

// fullClient 是 probe 模式需要的 venue.Client 方法子集。
type fullClient interface {
	imageClient
	FetchVenues(ctx context.Context) ([]venue.Venue, error)
	FetchSlots(ctx context.Context, serviceID int, date string, includeLocked bool) ([]venue.AreaSlot, error)
	SubmitBooking(ctx context.Context, serviceID int, slots []venue.AreaSlot, captchaID string, slider venue.SliderResult) (*venue.BookingResult, error)
	CancelOrder(ctx context.Context, orderID string) (*venue.OrderActionResult, error)
}

// showWarmer 是可选的浏览器动线预热（venue.Client 由 warmClientAdapter 适配）。
type showWarmer interface {
	WarmShowPage(ctx context.Context, serviceID int) error
}
