package engine

import (
	"fmt"
	"time"

	"xjtu-venue-genius/internal/config"
)

func captureSprintTiming(p pinnedSprint) *config.RuleSprintTiming {
	f := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return t.Format(time.RFC3339Nano)
	}
	return &config.RuleSprintTiming{ReleaseAt: f(p.releaseAt), ProbeStart: f(p.window.probeStart), EstimatedRelease: f(p.window.estimatedRelease), FastStart: f(p.window.fastStart), BurstEnd: f(p.window.burstEnd), ProtectStart: f(p.window.protectStart)}
}

func restoreSprintTiming(r config.WatchRule) (pinnedSprint, error) {
	saved := r.Progress.SprintTiming
	p := pinnedSprint{targetDate: r.Progress.TargetDate}
	if _, err := config.ResolveTargetDate(r, time.Time{}); err != nil {
		return p, err
	}
	for _, field := range []struct {
		value string
		dest  *time.Time
	}{
		{saved.ReleaseAt, &p.releaseAt}, {saved.ProbeStart, &p.window.probeStart},
		{saved.FastStart, &p.window.fastStart}, {saved.BurstEnd, &p.window.burstEnd}, {saved.ProtectStart, &p.window.protectStart},
	} {
		value, err := time.Parse(time.RFC3339Nano, field.value)
		if err != nil {
			return p, fmt.Errorf("已有冲刺进度的时间不完整，请核对订单后新建规则")
		}
		*field.dest = value.In(config.BeijingLoc)
	}
	if saved.EstimatedRelease != "" {
		p.window.estimatedRelease, _ = time.Parse(time.RFC3339Nano, saved.EstimatedRelease)
	}
	p.window.frozen = true
	return p, nil
}

// For progress written before frozen timing was available, use the pinned
// target (relative rules) or the original attempt, never today's next release.
func resolveProgressRelease(r config.WatchRule, now time.Time) (time.Time, error) {
	sc := *r.SprintConfig
	if r.Progress == nil {
		return config.ResolveReleaseTime(sc, now)
	}
	if sc.ReleaseDate != "" {
		return config.ResolveReleaseTime(sc, now)
	}
	target, err := time.ParseInLocation("2006-01-02", r.Progress.TargetDate, config.BeijingLoc)
	if err != nil {
		return time.Time{}, fmt.Errorf("已有预约进度的日期不明确，请先核对订单")
	}
	if r.DateMode == "relative" {
		sc.ReleaseDate = target.AddDate(0, 0, -r.RelativeDays).Format("2006-01-02")
		return config.ResolveReleaseTime(sc, now)
	}
	for _, order := range r.Progress.Orders {
		attempt, parseErr := time.Parse(time.RFC3339Nano, order.SubmittedAt)
		if parseErr != nil {
			continue
		}
		var best time.Time
		bestDistance := 48 * time.Hour
		for _, delta := range []int{-1, 0, 1} {
			sc.ReleaseDate = attempt.In(config.BeijingLoc).AddDate(0, 0, delta).Format("2006-01-02")
			candidate, e := config.ResolveReleaseTime(sc, attempt)
			if e != nil {
				return time.Time{}, e
			}
			distance := attempt.Sub(candidate).Abs()
			if distance < bestDistance {
				best, bestDistance = candidate, distance
			}
		}
		if bestDistance <= time.Duration(sc.BurstSeconds)*time.Second+pendingTTL+8*time.Second {
			return best, nil
		}
	}
	return time.Time{}, fmt.Errorf("已有进度无法确定原放号时间，请核对订单后新建规则")
}
