package engine

import (
	"context"

	"xjtu-venue-genius/internal/venue"
)

func (e *Engine) ensureBookingLimit(ctx context.Context, venueID int, names ...string) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	name := ""
	if len(names) > 0 {
		name = names[0]
	}
	if provider, ok := e.api.(interface {
		EnsureBookingLimitForVenue(context.Context, int, string) (int, error)
	}); ok {
		return provider.EnsureBookingLimitForVenue(ctx, venueID, name)
	}
	if provider, ok := e.api.(interface {
		EnsureBookingLimit(context.Context, int) (int, error)
	}); ok {
		limit, err := provider.EnsureBookingLimit(ctx, venueID)
		if err != nil {
			return 0, err
		}
		return max(limit, 1), nil
	}
	if provider, ok := e.api.(interface{ BookingLimit(int) int }); ok {
		if limit := provider.BookingLimit(venueID); limit > 0 {
			return limit, nil
		}
	}
	// Alternate implementations without metadata support still get the exact
	// historical cap, or a conservative one-slot operational ceiling.
	return max(venue.HistoricalBookingLimit(venueID).Limit, 1), nil
}
