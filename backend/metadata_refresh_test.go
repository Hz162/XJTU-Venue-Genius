package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestMetadataWorkerWaitsForLoginAndResumesAfterProtection(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ticks := make(chan time.Time)
	var allowed atomic.Bool
	calls := make(chan context.Context, 4)
	checked := make(chan struct{}, 8)
	done := make(chan struct{})
	go func() {
		defer close(done)
		runMetadataRefresh(ctx, ticks, func() bool {
			value := allowed.Load()
			checked <- struct{}{}
			return value
		}, func(requestCtx context.Context) error { calls <- requestCtx; return nil })
	}()
	wait := func(ch <-chan struct{}) {
		t.Helper()
		select {
		case <-ch:
		case <-time.After(time.Second):
			t.Fatal("worker did not advance")
		}
	}
	wait(checked)
	select {
	case <-calls:
		t.Fatal("refreshed while logged out")
	default:
	}
	allowed.Store(true)
	ticks <- time.Now()
	wait(checked)
	select {
	case requestCtx := <-calls:
		if deadline, ok := requestCtx.Deadline(); !ok || time.Until(deadline) > 10*time.Second {
			t.Fatal("missing bounded refresh deadline")
		}
	case <-time.After(time.Second):
		t.Fatal("did not refresh after login")
	}
	allowed.Store(false)
	ticks <- time.Now()
	wait(checked)
	select {
	case <-calls:
		t.Fatal("refreshed during protected window")
	default:
	}
	allowed.Store(true)
	ticks <- time.Now()
	wait(checked)
	select {
	case <-calls:
	case <-time.After(time.Second):
		t.Fatal("did not resume")
	}
	cancel()
	wait(done)
}

func TestMetadataWorkerCancellationStopsInflightRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		runMetadataRefresh(ctx, make(chan time.Time), func() bool { return true }, func(requestCtx context.Context) error {
			close(started)
			<-requestCtx.Done()
			return requestCtx.Err()
		})
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("request did not start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("request ignored cancellation")
	}
}
