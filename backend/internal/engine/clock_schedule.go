package engine

import (
	"context"
	"fmt"
	"time"
	"xjtu-venue-genius/internal/config"
	"xjtu-venue-genius/internal/venue"
)

const clockEstimateTTL = 10 * time.Minute
const earlyProbeInterval = 700 * time.Millisecond
const sprintFastBurstDuration = 10 * time.Second
const sprintTailBurstInterval = 800 * time.Millisecond

type sprintWindow struct {
	probeStart       time.Time
	estimatedRelease time.Time
	fastStart        time.Time
	burstEnd         time.Time
	protectStart     time.Time
	frozen           bool
}

func makeSprintWindow(release time.Time, sc config.SprintConfig, estimate venue.ClockEstimate, now time.Time, enabled bool) sprintWindow {
	lead := time.Duration(sc.ProbeLeadMs) * time.Millisecond
	if lead <= 0 {
		lead = time.Second
	}
	lead = max(500*time.Millisecond, min(lead, 5*time.Second))
	earliest, latest := release, release
	uncertainty := time.Duration(0)
	var estimated time.Time
	age := now.Sub(estimate.MeasuredAt)
	if enabled && estimate.Status == "valid" && age >= 0 && age <= clockEstimateTTL && estimate.OffsetMs >= -5000 && estimate.OffsetMs <= 5000 {
		estimated = release.Add(-time.Duration(estimate.OffsetMs) * time.Millisecond)
		if estimated.Before(earliest) {
			earliest = estimated
		}
		if estimated.After(latest) {
			latest = estimated
		}
		uncertainty = max(time.Second, min(2*time.Second, time.Duration(estimate.UncertaintyMs)*time.Millisecond))
	}
	start := earliest.Add(-lead - uncertainty)
	if bound := release.Add(-8 * time.Second); start.Before(bound) {
		start = bound
	}
	return sprintWindow{probeStart: start, estimatedRelease: estimated, fastStart: latest,
		burstEnd: latest.Add(time.Duration(sc.BurstSeconds) * time.Second), protectStart: earliest.Add(-sprintWatchProtectLead)}
}

func (e *Engine) clockStatusLocked(now time.Time, enabled bool) venue.ClockEstimate {
	result := e.clockEstimate
	if !enabled {
		result.Status = "disabled"
		return result
	}
	if result.Status == "" {
		result.Status = "unavailable"
	}
	if result.Status == "valid" && (now.Sub(result.MeasuredAt) > clockEstimateTTL || now.Before(result.MeasuredAt)) {
		result.Status = "expired"
	}
	if result.Status == "valid" && (result.OffsetMs < -5000 || result.OffsetMs > 5000) {
		result.Status = "unreliable"
	}
	return result
}

func (e *Engine) syncClockOffset(ctx context.Context) {
	cfg := e.store.Get()
	if !cfg.Settings.ClockSyncEnabled {
		e.clockOffsetNs.Store(0)
		return
	}
	now := e.nowFn()
	e.mu.Lock()
	if e.clockSyncing || (!e.clockLastAttempt.IsZero() && now.Sub(e.clockLastAttempt) < 30*time.Second) {
		e.mu.Unlock()
		return
	}
	for _, r := range cfg.Rules {
		if !r.Enabled || r.Mode != "sprint" || r.SprintConfig == nil {
			continue
		}
		_, _, err := e.resolvePinnedSprintLocked(r, now)
		if err == nil {
			w := e.pinnedSprints[r.ID].window
			if !now.Add(5*time.Second).Before(w.protectStart) && !now.After(w.burstEnd) {
				e.mu.Unlock()
				return
			}
		}
	}
	e.clockSyncing = true
	e.clockLastAttempt = now
	e.mu.Unlock()
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	result := venue.ClockEstimate{Status: "unavailable", Source: "http_date", MeasuredAt: now}
	var err error
	if prober, ok := e.api.(interface {
		ProbeClockEstimate(context.Context) (venue.ClockEstimate, error)
	}); ok {
		result, err = prober.ProbeClockEstimate(probeCtx)
	} else {
		var offset time.Duration
		offset, err = e.api.ProbeClockOffset(probeCtx)
		if err == nil {
			result = venue.ClockEstimate{Status: "valid", Source: "legacy_http_date", MeasuredAt: now, OffsetMs: offset.Milliseconds(), UncertaintyMs: 1000, Samples: 1}
		}
	}
	if err != nil {
		result.Status = "unavailable"
	}
	e.mu.Lock()
	e.clockSyncing = false
	// Expired/failed measurements are never silently reused.
	e.clockEstimate = result
	e.mu.Unlock()
	if result.Status == "valid" {
		e.clockOffsetNs.Store(int64(time.Duration(result.OffsetMs) * time.Millisecond))
		e.appendLog("info", fmt.Sprintf("HTTP 时间估计：网站响应与本机相差约 %+.0f 秒（精度有限，不能确认放号业务时钟）；探测窗口覆盖本机预计放号点", float64(result.OffsetMs)/1000))
	} else {
		e.clockOffsetNs.Store(0)
		e.appendLog("warn", "HTTP 时间估计不可用，按本机时间和有限提前探测窗口执行")
	}
	e.publishStatus()
}
