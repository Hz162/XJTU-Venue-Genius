package main

import (
	"context"
	"errors"
	"log"
	"time"
)

// The client owns freshness, backoff and the shared request budget. This worker
// only provides lifecycle, authentication and booking-window gates. Tick checks
// are cheap and do not themselves issue a network request.
func runMetadataRefresh(ctx context.Context, ticks <-chan time.Time, allowed func() bool, refresh func(context.Context) error) {
	for {
		if ctx.Err() != nil {
			return
		}
		if allowed() {
			requestCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := refresh(requestCtx)
			cancel()
			if err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("[venue-metadata] refresh deferred: %v", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case _, ok := <-ticks:
			if !ok {
				return
			}
		}
	}
}
