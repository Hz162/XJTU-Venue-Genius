package venue

import "testing"

func TestBuildBookingParamRejectsCrossCourtAndGappedOrders(t *testing.T) {
	base := AreaSlot{StockID: 1, AreaDetailID: 1, AreaName: "1号场", Date: "2026-12-11", TimeSlot: "18:01-19:00"}
	for _, other := range []AreaSlot{
		{StockID: 2, AreaDetailID: 2, AreaName: "2号场", Date: base.Date, TimeSlot: "19:01-20:00"},
		{StockID: 2, AreaDetailID: 1, AreaName: "1号场", Date: base.Date, TimeSlot: "20:01-21:00"},
		{StockID: 2, AreaDetailID: 1, AreaName: "1号场", Date: "2026-12-12", TimeSlot: "19:01-20:00"},
	} {
		if _, err := BuildBookingParam(42, []AreaSlot{base, other}); err == nil {
			t.Fatalf("must split invalid order: %+v", other)
		}
	}
}
